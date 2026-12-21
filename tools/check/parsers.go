// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
)

// The parsers-fuzzed sub-check (R-11, constitution: parsers MUST be fuzzed)
// fails when a package with a `//aztarn:parser` line in a non-test file has
// no Fuzz function in its test files.

var (
	parserMarkRe = regexp.MustCompile(`(?m)^//aztarn:parser\s*$`)
	fuzzFuncRe   = regexp.MustCompile(`(?m)^func Fuzz[A-Z0-9_]\w*\(\s*\w+ \*testing\.F\s*\)`)
)

func init() {
	register(Check{Name: "parsers-fuzzed", Run: func(c *Ctx) Result { return checkParsersFuzzed(c.Root) }})
}

func checkParsersFuzzed(root string) Result {
	parsers := map[string]bool{}
	fuzzed := map[string]bool{}
	scan := func(tests bool, re *regexp.Regexp, into map[string]bool) error {
		return walkGo(root, tests, func(p, rel string) error {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if re.Match(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))) {
				into[path.Dir(rel)] = true
			}
			return nil
		})
	}
	if err := scan(false, parserMarkRe, parsers); err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	if err := scan(true, fuzzFuncRe, fuzzed); err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	var out []string
	for dir := range parsers {
		if !fuzzed[dir] {
			out = append(out, fmt.Sprintf("%s: marked //aztarn:parser but has no Fuzz function", dir))
		}
	}
	sort.Strings(out)
	ok := len(out) == 0
	out = append(out, fmt.Sprintf("%d parser packages, %d without fuzzing", len(parsers), len(out)))
	return Result{OK: ok, Lines: out}
}
