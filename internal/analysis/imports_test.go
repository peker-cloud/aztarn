// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"os/exec"
	"strings"
	"testing"
)

// The analysis and the definitions do not know where calls are stored or how
// they are shown, and the statistics only know the interface of the storage, so that a golden case, a call that closes and
// one that is evaluated again get the same result.
//
// Requirements: 006/FR-039
func TestImportsWithoutStorage(t *testing.T) {
	const module = "github.com/peker-cloud/aztarn/internal/"
	args := []string{"list", "-f", `{{.ImportPath}} {{join .Deps " "}}`}
	for _, p := range []string{"analysis/...", "definitions/...", "quality/..."} {
		args = append(args, module+p)
	}
	out, err := exec.Command("go", args...).Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	n := 0
	for l := range strings.Lines(string(out)) {
		f := strings.Fields(l)
		if len(f) == 0 || strings.HasSuffix(f[0], "/goldenstage") {
			continue
		}
		n++
		for _, d := range f[1:] {
			top, _, _ := strings.Cut(strings.TrimPrefix(d, module), "/")
			// The statistics have views, which read.
			view := strings.TrimPrefix(f[0], module) == "quality" && d == module+"storage"
			if strings.HasPrefix(d, module) && (top == "storage" || top == "ui") && !view {
				t.Errorf("%s reaches %s", strings.TrimPrefix(f[0], module), strings.TrimPrefix(d, module))
			}
		}
	}
	if n < 7 {
		t.Errorf("only %d packages were looked at", n)
	}
}
