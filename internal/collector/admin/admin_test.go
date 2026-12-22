// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var (
	root  = Peer{UID: 0, User: "root", Root: true, Group: true}
	staff = Peer{UID: 1000, User: "operator", Group: true}
	other = Peer{UID: 1001, User: "guest"}
)

type fixture struct {
	srv   *Server
	dir   string
	sink  *FileSink
	store *state.NodeStore
	toks  *state.Tokens
	reg   *nodes.Registry
	disc  []string
	mu    sync.Mutex
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ns, _ := state.OpenNodes(st)
	sink, err := OpenAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{dir: dir, sink: sink, store: ns, toks: state.NewTokens(st, time.Now), reg: nodes.New()}
	f.srv = New(Deps{
		Status: func() any { return map[string]any{"v": 1, "ready": true} },
		Diag:   func() any { return map[string]any{"v": 1, "audit": VerifyAudit(dir)} },
		Tokens: f.toks, Store: ns, Nodes: f.reg,
		Disconnect:    func(n string) { f.mu.Lock(); f.disc = append(f.disc, n); f.mu.Unlock() },
		Pin:           func() [32]byte { return sha256.Sum256([]byte("ca")) },
		TokenDefaults: func() (time.Duration, string) { return 24 * time.Hour, "collector.example.com:9060" },
		Audit:         sink, Clock: clock.Real(), Log: slog.New(slog.DiscardHandler),
	})
	return f
}

