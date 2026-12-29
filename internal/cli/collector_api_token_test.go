// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"

	_ "github.com/peker-cloud/aztarn/internal/collector" // prints the replies
)

type auditSink struct {
	*admin.FileSink
	err error
}

func (a *auditSink) Write(r admin.Record) error {
	if a.err != nil {
		return a.err
	}
	return a.FileSink.Write(r)
}

type tokenEnv struct {
	alerts admin.AlertsReply
	test   func(string, func() error) (notify.Tested, error)
	t      *testing.T
	dir    string
	peer   admin.Peer
	tokens *access.Tokens
	users  *accounts.Store
	audit  *auditSink
	clk    *clock.Fake
	log    bytes.Buffer
	st     state.State
	defs   *definitions.Store
	group  string // of the commands: api-token when empty
	// recompute answers for the statistics.
	recompute func(ctx context.Context, day storage.Date, part int, dry bool) (quality.Recomputed, error)
}

// open reads the definitions, as the collector does when it starts.
func (e *tokenEnv) open() { e.defs = definitions.Open(e.st, e.clk) }

// newTokenEnv answers the commands with a real admin server, without its
// socket.
func newTokenEnv(t *testing.T) *tokenEnv {
	t.Helper()
	e := &tokenEnv{t: t, dir: filepath.Join(t.TempDir(), "state"), peer: admin.Peer{User: "root", Root: true, Group: true}}
	if err := os.Mkdir(e.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	e.clk, e.st = clk, st
	e.open()
	if e.tokens, err = access.OpenTokens(st, func() int { return 2 }, clk, metrics.New()); err != nil {
		t.Fatal(err)
	}
	e.tokens.OnEnd(access.EndedStreams, func(string, access.TokenState) int { return 3 })
	e.tokens.OnEnd(access.EndedDeepSearches, func(string, access.TokenState) int { return 1 })
	e.users = accounts.Open(accounts.Options{State: st, Config: func() config.SignIn { return config.Defaults().SignIn }, Clock: clk, Metrics: metrics.New()})
	e.users.OnEnd(access.EndedSessions, func(string, access.TokenState) int { return 4 })
	sink, err := admin.OpenAudit(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	e.audit = &auditSink{FileSink: sink}
	reg := nodes.New()
	reg.Update("edge-1", nodes.KindAgent, nodes.AuthCertificate, func(*nodes.Status) {})
	saved := cli.CollectorAdmin
	t.Cleanup(func() { cli.CollectorAdmin = saved })
	cli.CollectorAdmin = func(_ context.Context, _ string, req cli.AdminRequest) ([]byte, error) {
		line, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		srv := admin.New(admin.Deps{APITokens: e.tokens, Accounts: e.users, Definitions: e.defs, Recompute: func(ctx context.Context, day storage.Date, part int, dry bool) (quality.Recomputed, error) {
			return e.recompute(ctx, day, part, dry)
		}, Alerts: func() admin.AlertsReply { return e.alerts }, TestDestination: func(_ context.Context, name string, record func() error) (notify.Tested, error) {
			return e.test(name, record)
		}, Nodes: reg, Audit: e.audit, Clock: clk, Log: slog.New(slog.NewTextHandler(&e.log, nil))})
		reply, err := json.Marshal(srv.Handle(e.peer, line))
		if err != nil {
			return nil, err
		}
		if err := admin.ReplyError(reply); err != nil {
			return nil, err
		}
		return reply, nil
	}
	return e
}

func (e *tokenEnv) run(locale string, want int, args ...string) (out, errOut string) {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Main(e.t.Context(), &cli.Env{Stdout: &stdout, Stderr: &stderr, Loc: i18n.For(locale)}, append([]string{"collector", cmp.Or(e.group, "api-token")}, args...))
	if code != want {
		e.t.Fatalf("%v: exit %d, want %d: %s%s", args, code, want, &stdout, &stderr)
	}
	return stdout.String(), stderr.String()
}

func contains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%q is missing in:\n%s", w, got)
		}
	}
}

var tokenText = regexp.MustCompile(`aztapi_([0-9a-f]{16})_([0-9a-f]{64})`)

const scopeNotice = "This token sees every call that at least one of these nodes observed, complete, including what other nodes observed. It does not keep customers apart."

