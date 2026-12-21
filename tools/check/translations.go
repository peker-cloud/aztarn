// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The translations sub-check enforces constitution Principle VIII: the en
// and es catalogs have the same keys, and every key used in Go code exists
// in both. A key is "used" when it is the string-literal first argument of
// i18n.T, i18n.English, i18n.Key or a method call named T (Localizer.T).

var catalogLangs = []string{"en", "es"}

var keyPattern = regexp.MustCompile(`^[a-z0-9_]+(\.[A-Za-z0-9_-]+)+$`)

// skipDirs are never scanned for Go code.
var skipDirs = map[string]bool{".git": true, "build": true, "testdata": true, "vendor": true, "devtools": true, "node_modules": true}

func init() {
	register(Check{Name: "translations", Run: func(c *Ctx) Result {
		return checkTranslations(c.Root)
	}})
}

func checkTranslations(root string) Result {
	cats := map[string]map[string]string{}
	var out []string
	for _, lang := range catalogLangs {
		p := filepath.Join(root, "internal", "i18n", "catalog", lang+".yaml")
		raw, err := os.ReadFile(p)
		if err != nil {
			return Result{Lines: []string{err.Error()}}
		}
		m := map[string]string{}
		if err := yaml.Unmarshal(raw, &m); err != nil {
			return Result{Lines: []string{fmt.Sprintf("%s: %v", p, err)}}
		}
		cats[lang] = m
	}
	for _, a := range catalogLangs {
		for _, b := range catalogLangs {
			if a == b {
				continue
			}
			for _, k := range sortedKeys(cats[a]) {
				if _, ok := cats[b][k]; !ok {
					out = append(out, fmt.Sprintf("catalog %s: key %q is missing (present in %s)", b, k, a))
				}
			}
		}
	}
	used, err := usedKeys(root)
	if err != nil {
		return Result{Lines: append(out, err.Error())}
	}
	for _, u := range used {
		for _, lang := range catalogLangs {
			if _, ok := cats[lang][u.key]; !ok {
				out = append(out, fmt.Sprintf("%s: key %q is missing in catalog %s", u.pos, u.key, lang))
			}
		}
	}
	return Result{OK: len(out) == 0, Lines: out}
}

type keyUse struct{ key, pos string }

// usedKeys parses every non-test Go file under root and returns catalog
// keys passed as literals to the i18n lookup functions.
func usedKeys(root string) ([]keyUse, error) {
	var uses []keyUse
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := sel.X.(*ast.Ident)
			isI18n := pkg != nil && pkg.Name == "i18n" && (sel.Sel.Name == "T" || sel.Sel.Name == "English" || sel.Sel.Name == "Key")
			if !isI18n && sel.Sel.Name != "T" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			key, err := strconv.Unquote(lit.Value)
			if err != nil || !keyPattern.MatchString(key) {
				return true
			}
			rel, _ := filepath.Rel(root, fset.Position(lit.Pos()).Filename)
			uses = append(uses, keyUse{key: key, pos: fmt.Sprintf("%s:%d", filepath.ToSlash(rel), fset.Position(lit.Pos()).Line)})
			return true
		})
		return nil
	})
	return uses, err
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
