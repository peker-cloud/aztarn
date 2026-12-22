// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func namesTree(t *testing.T, authorship bool) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"README.md":   "# Project\n\nruns at Example Telecom labs\n",
		"src/main.go": "package main\n\n// talks to the lab of example telecom\n",
		"clean.txt":   "nothing here\n",
	}
	for _, p := range authorshipPages {
		body := "# What Aztarn is\n"
		if authorship {
			body += "\n" + Authorship + "\n"
		}
		files[p] = body
	}
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func lsFiles(root string) gitRunner {
	return func(args ...string) ([]byte, error) {
		var out []string
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, p)
				out = append(out, filepath.ToSlash(rel))
			}
			return nil
		})
		return []byte(strings.Join(out, "\x00") + "\x00"), nil
	}
}

// Requirements: 012/FR-014
func TestAuthorshipLineRequired(t *testing.T) {
	root := namesTree(t, true)
	if r := checkNames(root, "", lsFiles(root)); !r.OK {
		t.Fatalf("authorship present: %v", r.Lines)
	}
	root = namesTree(t, false)
	r := checkNames(root, "", lsFiles(root))
	if r.OK || len(r.Lines) != 2 {
		t.Fatalf("authorship missing in both languages: %v", r.Lines)
	}
	for i, p := range authorshipPages {
		if !strings.HasPrefix(r.Lines[i], p+":") {
			t.Errorf("line %d = %q, want it to name %s", i, r.Lines[i], p)
		}
	}
}

// Requirements: 012/FR-014
func TestDenylistReportsFileAndLineOnly(t *testing.T) {
	root := namesTree(t, true)
	list := filepath.Join(t.TempDir(), "denylist.txt")
	if err := os.WriteFile(list, []byte("# private names\nExample Telecom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := checkNames(root, list, lsFiles(root))
	got := strings.Join(r.Lines, "\n")
	if r.OK || !strings.Contains(got, "README.md:3:") || !strings.Contains(got, "src/main.go:3:") || len(r.Lines) != 2 {
		t.Fatalf("denylist matches = %v", r.Lines)
	}
	if strings.Contains(strings.ToLower(got), "telecom") {
		t.Errorf("the report prints the name: %v", r.Lines)
	}
}

// Requirements: 012/FR-014
func TestDenylistInsideTreeRefused(t *testing.T) {
	root := namesTree(t, true)
	inside := filepath.Join(root, "denylist.txt")
	if err := os.WriteFile(inside, []byte("anything\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := checkNames(root, inside, lsFiles(root))
	if r.OK || !strings.Contains(strings.Join(r.Lines, "\n"), "inside the working tree") {
		t.Errorf("denylist inside the tree: %v", r.Lines)
	}
}
