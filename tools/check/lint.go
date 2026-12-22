// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

// Formatting, vet, static analysis and vulnerability scanning. The tools are
// pinned in tools/devtools/go.mod and run with `go tool -modfile=…`, so they
// never enter the product's dependency graph. govulncheck honors GOVULNDB
// (GOVULNDB=file:///path makes it work offline).

const devtools = "-modfile=tools/devtools/go.mod"

func init() {
	register(Check{Name: "gofumpt", Run: func(c *Ctx) Result {
		out, err := command(c.Root, nil, "go", "tool", devtools, "gofumpt", "-l", "cmd", "internal", "tools")
		if err != nil {
			return Result{Lines: append(out, "gofumpt failed: "+err.Error())}
		}
		for i, l := range out {
			out[i] = l + ": not formatted (run gofumpt -w)"
		}
		return Result{OK: len(out) == 0, Lines: out}
	}})
	register(Check{Name: "vet", Run: func(c *Ctx) Result {
		out, err := command(c.Root, nil, "go", "vet", "./...")
		return Result{OK: err == nil, Lines: out}
	}})
	register(Check{Name: "staticcheck", Run: func(c *Ctx) Result {
		out, err := command(c.Root, nil, "go", "tool", devtools, "staticcheck", "./...")
		return Result{OK: err == nil, Lines: out}
	}})
	register(Check{Name: "govulncheck", Run: func(c *Ctx) Result {
		out, err := command(c.Root, nil, "go", "tool", devtools, "govulncheck", "./...")
		return Result{OK: err == nil, Lines: out}
	}})
}
