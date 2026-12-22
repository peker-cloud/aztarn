// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The names sub-check (FR-014, Principle XII):
//   - the authorship line is on overview/what-is-aztarn.md in both
//     languages;
//   - when AZTARN_DENYLIST names a file outside the repository (one name
//     per line: companies, customers, providers or environments the
//     maintainer must never publish), no tracked or untracked-not-ignored
//     file contains any of them. Only file and line are printed, never the
//     name, and the list itself never enters the repository.

// Authorship is the only authorship line (FR-014).
const Authorship = "Benjamín Peker — https://peker.cloud"

var authorshipPages = []string{"docs/en/overview/what-is-aztarn.md", "docs/es/overview/what-is-aztarn.md"}

func init() {
	register(Check{Name: "names", Run: func(c *Ctx) Result {
		return checkNames(c.Root, os.Getenv("AZTARN_DENYLIST"), gitIn(c.Root))
	}})
}

func checkNames(root, denylist string, git gitRunner) Result {
	var out []string
	for _, p := range authorshipPages {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			out = append(out, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		if !bytes.Contains(b, []byte(Authorship)) {
			out = append(out, fmt.Sprintf("%s: the authorship line %q is missing", p, Authorship))
		}
	}
	if denylist == "" {
		return Result{OK: len(out) == 0, Lines: out}
	}
	abs, err := filepath.Abs(denylist)
	if err != nil {
		return Result{Lines: append(out, "names: "+err.Error())}
	}
	if inside(root, abs) {
		return Result{Lines: append(out, "names: AZTARN_DENYLIST points inside the working tree; keep the list outside the repository")}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return Result{Lines: append(out, "names: cannot read AZTARN_DENYLIST: "+err.Error())}
	}
	var names [][]byte
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			names = append(names, bytes.ToLower([]byte(line)))
		}
	}
	list, err := git("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return Result{Lines: append(out, "names: git ls-files: "+err.Error())}
	}
	for rel := range strings.SplitSeq(strings.TrimRight(string(list), "\x00"), "\x00") {
		if rel == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		for i, line := range bytes.Split(bytes.ToLower(data), []byte("\n")) {
			for _, n := range names {
				if bytes.Contains(line, n) {
					out = append(out, fmt.Sprintf("%s:%d: a name from the denylist", rel, i+1))
					break
				}
			}
		}
	}
	return Result{OK: len(out) == 0, Lines: out}
}

// inside reports whether p is root or below it.
func inside(root, p string) bool {
	r, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(r, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