// Requirements: 004/FR-034, 004/FR-035, 004/FR-036
func TestAPITokenCommands(t *testing.T) {
	e := newTokenEnv(t)
	out, _ := e.run("en", 0, "create", "--name", "dashboard")
	contains(t, out, "API token dashboard, shown only now:", "Permissions: calls.view\n", "Limits: everything", "Owner: none", "Expires: 2027-03-01T00:00:00Z")
	if strings.Contains(out, scopeNotice) {
		t.Error("a token of every node has the notice of --node")
	}
	first := tokenText.FindStringSubmatch(out)
	if first == nil {
		t.Fatalf("no token in %q", out)
	}
	if who, ok := e.tokens.Authenticate(first[0]); !ok || who.ID != first[1] {
		t.Errorf("the token printed is not accepted: %+v", who)
	}

	out, _ = e.run("es", 0, "create", "--name", "soporte", "--permission", "calls.view_raw", "--permission", "calls.view", "--node", "edge-1", "--node", "edge-9", "--ttl", "1h")
	contains(t, out, "Permisos: calls.view, calls.view_raw\n", "Límites: node:edge-1, node:edge-9", "No separa clientes.", "El nodo edge-9 aún no se conoce.")
	if strings.Contains(out, "El nodo edge-1 ") {
		t.Error("a node that is known has the warning")
	}
	second := tokenText.FindStringSubmatch(out)

	_, errOut := e.run("en", cli.CollectorExitLimit, "create", "--name", "third")
	contains(t, errOut, "AZ-1351")

	out, _ = e.run("en", 0, "list")
	contains(t, out, first[1]+"  dashboard  none  valid  calls.view  everything  2026-12-01T00:00:00Z  2026-12-01T00:00:00Z  2027-03-01T00:00:00Z",
		second[1]+"  soporte  none  valid  calls.view, calls.view_raw  node:edge-1, node:edge-9  2026-12-01T00:00:00Z  -  2026-12-01T01:00:00Z")

	out, _ = e.run("en", 0, "revoke", first[1])
	contains(t, out, "API token "+first[1]+" (dashboard) revoked at 2026-12-01T00:00:00Z", "Ended: 0 sessions, 3 live streams, 1 deep searches. Deleted: 0 private saved searches, 0 sets of preferences.")
	if _, ok := e.tokens.Authenticate(first[0]); ok {
		t.Error("the revoked token is accepted")
	}
	if out, _ = e.run("en", 0, "list"); strings.Contains(out, first[1]) {
		t.Errorf("a revoked token without --all: %s", out)
	}
	out, _ = e.run("es", 0, "list", "--all")
	contains(t, out, first[1]+"  dashboard  ninguno  revocado")

	// The secrets are in no file and no log.
	contains(t, e.log.String(), first[1], second[1])
	files, err := filepath.Glob(filepath.Join(e.dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	more, _ := filepath.Glob(filepath.Join(e.dir, admin.AuditDir, "*"))
	all := e.log.String()
	for _, f := range append(files, more...) {
		if b, err := os.ReadFile(f); err == nil {
			all += string(b)
		}
	}
	for _, s := range []string{first[2], second[2]} {
		if strings.Contains(all, s) {
			t.Error("a secret was kept")
		}
	}
	contains(t, all, `"action":"api_token.create"`, `"action":"api_token.revoke"`,
		`"api_token":{"name":"soporte","permissions":["calls.view","calls.view_raw"],"nodes":["edge-1","edge-9"],"expires_at":"2026-12-01T01:00:00Z"}`)
	if v := admin.VerifyAudit(e.dir); !v.Verified || v.Records != 4 { // with the one above the limit
		t.Errorf("%+v", v)
	}
}

// Requirements: 005/FR-032
func TestAPITokenRenew(t *testing.T) {
	e := newTokenEnv(t)
	e.tokens.OnEnd(access.EndedSessions, func(string, access.TokenState) int { return 2 })
	out, _ := e.run("en", 0, "create", "--name", "ana", "--permission", "calls.view", "--node", "edge-1", "--ttl", "14d")
	first := tokenText.FindStringSubmatch(out)
	out, _ = e.run("en", 0, "list")
	contains(t, out, "(expires in 14 days or less)")
	out, _ = e.run("es", 0, "list")
	contains(t, out, "(vence en 14 días o menos)")

	out, _ = e.run("en", 0, "renew", first[1], "--ttl", "15d")
	contains(t, out, "New secret of the API token ana, shown only now:", "ID: "+first[1], "Permissions: calls.view\n", "Limits: node:edge-1", "Expires: 2026-12-16T00:00:00Z", "Ended: 2 sessions, 3 live streams.")
	second := tokenText.FindStringSubmatch(out)
	if second == nil || second[1] != first[1] || second[2] == first[2] {
		t.Fatalf("not another secret of the token: %s", out)
	}
	if _, ok := e.tokens.Authenticate(first[0]); ok {
		t.Error("the previous secret is accepted")
	}
	if out, _ = e.run("en", 0, "list"); strings.Contains(out, "14 days") || strings.Contains(out, second[2]) {
		t.Errorf("%s", out)
	}
	out, _ = e.run("es", 0, "renew", "--json", first[1])
	contains(t, out, `"token":"aztapi_`+first[1], `"ended":{`, `"renewed_at":"2026-12-01T00:00:00Z"`, `"expires_at":"2027-03-01T00:00:00Z"`)
	third := tokenText.FindStringSubmatch(out)

	// Every other answer.
	e.run("en", cli.ExitUsage, "renew")
	_, errOut := e.run("en", cli.CollectorExitRuntime, "renew", first[1], "--ttl", "1m")
	contains(t, errOut, "AZ-1153")
	_, errOut = e.run("en", cli.CollectorExitUnknown, "renew", "00112233445566aa")
	contains(t, errOut, "AZ-1350")
	_, errOut = e.run("en", cli.CollectorExitUnknown, "renew", third[0]) // the whole token
	contains(t, errOut, "AZ-1350")
	e.audit.err = errcode.New(errcode.CollectorAuditUnwritable, "x")
	_, errOut = e.run("en", cli.CollectorExitAudit, "renew", first[1])
	contains(t, errOut, "AZ-1152")
	e.audit.err = nil
	if _, ok := e.tokens.Authenticate(third[0]); !ok {
		t.Error("renewed without its audit record")
	}
	e.peer = admin.Peer{User: "somebody", Group: true}
	_, errOut = e.run("en", cli.CollectorExitDenied, "renew", first[1])
	contains(t, errOut, "AZ-1151")
	e.peer = admin.Peer{User: "root", Root: true, Group: true}
	e.run("en", 0, "revoke", first[1])
	_, errOut = e.run("en", cli.CollectorExitUnknown, "renew", first[1])
	contains(t, errOut, "AZ-1404", "revoked")
	expired, _ := e.run("en", 0, "create", "--name", "short", "--ttl", "1h")
	e.clk.Advance(2 * time.Hour)
	e.run("en", 0, "create", "--name", "b")
	e.run("en", 0, "create", "--name", "c")
	_, errOut = e.run("en", cli.CollectorExitLimit, "renew", tokenText.FindStringSubmatch(expired)[1])
	contains(t, errOut, "AZ-1351")

	files, _ := filepath.Glob(filepath.Join(e.dir, admin.AuditDir, "*"))
	all := e.log.String()
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			all += string(b)
		}
	}
	contains(t, all, `"action":"api_token.renew","target":"`+first[1]+`","result":"ok"`, `"code":"AZ-1404"`, `"code":"AZ-1350"`, `"code":"AZ-1351"`)
	for _, s := range []string{first[2], second[2], third[2]} {
		if strings.Contains(all, s) {
			t.Error("a secret was kept")
		}
	}
}

