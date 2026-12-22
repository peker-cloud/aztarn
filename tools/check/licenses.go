// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The licenses sub-check enforces constitution Principle XII: every module
// in the product's build list (`go list -m all`) must be listed in
// tools/check/licenses.yaml with a license on the accepted list. The
// development tools module (tools/devtools) is separate and out of scope.

// accepted holds the SPDX identifiers the constitution accepts.
var accepted = map[string]bool{
	"MIT": true, "BSD-2-Clause": true, "BSD-3-Clause": true, "ISC": true,
	"Apache-2.0": true, "Zlib": true, "0BSD": true, "MPL-2.0": true,
	"LGPL-3.0-only": true, "LGPL-3.0-or-later": true,
	"GPL-3.0-only": true, "GPL-3.0-or-later": true,
	"AGPL-3.0-only": true, "AGPL-3.0-or-later": true,
}

type licenseEntry struct {
	Path    string `yaml:"path"`    // module path; "prefix/..." matches every module below prefix
	License string `yaml:"license"` // SPDX expression with AND / OR
}

type licenseFile struct {
	Modules []licenseEntry `yaml:"modules"`
}

func init() {
	register(Check{Name: "licenses", Run: func(c *Ctx) Result {
		raw, err := os.ReadFile(filepath.Join(c.Root, "tools", "check", "licenses.yaml"))
		if err != nil {
			return Result{Lines: []string{err.Error()}}
		}
		list, err := command(c.Root, nil, "go", "list", "-m", "all")
		if err != nil {
			return Result{Lines: append(list, "go list -m all: "+err.Error())}
		}
		return checkLicenses(raw, list)
	}})
}

// checkLicenses checks the output lines of `go list -m all` (the first line
// is the main module) against the licenses file.
func checkLicenses(licensesYAML []byte, goListAll []string) Result {
	var lf licenseFile
	if err := yaml.Unmarshal(licensesYAML, &lf); err != nil {
		return Result{Lines: []string{"licenses.yaml: " + err.Error()}}
	}
	var out []string
	for _, e := range lf.Modules {
		if ok, bad := licenseAccepted(e.License); !ok {
			out = append(out, fmt.Sprintf("licenses.yaml: %s: %q is not accepted (%s)", e.Path, e.License, bad))
		}
	}
	for i, l := range goListAll {
		if i == 0 {
			continue // main module
		}
		mod := strings.Fields(l)[0]
		e, found := lookupLicense(lf.Modules, mod)
		switch {
		case !found:
			out = append(out, fmt.Sprintf("%s: not listed in tools/check/licenses.yaml", mod))
		default:
			if ok, _ := licenseAccepted(e.License); !ok {
				out = append(out, fmt.Sprintf("%s: license %q is not accepted", mod, e.License))
			}
		}
	}
	return Result{OK: len(out) == 0, Lines: out}
}

func lookupLicense(entries []licenseEntry, mod string) (licenseEntry, bool) {
	best, found := licenseEntry{}, false
	for _, e := range entries {
		match := e.Path == mod
		if p, ok := strings.CutSuffix(e.Path, "/..."); ok {
			match = mod == p || strings.HasPrefix(mod, p+"/")
		}
		if match && (!found || len(e.Path) > len(best.Path)) {
			best, found = e, true
		}
	}
	return best, found
}

// licenseAccepted evaluates an SPDX expression of the form
// "A OR (B AND C)" without nesting beyond one level of parentheses: one
// accepted alternative is enough, and every term of an AND must be
// accepted. It returns the first rejected identifier.
func licenseAccepted(expr string) (bool, string) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false, "empty"
	}
	var firstBad string
	for _, alt := range strings.Split(expr, " OR ") {
		alt = strings.Trim(strings.TrimSpace(alt), "()")
		ok := true
		for _, term := range strings.Split(alt, " AND ") {
			term = strings.Trim(strings.TrimSpace(term), "()")
			if !accepted[term] {
				ok = false
				if firstBad == "" {
					firstBad = term
				}
			}
		}
		if ok {
			return true, ""
		}
	}
	return false, firstBad
}
