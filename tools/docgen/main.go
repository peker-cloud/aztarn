// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command docgen regenerates the reference pages under docs/{en,es}
// (`make docs-gen`, spec 012 FR-011, R-13): configuration, metrics, error
// codes, glossary, and the API reference with its OpenAPI document.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/peker-cloud/aztarn/tools/docgen/gen"
)

func main() {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := Run(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Run writes the generated pages under root.
func Run(root string) error {
	pages, err := gen.Generate(gen.Default(root))
	if err != nil {
		return err
	}
	files := gen.Files(pages)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := filepath.Join(root, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, files[n], 0o644); err != nil {
			return err
		}
		fmt.Println("docgen: wrote", n)
	}
	return nil
}
