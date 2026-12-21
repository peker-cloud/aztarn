// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

// runTranslated implements `make docs-translated PAGE=<path>`: after a
// translator has updated docs/es/<path>, it records the hash of the
// current docs/en/<path> body in the es page's source_sha256. PAGE may be
// given as "testing/fuzzing.md", "docs/en/testing/fuzzing.md" or
// "docs/es/testing/fuzzing.md".
func runTranslated(root, page string) error {
	rel := filepath.ToSlash(page)
	for _, p := range []string{"docs/en/", "docs/es/"} {
		rel = strings.TrimPrefix(rel, p)
	}
	enPath := filepath.Join(root, "docs", "en", filepath.FromSlash(rel))
	esPath := filepath.Join(root, "docs", "es", filepath.FromSlash(rel))
	en, err := os.ReadFile(enPath)
	if err != nil {
		return err
	}
	es, err := os.ReadFile(esPath)
	if err != nil {
		return err
	}
	hash, err := docslib.BodyHash(en)
	if err != nil {
		return fmt.Errorf("docs/en/%s: %w", rel, err)
	}
	updated, err := docslib.SetSourceSHA(es, hash)
	if err != nil {
		return fmt.Errorf("docs/es/%s: %w", rel, err)
	}
	if err := os.WriteFile(esPath, updated, 0o644); err != nil {
		return err
	}
	fmt.Printf("docs-translated: docs/es/%s now matches docs/en/%s (source_sha256 %s)\n", rel, rel, hash[:12])
	return nil
}
