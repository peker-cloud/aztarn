// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Accounts do not know how somebody proved who they are at a provider, and
// the providers do not know what somebody may do. Neither knows calls.
//
// Requirements: 008/FR-003, 008/FR-015
func TestImportsApart(t *testing.T) {
	const module = "github.com/peker-cloud/aztarn/internal/"
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Deps " "}}`, ".", "../sso", "../sso/oidc", "../sso/ldap").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	n := 0
	for l := range strings.Lines(string(out)) {
		f := strings.Fields(l)
		n++
		self := strings.TrimPrefix(f[0], module)
		for _, d := range f[1:] {
			name := strings.TrimPrefix(d, module)
			top, _, _ := strings.Cut(name, "/")
			if d != name && slices.Contains([]string{"storage", "search", "api", "ui", "agent"}, top) {
				t.Errorf("%s reaches %s", self, name)
			}
			if self == "accounts" && (top == "sso" || d == "net/http" || d == "html/template") || self != "accounts" && (top == "accounts" || top == "access") {
				t.Errorf("%s reaches %s", self, name)
			}
		}
	}
	if n != 4 {
		t.Errorf("%d packages were looked at", n)
	}
}
