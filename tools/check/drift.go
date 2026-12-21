// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/peker-cloud/aztarn/tools/docgen/gen"
)

// The drift sub-check (R-13, FR-013) regenerates the reference pages in
// memory and fails on any difference from the committed ones, so every
// configuration key, metric and error code is documented in both
// languages, and nobody edits generated pages by hand.

func init() {
	register(Check{Name: "drift", Run: func(c *Ctx) Result { return checkDrift(c.Root, gen.Default(c.Root)) }})
}

func checkDrift(root string, src gen.Sources) Result {
	pages, err := gen.Generate(src)
	if err != nil {
		return Result{Lines: []string{err.Error()}}
	}
	files := gen.Files(pages)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		have, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(n)))
		switch {
		case err != nil:
			out = append(out, fmt.Sprintf("%s: missing; run make docs-gen", n))
		case !bytes.Equal(have, files[n]):
			out = append(out, fmt.Sprintf("%s: differs from a fresh generation; run make docs-gen (never edit generated pages)", n))
		}
	}
	return Result{OK: len(out) == 0, Lines: out}
}
