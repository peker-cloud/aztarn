// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The analysis has nothing to act with: its packages start no program, open
// no connection or file, and know neither the agents nor who could send an
// alert. Findings are values that it returns.
//
// Requirements: 006/FR-017
func TestAnalysisCannotAct(t *testing.T) {
	const module = "github.com/peker-cloud/aztarn/internal/"
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, module+"analysis", module+"analysis/rules", module+"analysis/emodel", module+"definitions/trunk").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	mayUse := []string{"analysis", "analysis/emodel", "definitions", "i18n", "proto/agent/v1", "proto/call/v1", "sdp", "sip", "collector/writeq"}
	n := 0
	for l := range strings.Lines(string(out)) {
		f := strings.Fields(l)
		n++
		for _, d := range f[1:] {
			own, ours := strings.CutPrefix(d, module)
			switch {
			case ours && !slices.Contains(mayUse, own),
				!ours && (d == "os" || strings.HasPrefix(d, "os/") || d == "net" || strings.HasPrefix(d, "net/http") || strings.HasPrefix(d, "log") || d == "syscall"):
				t.Errorf("%s uses %s", strings.TrimPrefix(f[0], module), d)
			}
		}
	}
	if n != 4 {
		t.Errorf("%d packages were looked at", n)
	}
}