// Requirements: 004/FR-034, 004/FR-035
func TestAPITokenJSON(t *testing.T) {
	e := newTokenEnv(t)
	if out, _ := e.run("en", 0, "list", "--json"); out != `{"v":1,"tokens":[]}`+"\n" {
		t.Errorf("%s", out)
	}
	out, _ := e.run("es", 0, "create", "--name", "a", "--node", "edge-9", "--json")
	var made map[string]any
	if err := json.Unmarshal([]byte(out), &made); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"v", "token", "id", "name", "permissions", "nodes", "created_at", "created_by", "expires_at", "last_used_at", "state", "revoked_at", "nodes_not_enrolled"} {
		if _, ok := made[k]; !ok {
			t.Errorf("%s is missing in %s", k, out)
		}
	}
	out, _ = e.run("en", 0, "list", "--json")
	contains(t, out, `"nodes":["edge-9"]`, `"last_used_at":null`, `"state":"valid"`)
	if strings.Contains(out, "secret") || tokenText.MatchString(out) {
		t.Errorf("a secret in the list: %s", out)
	}
	if out, _ = e.run("en", 0, "list"); strings.Contains(out, "{") {
		t.Errorf("%s", out)
	}
}

// Requirements: 004/FR-034, 004/FR-036
func TestAPITokenRefusals(t *testing.T) {
	e := newTokenEnv(t)
	for want, args := range map[string][]string{
		"the name must have":              {"create"},
		"deep_search also needs":          {"create", "--name", "a", "--permission", "calls.view", "--permission", "deep_search"},
		"unknown permission":              {"create", "--name", "a", "--permission", "calls.delete"},
		"between 1 hour and 365 days":     {"create", "--name", "a", "--ttl", "366d"},
		"must be between 1 hour and 365 ": {"create", "--name", "a", "--ttl", "0s"},
		"--ttl":                           {"create", "--name", "a", "--ttl", "soon"},
	} {
		_, errOut := e.run("en", cli.CollectorExitRuntime, args...)
		contains(t, errOut, "AZ-1153", want)
	}
	for _, args := range [][]string{{}, {"delete"}, {"revoke"}, {"revoke", "a", "b"}, {"create", "name"}} {
		if _, errOut := e.run("en", cli.ExitUsage, args...); !strings.Contains(errOut, "Usage: aztarn collector api-token") {
			t.Errorf("%v: %s", args, errOut)
		}
	}
	_, errOut := e.run("en", cli.CollectorExitUnknown, "revoke", "00112233445566aa")
	contains(t, errOut, "AZ-1350")

	// The token instead of its ID: the secret does not reach the audit.
	out, _ := e.run("en", 0, "create", "--name", "a")
	tok := tokenText.FindStringSubmatch(out)
	for _, id := range []string{tok[0], tok[2]} {
		e.run("en", cli.CollectorExitUnknown, "revoke", id)
	}
	logs, _ := filepath.Glob(filepath.Join(e.dir, admin.AuditDir, "*"))
	for _, f := range logs {
		b, err := os.ReadFile(f)
		if err != nil || strings.Contains(string(b), tok[2][:16]) {
			t.Errorf("%v, or a secret in the audit", err)
		}
	}

	// Without the audit nothing is done.
	e.audit.err = errcode.New(errcode.CollectorAuditUnwritable, "no space")
	_, errOut = e.run("en", cli.CollectorExitAudit, "create", "--name", "b")
	contains(t, errOut, "AZ-1152")
	e.run("en", cli.CollectorExitAudit, "revoke", tok[1])
	if got := e.tokens.List(true); len(got) != 1 || got[0].Revoked != nil {
		t.Errorf("%+v", got)
	}
	e.audit.err = nil

	e.peer = admin.Peer{UID: 1000, User: "operator", Group: true}
	for _, args := range [][]string{{"create", "--name", "b"}, {"list"}, {"revoke", tok[1]}} {
		_, errOut := e.run("en", cli.CollectorExitDenied, args...)
		contains(t, errOut, "AZ-1151")
	}
}

