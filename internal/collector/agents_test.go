// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Requirements: 002/FR-025, 002/FR-029, 002/FR-031
func TestEnrollThroughAdminSocket(t *testing.T) {
	cfg, path := testConfig(t, "")
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.Admin.Peer = func(net.Conn) (admin.Peer, error) { return admin.Peer{User: "root", Root: true, Group: true}, nil }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		t.Fatalf("not started: %v\n%s", err, logs.String())
	}
	for start := time.Now(); !rt.Agents.Ready() && time.Since(start) < 10*time.Second; {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep waits for the accept loop
	}
	if !rt.Agents.Ready() {
		t.Fatal("agent listener not ready")
	}

	// The CLI path: token create through the admin socket.
	reply, err := cli.CollectorAdmin(ctx, cfg.Admin.Socket, cli.AdminRequest{Cmd: "token_create", Node: "edge-1"})
	if err != nil {
		t.Fatalf("token create: %v\n%s", err, logs.String())
	}
	var tr admin.TokenReply
	_ = json.Unmarshal(reply, &tr)
	tok, err := enroll.DecodeToken(tr.Token)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Pin != rt.Authority.Pin() {
		t.Error("token pin")
	}
	cr, err := (&enroll.Client{Hostname: "edge"}).Enroll(ctx, rt.Agents.Addr().String(), tok)
	if err != nil || cr.NodeID != "edge-1" {
		t.Fatalf("enroll: %v", err)
	}

	st := rt.StatusView()
	if st.Agents.Enrolled != 1 || !st.Ready {
		t.Errorf("status %+v", st)
	}
	var out bytes.Buffer
	env := &cli.Env{Stdout: &out, Stderr: &out, Loc: i18n.For("es")}
	reply, _ = cli.CollectorAdmin(ctx, cfg.Admin.Socket, cli.AdminRequest{Cmd: "agent_list"})
	cli.CollectorPrint(env, "agent_list", reply)
	if !bytes.Contains(out.Bytes(), []byte("edge-1")) || !bytes.Contains(out.Bytes(), []byte("NODO")) {
		t.Errorf("agent list view:\n%s", out.String())
	}

	// A reload is audited; the diagnostic bundle verifies the chain.
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(cfg.State.Dir, admin.AuditDir, "audit-0001.jsonl"))
	if !bytes.Contains(b, []byte(`"action":"token_create"`)) || !bytes.Contains(b, []byte(`"action":"config_reload"`)) {
		t.Errorf("audit file:\n%s", b)
	}
	d := rt.DiagView()
	if a := d.Audit.(admin.Verification); !a.Verified || a.Records != 2 || len(d.Nodes) != 1 {
		t.Errorf("diag audit %+v, %d nodes", d.Audit, len(d.Nodes))
	}
	raw, err := cli.CollectorAdmin(ctx, cfg.Admin.Socket, cli.AdminRequest{Cmd: "diag"})
	if err != nil || !json.Valid(raw) || !bytes.Contains(raw, []byte(`"build":{`)) {
		t.Fatalf("diag: %v\n%s", err, raw)
	}
	secrets := map[string]string{"token": tr.Token, "token secret": base64.StdEncoding.EncodeToString(tok.Secret), "token secret (hex)": hex.EncodeToString(tok.Secret)}
	// Every private key in the state directory, line by line.
	_ = filepath.WalkDir(cfg.State.Dir, func(p string, e fs.DirEntry, _ error) error {
		if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte("PRIVATE KEY-----")) {
			for i, l := range strings.Split(string(b), "\n") {
				if len(l) > 30 && !strings.HasPrefix(l, "-----") {
					secrets[e.Name()+":"+strconv.Itoa(i)] = l
				}
			}
		}
		return nil
	})
	if len(secrets) < 5 {
		t.Errorf("only %d secrets to look for", len(secrets))
	}
	for name, v := range secrets {
		if bytes.Contains(raw, []byte(v)) {
			t.Errorf("%s in the diagnostic bundle", name)
		}
	}
	if bytes.Contains(raw, []byte("PRIVATE KEY")) {
		t.Error("key material in the diagnostic bundle")
	}
}
