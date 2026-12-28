// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command goldenadd adds or refreshes a golden case (`make golden-add
// CASE=<dir>`, spec 012 contracts/make-targets.md): it validates the case
// directory, runs every registered stage, writes expected/ canonically and
// sets reviewed: false, so a person reads the new results before the case
// counts. Exit 0 written, 1 invalid case.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	_ "github.com/peker-cloud/aztarn/internal/agent/pipeline/goldenstage"     // registers the 001 stages
	_ "github.com/peker-cloud/aztarn/internal/analysis/goldenstage"           // registers the 006 stages
	_ "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage" // registers the 002 assembly stage
	_ "github.com/peker-cloud/aztarn/internal/correlation/goldenstage"        // registers the 007 stage
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/tools/reqcov"
)

func main() {
	if len(os.Args) != 2 && len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: goldenadd <case-dir> [stage,...]")
		os.Exit(1)
	}
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var stages []string
	if len(os.Args) == 3 && os.Args[2] != "" {
		stages = strings.Split(os.Args[2], ",")
	}
	os.Exit(Run(root, os.Args[1], stages, os.Stdout, os.Stderr))
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("goldenadd: run inside the repository")
		}
		dir = parent
	}
}

// Run adds the case in dir. root is the repository root, for the
// requirement catalog. With stages, the expected files of the others stay.
func Run(root, dir string, stages []string, stdout, stderr io.Writer) int {
	c, err := golden.LoadCase(dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cat, err := reqcov.LoadCatalog(root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	known := func(id string) bool { _, ok := cat[id]; return ok }
	// expected/ is about to be rewritten: validate everything else first,
	// then the expected files the stages produce.
	if errs := c.Validate(golden.ValidateOptions{KnownRequirement: known}); len(errs) > 0 {
		failed := false
		for _, e := range errs {
			if !strings.Contains(e.Error(), "expected/") {
				fmt.Fprintln(stderr, e)
				failed = true
			}
		}
		if failed {
			return 1
		}
	}
	files, err := golden.Generate(c, stages...)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := writeExpected(c.ExpectedDir(), files, len(stages) == 0); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := markUnreviewed(filepath.Join(dir, "case.yaml")); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(stdout, "golden-add: %s: wrote expected/%s; set reviewed: false\n", c.ID, strings.Join(names, ", expected/"))
	fmt.Fprintln(stdout, "golden-add: read the expected files, then set reviewed: true and reviewed_by in case.yaml")
	return 0
}

// writeExpected writes the stage outputs and removes expected files that
// no stage produces any more, if all of them ran.
func writeExpected(dir string, files map[string][]byte, all bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if _, keep := files[e.Name()]; !keep && all && strings.HasSuffix(e.Name(), ".yaml") {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	for name, b := range files {
		if !golden.IsCanonical(b) {
			return fmt.Errorf("golden-add: stage output %s is not canonical", name)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

var (
	reviewedRe   = regexp.MustCompile(`(?m)^reviewed:.*$`)
	reviewedByRe = regexp.MustCompile(`(?m)^reviewed_by:.*$`)
)

// markUnreviewed sets reviewed: false and clears reviewed_by, keeping the
// rest of case.yaml as written.
func markUnreviewed(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(b)
	set := func(re *regexp.Regexp, line string) {
		if re.MatchString(s) {
			s = re.ReplaceAllLiteralString(s, line)
			return
		}
		if !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += line + "\n"
	}
	set(reviewedRe, "reviewed: false")
	set(reviewedByRe, `reviewed_by: ""`)
	return os.WriteFile(path, []byte(s), 0o644)
}
