// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The methods do not know where calls are stored, where they come from or
// how they are shown. Only platform has a connection.
//
// Requirements: 007/FR-001
func TestImportsWithoutStorage(t *testing.T) {
	const module = "github.com/peker-cloud/aztarn/internal/"
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Deps " "}}`, ".", "./platform").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	n := 0
	for l := range strings.Lines(string(out)) {
		f := strings.Fields(l)
		n++
		for _, d := range f[1:] {
			top, _, _ := strings.Cut(strings.TrimPrefix(d, module), "/")
			if strings.HasPrefix(d, module) && slices.Contains([]string{"storage", "collector", "api", "ui", "agent"}, top) {
				t.Errorf("%s reaches %s", strings.TrimPrefix(f[0], module), strings.TrimPrefix(d, module))
			}
			if d == "net/http" || d == "html/template" || d == "net" && !strings.HasSuffix(f[0], "/platform") {
				t.Errorf("%s reaches %s", strings.TrimPrefix(f[0], module), d)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d packages were looked at", n)
	}
}