func (f *fixture) do(t *testing.T, p Peer, req string) []byte {
	t.Helper()
	b, err := json.Marshal(f.srv.Handle(p, []byte(req)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func wantCode(t *testing.T, reply []byte, c errcode.Code) {
	t.Helper()
	if err := ReplyError(reply); !errcode.Is(err, c) {
		t.Fatalf("reply %s, want %s", reply, c.ID())
	}
}

func records(t *testing.T, dir string) []Record {
	t.Helper()
	var out []Record
	files, _ := filepath.Glob(filepath.Join(dir, AuditDir, "audit-*.jsonl"))
	for _, fn := range files {
		b, _ := os.ReadFile(fn)
		for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var r Record
			if err := json.Unmarshal(line, &r); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
	}
	return out
}

// Requirements: 002/FR-025, 002/FR-029
func TestPermissions(t *testing.T) {
	f := newFixture(t)
	for _, p := range []Peer{root, staff} {
		for _, cmd := range []string{CmdStatus, CmdDiag} {
			if ReplyError(f.do(t, p, `{"cmd":"`+cmd+`"}`)) != nil {
				t.Errorf("%s %s refused", p.User, cmd)
			}
		}
	}
	for _, cmd := range []string{CmdStatus, CmdDiag} {
		wantCode(t, f.do(t, other, `{"cmd":"`+cmd+`"}`), errcode.CollectorAdminDenied)
	}
	for _, p := range []Peer{staff, other} {
		for _, cmd := range []string{CmdTokenCreate, CmdAgentList, `agent_revoke","node":"edge-1`} {
			wantCode(t, f.do(t, p, `{"cmd":"`+cmd+`"}`), errcode.CollectorAdminDenied)
		}
	}
	// Refused token and revocation attempts are audited.
	recs := records(t, f.dir)
	if len(recs) != 4 || recs[0].Result != ResultRefused || recs[0].Code != errcode.CollectorAdminDenied.ID() || recs[0].Actor.User != "operator" {
		t.Errorf("records %+v", recs)
	}
	wantCode(t, f.do(t, root, `{"cmd":"format_disk"}`), errcode.CollectorAdminBadRequest)
	wantCode(t, f.do(t, root, `{"cmd":"status","extra":1}`), errcode.CollectorAdminBadRequest)
	wantCode(t, f.do(t, root, `not json`), errcode.CollectorAdminBadRequest)
}

// Requirements: 002/FR-025
func TestTokenAndRevocation(t *testing.T) {
	f := newFixture(t)
	var tr TokenReply
	if err := json.Unmarshal(f.do(t, root, `{"cmd":"token_create","node":"edge-1","ttl":"2h"}`), &tr); err != nil || tr.Token == "" {
		t.Fatalf("token reply %+v %v", tr, err)
	}
	tok, err := enroll.DecodeToken(tr.Token)
	if err != nil || tok.Address != "collector.example.com:9060" || tok.Pin != sha256.Sum256([]byte("ca")) {
		t.Fatalf("token %v %v", tok, err)
	}
	if d := time.Until(tr.ExpiresAt); d < time.Hour || d > 2*time.Hour {
		t.Errorf("expiry %v", d)
	}
	wantCode(t, f.do(t, root, `{"cmd":"token_create","ttl":"40d"}`), errcode.CollectorAdminBadRequest)
	wantCode(t, f.do(t, root, `{"cmd":"token_create","node":"Edge 1"}`), errcode.CollectorAdminBadRequest)
	if json.Unmarshal(f.do(t, root, `{"cmd":"token_create","address":"192.0.2.7:9060"}`), &tr) != nil || tr.Address != "192.0.2.7:9060" {
		t.Errorf("address %+v", tr)
	}

	wantCode(t, f.do(t, root, `{"cmd":"agent_revoke","node":"edge-9"}`), errcode.CollectorNodeUnknown)
	_ = f.store.Enroll("edge-1", state.Cert{Serial: "0a", NotAfter: time.Now().Add(time.Hour)}, time.Now())
	f.reg.Update("edge-1", nodes.KindAgent, nodes.AuthCertificate, func(s *nodes.Status) { s.Connection = nodes.Connected })
	var list AgentsReply
	if json.Unmarshal(f.do(t, root, `{"cmd":"agent_list"}`), &list) != nil || len(list.Agents) != 1 || list.Agents[0].Connection != nodes.Connected || list.Agents[0].Revoked {
		t.Fatalf("list %+v", list)
	}
	var rr RevokeReply
	if json.Unmarshal(f.do(t, root, `{"cmd":"agent_revoke","node":"edge-1"}`), &rr) != nil || rr.Node != "edge-1" || !f.store.Revoked("edge-1") || len(f.disc) != 1 {
		t.Fatalf("revoke %+v", rr)
	}
	if json.Unmarshal(f.do(t, root, `{"cmd":"agent_list"}`), &list) != nil || !list.Agents[0].Revoked || list.Agents[0].Connection != nodes.Revoked {
		t.Errorf("list after revoke %+v", list)
	}

	recs := records(t, f.dir)
	want := []struct{ action, target, result string }{
		{ActionTokenCreate, tr.TokenID, ResultOK}, {ActionAgentRevoke, "edge-9", ResultRefused}, {ActionAgentRevoke, "edge-1", ResultOK},
	}
	if len(recs) != 4 {
		t.Fatalf("%d records", len(recs))
	}
	for i, w := range want {
		r := recs[i+1]
		if r.Action != w.action || r.Target != w.target || r.Result != w.result || r.Actor.User != "root" || r.At.IsZero() {
			t.Errorf("record %d %+v, want %+v", i+1, r, w)
		}
	}
	// The secret is never in the audit file.
	raw, _ := os.ReadFile(filepath.Join(f.dir, AuditDir, fileName(1)))
	if bytes.Contains(raw, []byte(tr.Token)) {
		t.Error("token in the audit file")
	}
	if v := VerifyAudit(f.dir); !v.Verified || v.Records != 4 {
		t.Errorf("verify %+v", v)
	}
}

// failing is an audit sink that cannot write.
type failing struct{}

func (failing) Write(Record) error {
	return errcode.Wrap(errcode.CollectorAuditUnwritable, errors.New("disk full"), "disk full")
}

// Requirements: 002/FR-025
func TestActionRefusedWithoutAudit(t *testing.T) {
	f := newFixture(t)
	f.srv.d.Audit = failing{}
	_ = f.store.Enroll("edge-1", state.Cert{Serial: "0a"}, time.Now())
	wantCode(t, f.do(t, root, `{"cmd":"token_create"}`), errcode.CollectorAuditUnwritable)
	wantCode(t, f.do(t, root, `{"cmd":"agent_revoke","node":"edge-1"}`), errcode.CollectorAuditUnwritable)
	if all, _ := f.toks.List(); len(all) != 0 || f.store.Revoked("edge-1") {
		t.Error("action performed without its audit record")
	}
}

// Requirements: 002/FR-025
func TestAuditFile(t *testing.T) {
	f := newFixture(t)
	f.sink.MaxFileBytes, f.sink.MaxFiles = 600, 3
	n := 0
	for {
		reply := f.do(t, root, `{"cmd":"token_create"}`)
		if err := ReplyError(reply); err != nil {
			if !errcode.Is(err, errcode.CollectorAuditUnwritable) {
				t.Fatal(err)
			}
			break
		}
		n++
		if n > 100 {
			t.Fatal("no limit")
		}
	}
	files, _ := filepath.Glob(filepath.Join(f.dir, AuditDir, "audit-*.jsonl"))
	if len(files) != 3 {
		t.Fatalf("%d files", len(files))
	}
	for _, fn := range files {
		st, _ := os.Stat(fn)
		if st.Size() > 600 {
			t.Errorf("%s: %d bytes", fn, st.Size())
		}
		if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v", fn, st.Mode().Perm())
		}
	}
	if all, _ := f.toks.List(); len(all) != n {
		t.Errorf("%d tokens for %d records", len(all), n)
	}
	v := VerifyAudit(f.dir)
	if !v.Verified || v.Records != n || v.Files != 3 {
		t.Fatalf("verify %+v", v)
	}
	// A reopened sink continues the chain.
	again, err := OpenAudit(f.dir)
	if err != nil || again.idx != 3 {
		t.Fatalf("reopen %v", err)
	}

	// An edited and a removed record break the chain.
	second := files[1]
	orig, _ := os.ReadFile(second)
	edited := bytes.Replace(orig, []byte(`"root"`), []byte(`"rooT"`), 1)
	_ = os.WriteFile(second, edited, 0o600)
	if v := VerifyAudit(f.dir); v.Verified || !strings.Contains(v.Error, filepath.Base(files[1])) && !strings.Contains(v.Error, filepath.Base(files[2])) {
		t.Errorf("edit not detected: %+v", v)
	}
	lines := bytes.SplitAfter(orig, []byte("\n"))
	_ = os.WriteFile(second, bytes.Join(lines[1:], nil), 0o600)
	if v := VerifyAudit(f.dir); v.Verified {
		t.Errorf("removal not detected: %+v", v)
	}
	_ = os.Remove(second)
	if v := VerifyAudit(f.dir); v.Verified {
		t.Errorf("missing file not detected: %+v", v)
	}
}

// Requirements: 002/FR-025
func TestSocket(t *testing.T) {
	f := newFixture(t)
	f.srv.Peer = func(net.Conn) (Peer, error) { return root, nil }
	path := filepath.Join(t.TempDir(), "a.sock")
	ln, err := Listen(path, "nonexistent-group")
	if err != nil {
		t.Skip("Unix sockets not available:", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }()

	reply, err := Query(ctx, path, Request{Cmd: CmdStatus})
	if err != nil || !bytes.Contains(reply, []byte(`"ready":true`)) {
		t.Fatalf("status %s %v", reply, err)
	}
	if _, err := Query(ctx, path, Request{Cmd: CmdAgentRevoke, Node: "edge-9"}); !errcode.Is(err, errcode.CollectorNodeUnknown) {
		t.Errorf("unknown node: %v", err)
	}
	// One request per connection, at most 64 KiB.
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	big := append(bytes.Repeat([]byte("x"), MaxRequest+10), '\n')
	_, _ = c.Write(big)
	b := make([]byte, 4096)
	n, _ := c.Read(b)
	c.Close()
	wantCode(t, bytes.TrimSpace(b[:n]), errcode.CollectorAdminBadRequest)
	if _, err := Query(ctx, filepath.Join(t.TempDir(), "none.sock"), Request{Cmd: CmdStatus}); !errcode.Is(err, errcode.CollectorAdminUnavailable) {
		t.Errorf("missing socket: %v", err)
	}
}

// FuzzAdminRequest feeds request lines from root and from a group member.
func FuzzAdminRequest(f *testing.F) {
	fx := newFixture(f)
	fx.srv.d.Audit = discard{}
	for _, s := range []string{`{"cmd":"status"}`, `{"cmd":"token_create","node":"edge-1","ttl":"1h"}`, `{"cmd":"agent_revoke","node":"x"}`, `{"cmd":"agent_list"}`, `{"v":2}`, `[]`} {
		f.Add([]byte(s), true)
	}
	f.Fuzz(func(t *testing.T, line []byte, asRoot bool) {
		p := staff
		if asRoot {
			p = root
		}
		if _, err := json.Marshal(fx.srv.Handle(p, line)); err != nil {
			t.Fatal(err)
		}
	})
}

type discard struct{}

func (discard) Write(Record) error { return nil }