// Requirements: 008/FR-011, 008/FR-022, 008/FR-024
func TestAPITokenOwner(t *testing.T) {
	e := newTokenEnv(t)
	e.group = "user"
	out, _ := e.run("en", 0, "create-admin", "maria")
	contains(t, out, "maria")
	e.group = ""
	if e.users.Count() != 1 {
		t.Fatal(e.users.Count())
	}
	e.tokens.Owners(e.users.Owner)

	out, _ = e.run("en", 0, "create", "--name", "report", "--owner", "maria", "--tenant", "customer-a", "--trunk", "carrier-1")
	contains(t, out, "Limits: tenant:customer-a, trunk:carrier-1", "Owner: maria")
	out, _ = e.run("es", 0, "list")
	contains(t, out, "report  maria  vigente  calls.view  tenant:customer-a, trunk:carrier-1", "(ahora no hace nada: a su titular le falta completar su cuenta)")

	out, _ = e.run("en", 0, "create", "--name", "wall")
	id := tokenText.FindStringSubmatch(out)[1]
	out, _ = e.run("en", 0, "set-owner", id, "MARIA")
	contains(t, out, "The API token "+id+" (wall) belongs to maria from now on", "Ended, because they went beyond: 3 live streams, 0 deep searches.")

	_, errOut := e.run("en", cli.CollectorExitRuntime, "create", "--name", "x", "--permission", "nodes.manage", "--node", "edge-1")
	contains(t, errOut, "AZ-1707")
	_, errOut = e.run("en", cli.CollectorExitUnknown, "set-owner", id, "nobody")
	contains(t, errOut, "AZ-1717")
	e.run("en", cli.CollectorExitUnknown, "set-owner", "00112233445566aa", "maria")
	e.run("en", cli.ExitUsage, "set-owner", id)

	b, err := os.ReadFile(filepath.Join(e.dir, "audit", "audit-0001.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, string(b), `"action":"api_token.owner","target":"`+id+`","result":"ok"`, "owner: - -\\u003e maria (")
}
