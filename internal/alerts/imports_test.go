// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"os/exec"
	"strings"
	"testing"
)

// The engine decides what is true and does not know who is told: it has no
// connection, database or HTML of its own.
//
// Requirements: 009/FR-018, 009/FR-027
func TestImports(t *testing.T) {
	const module = "github.com/peker-cloud/aztarn/internal/"
	out, err := exec.Command("go", "list", "-f", `{{join .Imports " "}}`, ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, d := range strings.Fields(string(out)) {
		p, own := strings.CutPrefix(d, module)
		for _, no := range []string{"storage", "api", "ui", "session", "alerts/", "collector/config", "collector/admin"} {
			if own && strings.HasPrefix(p, no) {
				t.Errorf("alerts imports %s", p)
			}
		}
		if d == "net" || strings.HasPrefix(d, "net/") && d != "net/url" || strings.HasPrefix(d, "html") || d == "database/sql" {
			t.Errorf("alerts imports %s", d)
		}
	}
}
