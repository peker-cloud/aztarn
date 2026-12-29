// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var oneTime = regexp.MustCompile(`(?m)^  (\S{20,})$`)

// kept is everything that was written anywhere: the log and every file.
func (e *tokenEnv) kept() string {
	e.t.Helper()
	all := e.log.String()
	if err := filepath.WalkDir(e.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		all += string(b)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return all
}

// Requirements: 008/FR-006, 008/FR-012, 008/FR-019
func TestUserCommands(t *testing.T) {
	e := newTokenEnv(t)
	e.group = "user"
	out, _ := e.run("en", 0, "list")
	contains(t, out, "aztarn collector user create-admin NAME")
	out, _ = e.run("en", 0, "create-admin", "ann")
	contains(t, out, "Administrator ann created.", "It works until 2026-12-02T00:00:00Z.")
	one := oneTime.FindStringSubmatch(out)
	if one == nil {
		t.Fatalf("no password in %s", out)
	}
	if x, err := e.users.SignIn(t.Context(), "ann", one[1]); err != nil || x.Step != accounts.StepPassword {
		t.Fatalf("%+v %v", x, err)
	}
	out, _ = e.run("en", 0, "list")
	contains(t, out, "ann  local  active  admin  no limits  -  (setup not finished)")
	out, _ = e.run("en", 0, "unlock", "ann")
	contains(t, out, "ann had no wait.")
	for range 5 {
		_, _ = e.users.SignIn(t.Context(), "ann", "x")
	}
	out, _ = e.run("en", 0, "list")
	contains(t, out, "(waits until 2026-12-01T00:01:00Z)")
	out, _ = e.run("es", 0, "unlock", "ANN")
	contains(t, out, "La espera de ann terminó")

	// She finishes, and then cannot be lost except by recover.
	u, err := e.users.Named("ann")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.users.ChoosePassword(t.Context(), u.ID, "a password of her own", nil); err != nil {
		t.Fatal(err)
	}
	out, _ = e.run("en", 0, "create-admin", "bob", "--json")
	var r admin.UserReply
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.OneTimePassword) < 20 || r.Name != "bob" || r.ID == "" {
		t.Errorf("%s %v", out, err)
	}
	contains(t, out, `"v":1`, `"one_time_password":"`, `"kind":"local"`, `"state":"active"`, `"roles":["admin"]`, `"setup_pending":"password"`)
	out, _ = e.run("en", 0, "disable", "bob")
	contains(t, out, "Account bob disabled.", "Ended: 4 sessions, 0 live streams, 0 deep searches.")
	out, _ = e.run("es", 0, "list")
	contains(t, out, "bob  local  deshabilitada  ")
	out, _ = e.run("en", 0, "enable", "bob")
	contains(t, out, "Account bob enabled.")
	e.clk.Advance(48 * time.Hour)
	out, _ = e.run("en", 0, "recover", "bob")
	contains(t, out, "Access of bob recovered.", "until 2026-12-04T00:00:00Z")
	two := oneTime.FindStringSubmatch(out)
	if _, err := e.users.SignIn(t.Context(), "bob", two[1]); err != nil {
		t.Error(err)
	}

	// What is refused.
	_, errOut := e.run("en", cli.CollectorExitUnknown, "disable", "typed-by-mistake")
	contains(t, errOut, "AZ-1717", "typed-by-mistake")
	_, errOut = e.run("en", cli.CollectorExitRuntime, "create-admin", "Bob")
	contains(t, errOut, "AZ-1715")
	for _, args := range [][]string{nil, {"create-admin"}, {"create-admin", "a", "b"}, {"delete", "ann"}, {"list", "x"}} {
		e.run("en", cli.ExitUsage, args...)
	}
	before := e.kept()
	e.audit.err = errcode.New(errcode.CollectorAuditUnwritable, "disk full")
	for _, args := range [][]string{{"create-admin", "carl"}, {"disable", "bob"}, {"recover", "bob"}} {
		_, errOut = e.run("en", cli.CollectorExitAudit, args...)
		contains(t, errOut, "AZ-1152")
	}
	e.audit.err = nil
	if e.kept() != before {
		t.Error("something changed without its record")
	}
	e.peer = admin.Peer{User: "somebody", Group: true}
	for _, args := range [][]string{{"create-admin", "carl"}, {"list"}, {"unlock", "bob"}} {
		_, errOut = e.run("en", cli.CollectorExitDenied, args...)
		contains(t, errOut, "AZ-1151")
	}
	e.peer = admin.Peer{User: "root", Root: true, Group: true}

	all := e.kept()
	for _, s := range []string{one[1], r.OneTimePassword, two[1], "a password of her own", "typed-by-mistake"} {
		if strings.Contains(all, s) {
			t.Errorf("%q was kept", s)
		}
	}
	contains(t, all, `"actor":{"kind":"process","uid":0,"user":"root"},"action":"user.create","target":"`+u.ID+`","result":"ok","changes":["name: unset -\u003e ann"`,
		`"action":"user.unlock"`, `"changes":["state: active -\u003e disabled"]`, `"action":"user.enable"`, `"action":"user.password"`, `"password: one-time, until 2026-12-04T00:00:00Z"`, `"code":"AZ-1717"`, `"code":"AZ-1151"`)
	if v := admin.VerifyAudit(e.dir); !v.Verified {
		t.Errorf("%+v", v)
	}
}

// Requirements: 008/FR-016
func TestSignInTokensCommand(t *testing.T) {
	e := newTokenEnv(t)
	e.group = "sign-in"
	out, _ := e.run("en", 0, "tokens")
	contains(t, out, "until the first administrator is ready")
	out, _ = e.run("es", 0, "tokens", "monitoring")
	contains(t, out, "abren solo la pantalla de monitoreo")
	out, _ = e.run("en", 0, "tokens", "always", "--json")
	contains(t, out, `{"v":1,"state":"always","opens_all":true}`)
	for _, args := range [][]string{nil, {"tokens", "never"}, {"tokens", "always", "x"}, {"passwords"}} {
		e.run("en", cli.ExitUsage, args...)
	}
	contains(t, e.kept(), `"action":"sign_in.tokens","target":"always","result":"ok","changes":["sign_in.tokens: monitoring -\u003e always"]`)
	e.peer = admin.Peer{User: "somebody", Group: true}
	e.run("en", cli.CollectorExitDenied, "tokens")
}
