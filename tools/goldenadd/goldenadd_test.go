// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/golden"
)

const repo = "../.."

// copyCase copies testdata/golden/basic-call into a temporary case
// directory with the same name.
func copyCase(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "basic-call")
	if err := os.MkdirAll(filepath.Join(dst, "expected"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(repo, "testdata", "golden", "basic-call")
	for _, f := range []string{"case.yaml", "capture.pcapng"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		if f == "case.yaml" {
			b = []byte(strings.Replace(string(b), "reviewed: false", "reviewed: true", 1))
			b = []byte(strings.Replace(string(b), `reviewed_by: ""`, `reviewed_by: "maintainer"`, 1))
		}
		if err := os.WriteFile(filepath.Join(dst, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// Requirements: 012/FR-002
func TestGoldenAddWritesExpectedAndResetsReview(t *testing.T) {
	dir := copyCase(t)
	stale := filepath.Join(dir, "expected", "removed-stage.yaml")
	os.WriteFile(stale, []byte("x: 1\n"), 0o644)
	var out, errb bytes.Buffer
	if code := Run(repo, dir, nil, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, "expected", "packets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(filepath.Join(repo, "testdata", "golden", "basic-call", "expected", "packets.yaml"))
	if !bytes.Equal(got, want) || !golden.IsCanonical(got) {
		t.Error("expected/packets.yaml differs from the committed one or is not canonical")
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("an expected file no stage produces was kept")
	}
	c, err := golden.LoadCase(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Reviewed || c.ReviewedBy != "" || c.Description == "" {
		t.Errorf("case after golden-add: reviewed %v by %q", c.Reviewed, c.ReviewedBy)
	}
	if !strings.Contains(out.String(), "expected/packets.yaml") {
		t.Errorf("stdout %q", out.String())
	}
}

// Requirements: 012/FR-002
func TestGoldenAddRejectsInvalidCases(t *testing.T) {
	for name, breakIt := range map[string]func(dir string){
		"missing case.yaml": func(dir string) { os.Remove(filepath.Join(dir, "case.yaml")) },
		"capture too large": func(dir string) {
			os.WriteFile(filepath.Join(dir, "capture.pcapng"), make([]byte, golden.MaxCaptureSize+1), 0o644)
		},
		"not anonymized": func(dir string) {
			p := filepath.Join(dir, "case.yaml")
			b, _ := os.ReadFile(p)
			os.WriteFile(p, []byte(strings.Replace(string(b), "origin: synthetic", "origin: field-anonymized", 1)), 0o644)
		},
		"unknown requirement": func(dir string) {
			p := filepath.Join(dir, "case.yaml")
			b, _ := os.ReadFile(p)
			os.WriteFile(p, []byte(strings.Replace(string(b), "012/FR-002", "012/FR-999", 1)), 0o644)
		},
	} {
		dir := copyCase(t)
		breakIt(dir)
		var out, errb bytes.Buffer
		if code := Run(repo, dir, nil, &out, &errb); code != 1 || errb.Len() == 0 {
			t.Errorf("%s: exit %d, stderr %q", name, code, errb.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "expected", "packets.yaml")); err == nil {
			t.Errorf("%s: expected files written for an invalid case", name)
		}
	}
}

// With stages, the expected files of the others stay as they are.
//
// Requirements: 012/FR-002
func TestGoldenAddOfSomeStages(t *testing.T) {
	dir := copyCase(t)
	os.MkdirAll(filepath.Join(dir, "expected"), 0o755)
	kept := filepath.Join(dir, "expected", "packets.yaml")
	os.WriteFile(kept, []byte("x: 1\n"), 0o644)
	var out, errb bytes.Buffer
	if code := Run(repo, dir, []string{"measurements", "findings"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if b, _ := os.ReadFile(kept); string(b) != "x: 1\n" {
		t.Error("the file of another stage changed")
	}
	for _, f := range []string{"measurements.yaml", "findings.conservative.yaml", "findings.strict.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, "expected", f)); err != nil {
			t.Error(err)
		}
	}
	if code := Run(repo, dir, []string{"no-such-stage"}, &out, &errb); code != 1 {
		t.Errorf("exit %d with a stage that does not exist", code)
	}
}
