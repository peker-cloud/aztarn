// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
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
	"testing"
	"unicode"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// constantText finds letters written in the program inside a value that is
// given as data: a literal, also as a part of a sum or a format.
func constantText(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		s, err := strconv.Unquote(x.Value)
		s = regexp.MustCompile(`%[-+# 0-9.]*[a-z]`).ReplaceAllString(s, "")
		return s, x.Kind == token.STRING && err == nil && strings.ContainsFunc(s, unicode.IsLetter)
	case *ast.ParenExpr:
		return constantText(x.X)
	case *ast.BinaryExpr:
		if s, ok := constantText(x.X); ok {
			return s, true
		}
		return constantText(x.Y)
	case *ast.CallExpr:
		if f, ok := x.Fun.(*ast.SelectorExpr); ok && len(x.Args) > 0 && (f.Sel.Name == "Sprintf" || f.Sel.Name == "Sprint" || f.Sel.Name == "Join") {
			for _, a := range x.Args {
				if s, ok := constantText(a); ok {
					return s, true
				}
			}
		}
	}
	return "", false
}

// constants returns the texts of a file that are given as data.
func constants(fset *token.FileSet, f *ast.File) (out []string) {
	ast.Inspect(f, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok || len(c.Args) != 1 {
			return true
		}
		name := ""
		switch fn := c.Fun.(type) {
		case *ast.SelectorExpr:
			name = fn.Sel.Name
		case *ast.Ident:
			name = fn.Name
		}
		if s, ok := constantText(c.Args[0]); ok && name == "Data" {
			out = append(out, fmt.Sprintf("%s: %q", fset.Position(c.Pos()), s))
		}
		return true
	})
	return out
}

// Requirements: 005/FR-005
func TestNoTextOutsideTheCatalogs(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", `package x
var _ = []any{html.Data("Search"), Data("a" + n), html.Data(fmt.Sprintf("%d calls", n)), html.Data(name), html.Data("·"), html.Data(fmt.Sprintf("%d%%", n)), html.T("ui.x")}`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := constants(fset, f); len(got) != 3 {
		t.Fatalf("the check itself finds %q", got)
	}

	literals, inScripts := map[string]bool{}, map[string]bool{}
	key := regexp.MustCompile(`["'](ui\.[a-z0-9_.-]+)["']`)
	visible := regexp.MustCompile("(?:textContent|innerText|title|placeholder|ariaLabel|alt)\\s*=\\s*[\"'`]\\p{L}")
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		switch filepath.Ext(path) {
		case ".js":
			for _, m := range key.FindAllStringSubmatch(string(raw), -1) {
				inScripts[m[1]] = true
			}
			if m := visible.FindString(string(raw)); m != "" {
				t.Errorf("%s: a text that is not of the catalogs: %s", path, m)
			}
		case ".go":
			f, err := parser.ParseFile(fset, path, raw, 0)
			if err != nil {
				return err
			}
			for _, c := range constants(fset, f) {
				t.Errorf("%s: a text that is not of the catalogs", c)
			}
			for _, m := range key.FindAllStringSubmatch(string(raw), -1) {
				if !strings.HasPrefix(m[1], "ui.js.") || m[1] == "ui.js.months" {
					literals[m[1]] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	exists := map[string]bool{}
	for _, k := range i18n.Keys(i18n.Fallback) {
		if !strings.HasPrefix(k, "ui.") {
			continue
		}
		exists[k] = true
		if !literals[k] && !inScripts[k] {
			t.Errorf("%s is not used", k)
		}
	}
	for k := range literals {
		if !exists[k] {
			t.Errorf("%s is not in the catalogs", k)
		}
	}
	for k := range inScripts {
		if !exists[k] || !strings.HasPrefix(k, "ui.js.") {
			t.Errorf("a script uses %s, which it does not get", k)
		}
	}
}
