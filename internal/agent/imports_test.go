// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The packages of the agent do not depend on search, API, web UI
// and the analysis of calls. The one way to
// them is internal/cli, which holds the commands of every mode of the
// single binary (001 T110).
//
// Requirements: 004/FR-031, 005/FR-030, 006/FR-039, 007/FR-008
func TestImportsWithoutSearch(t *testing.T) {
	const module = "github.com/peker-cloud/aztarn/internal/"
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "-deps", ".", "./...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	imports := map[string][]string{}
	for l := range strings.Lines(string(out)) {
		if f := strings.Fields(l); len(f) > 0 {
			imports[f[0]] = f[1:]
		}
	}
	if len(imports[module+"agent"]) == 0 || !slices.Contains(imports[module+"agent"], module+"cli") {
		t.Fatal("internal/agent does not import internal/cli: this test looks at the wrong graph")
	}
	seen := map[string]bool{module + "cli": true}
	var visit func(pkg string, path []string)
	visit = func(pkg string, path []string) {
		if seen[pkg] {
			return
		}
		seen[pkg] = true
		path = append(slices.Clone(path), strings.TrimPrefix(pkg, module))
		top, _, _ := strings.Cut(strings.TrimPrefix(pkg, module), "/")
		if strings.HasPrefix(pkg, module) && slices.Contains([]string{"query", "access", "accesslog", "search", "api", "ui", "session", "calldiff", "analysis", "definitions", "quality", "correlation"}, top) {
			t.Errorf("the agent reaches %s", strings.Join(path, " → "))
		}
		for _, i := range imports[pkg] {
			visit(i, path)
		}
	}
	for pkg := range imports {
		if strings.HasSuffix(pkg, "/goldenstage") {
			continue // of the tests: it is in no program
		}
		if pkg == module+"agent" || strings.HasPrefix(pkg, module+"agent/") {
			visit(pkg, nil)
		}
	}
}
