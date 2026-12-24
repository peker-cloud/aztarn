// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os/exec"
	"strings"
	"testing"
)

// What only tests use never reaches the binary, and neither do the template
// packages: they find methods by name when they run, so the linker would
// keep the methods of the whole program, 2 MiB of resident memory in every
// process, also in the agent (005 R-03).
//
// Requirements: 005/FR-001
func TestNotLinked(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if len(deps) < 100 {
		t.Fatalf("only %d packages", len(deps))
	}
	for _, d := range deps {
		for _, not := range []string{"html/template", "text/template", "testing", "github.com/chromedp/", "github.com/peker-cloud/aztarn/internal/testkit/"} {
			if d == not || strings.HasSuffix(not, "/") && strings.HasPrefix(d, not) {
				t.Errorf("the binary contains %s", d)
			}
		}
	}
}
