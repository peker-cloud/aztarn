// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 006/FR-043
func TestAPITokenSetPermissions(t *testing.T) {
	e := newTokenEnv(t)
	out, _ := e.run("en", 0, "create", "--name", "ana", "--permission", "calls.view", "--permission", "calls.view_raw", "--permission", "deep_search")
	first := tokenText.FindStringSubmatch(out)
	out, _ = e.run("en", 0, "set-permissions", first[1], "--permission", "findings.acknowledge", "--permission", "calls.view")
	contains(t, out, first[1]+" (ana) changed", "Before: calls.view, calls.view_raw, deep_search\n", "Now: calls.view, findings.acknowledge\n", "0 live streams, 1 deep searches")
	if who, ok := e.tokens.Authenticate(first[0]); !ok || len(who.Permissions) != 2 {
		t.Errorf("%+v %t", who, ok)
	}
	out, _ = e.run("es", 0, "set-permissions", "--json", first[1], "--permission", "nodes.manage")
	contains(t, out, `"permissions":["nodes.manage"]`, `"permissions_before":["calls.view","findings.acknowledge"]`, `"ended":{"streams":3}`)

	e.run("en", cli.ExitUsage, "set-permissions", first[1])
	e.run("en", cli.ExitUsage, "set-permissions", "--permission", "calls.view")
	_, errOut := e.run("en", cli.CollectorExitRuntime, "set-permissions", first[1], "--permission", "rules.manage")
	contains(t, errOut, "AZ-1153", "calls.view")
	_, errOut = e.run("en", cli.CollectorExitUnknown, "set-permissions", "00112233445566aa", "--permission", "calls.view")
	contains(t, errOut, "AZ-1350")
	e.audit.err = errcode.New(errcode.CollectorAuditUnwritable, "x")
	e.run("en", cli.CollectorExitAudit, "set-permissions", first[1], "--permission", "calls.view")
	e.audit.err = nil
	e.peer = admin.Peer{User: "somebody", Group: true}
	e.run("en", cli.CollectorExitDenied, "set-permissions", first[1], "--permission", "calls.view")
	e.peer = admin.Peer{User: "root", Root: true, Group: true}
	e.run("en", 0, "revoke", first[1])
	_, errOut = e.run("en", cli.CollectorExitUnknown, "set-permissions", first[1], "--permission", "calls.view")
	contains(t, errOut, "AZ-1404", "revoked")

	// Nothing of the whole installation is added to a token with a limit.
	out, _ = e.run("en", 0, "create", "--name", "ben", "--node", "edge-1")
	_, errOut = e.run("en", cli.CollectorExitRuntime, "set-permissions", tokenText.FindStringSubmatch(out)[1], "--permission", "nodes.manage")
	contains(t, errOut, "AZ-1707")

	contains(t, e.audited(), `"action":"api_token.permissions","target":"`+first[1]+`","result":"ok"`,
		`"permissions":["calls.view","findings.acknowledge"],"permissions_before":["calls.view","calls.view_raw","deep_search"]`, `"code":"AZ-1404"`, `"code":"AZ-1350"`, `"code":"AZ-1151"`)
}

func (e *tokenEnv) audited() string {
	files, _ := filepath.Glob(filepath.Join(e.dir, admin.AuditDir, "*.jsonl"))
	all := ""
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			e.t.Fatal(err)
		}
		all += string(b)
	}
	return all
}

// Requirements: 006/FR-009, 006/FR-010
func TestDefinitionsCommands(t *testing.T) {
	e := newTokenEnv(t)
	e.group = "definitions"
	file := func(text string) string {
		p := filepath.Join(t.TempDir(), "d.json")
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	strict := file(`{"format": 1, "profile": "strict", "rules": {"media.loss": {"parameters": {"max_loss_pct": 2}}}}`)

	out, _ := e.run("en", 0, "show")
	contains(t, out, "\"version\": 0\n")
	out, _ = e.run("en", 0, "check", strict)
	contains(t, out, "is valid")
	_, errOut := e.run("es", cli.CollectorExitRuntime, "check", file(`{"format": 1, "profile": "gone", "rules": {"media.loss": {"severity": "high"}}}`))
	contains(t, errOut, "AZ-1501", "\n  profile: ", "\n  rules.media.loss.severity: ")
	e.run("en", cli.CollectorExitRuntime, "check", filepath.Join(t.TempDir(), "none"))
	e.run("en", cli.ExitUsage, "check")
	e.run("en", cli.ExitUsage, "more")

	// Without a terminal it has to be said.
	_, errOut = e.run("en", cli.ExitUsage, "apply", strict)
	contains(t, errOut, "--yes")
	cli.Answer(t, "no")
	out, errOut = e.run("en", cli.CollectorExitRuntime, "apply", strict)
	contains(t, out, `profile: not set -> "strict"`, "max_loss_pct: not set -> 2")
	contains(t, errOut, "Nothing was changed.")
	if strings.Contains(e.audited(), "definitions") {
		t.Error("recorded without a change")
	}
	cli.Answer(t, "yes")
	out, _ = e.run("en", 0, "apply", strict)
	contains(t, out, "Version 1 of the definitions is in use")
	out, _ = e.run("en", 0, "apply", strict)
	contains(t, out, "nothing different from version 1")
	_, errOut = e.run("en", cli.CollectorExitChanged, "apply", "--version", "0", file(`{"format": 1}`))
	contains(t, errOut, "AZ-1502")
	out, _ = e.run("en", 0, "show", "--effective")
	contains(t, out, `"rule": "media.loss"`, `"kind": "installation"`)
	cli.Answer(t, "sí")
	out, _ = e.run("es", 0, "reset")
	contains(t, out, `"strict" -> sin definir`, "versión 2")
	contains(t, e.audited(), `"action":"definitions.change","target":"version 1"`, `"changes":["profile: unset -\u003e \"strict\"`, `"action":"definitions.reset","target":"version 2"`)

	e.peer = admin.Peer{User: "somebody", Group: true}
	e.run("en", cli.CollectorExitDenied, "show")
	e.run("en", cli.CollectorExitDenied, "apply", "--version", "2", strict)
	e.peer = admin.Peer{User: "root", Root: true, Group: true}
	e.audit.err = errcode.New(errcode.CollectorAuditUnwritable, "x")
	e.run("en", cli.CollectorExitAudit, "apply", "--yes", strict)
	e.audit.err = nil

	// A file that cannot be read.
	if err := os.WriteFile(filepath.Join(e.dir, state.FileDefinitions), []byte(`{"format": 1, "version": 8, "prof`), 0o600); err != nil {
		t.Fatal(err)
	}
	e.open()
	_, errOut = e.run("en", 0, "show")
	contains(t, errOut, "cannot be read")
	_, errOut = e.run("en", cli.CollectorExitRuntime, "apply", "--yes", strict)
	contains(t, errOut, "AZ-1507")
	out, _ = e.run("en", 0, "reset", "--yes")
	contains(t, out, "Version 9", "definitions.json.unreadable-")
}
