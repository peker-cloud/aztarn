// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The sleeps sub-check (R-20) fails on time.Sleep in a _test.go file unless
// the line carries `//aztarn:allow-sleep <reason>`. Tests move time with
// internal/clock's fake clock instead.

var allowSleepRe = regexp.MustCompile(`//aztarn:allow-sleep\s+\S`)

func init() {
	register(Check{Name: "sleeps", Run: func(c *Ctx) Result { return checkSleeps(c.Root) }})
}

func checkSleeps(root string) Result {
	var out []string
	fset := token.NewFileSet()
	err := walkGo(root, true, func(path, rel string) error {
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		timeName := ""
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "time" {
				timeName = "time"
				if imp.Name != nil {
					timeName = imp.Name.Name
				}
			}
		}
		if timeName == "" || timeName == "_" {
			return nil
		}
		lines := bytes.Split(src, []byte("\n"))
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Sleep" {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); !ok || id.Name != timeName {
				return true
			}
			line := fset.Position(sel.Pos()).Line
			if !allowSleepRe.Match(lines[line-1]) {
				out = append(out, fmt.Sprintf("%s:%d: time.Sleep in a test (use internal/clock, or add //aztarn:allow-sleep <reason>)", rel, line))
			}
			return true
		})
		return nil
	})
	if err != nil {
		out = append(out, err.Error())
	}
	return Result{OK: len(out) == 0, Lines: out}
}

// walkGo calls fn for every Go file under root outside skipped directories;
// tests selects _test.go files, otherwise non-test files.
func walkGo(root string, tests bool, fn func(path, rel string) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") != tests {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		return fn(path, filepath.ToSlash(rel))
	})
}
