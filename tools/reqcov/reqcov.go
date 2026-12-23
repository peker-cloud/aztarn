// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package reqcov joins the requirement catalog (FR-xxx lines of every
// specs/NNN-*/spec.md) with the `Requirements:` annotations of tests, and
// computes coverage per requirement (spec 012 FR-007, R-02, R-03).
package reqcov

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Requirement is one FR of one specification (data-model.md, Requirement).
type Requirement struct {
	Spec       string // "012"
	ID         string // "FR-003"
	Text       string
	SpecStatus string // Draft, Planned, Implementing, Implemented
	Deferred   bool   // listed under "## Delivery Passes"
}

// Key returns the qualified ID, for example "012/FR-003".
func (r Requirement) Key() string { return r.Spec + "/" + r.ID }

// Catalog maps qualified IDs to requirements.
type Catalog map[string]Requirement

var (
	specDirRe  = regexp.MustCompile(`^([0-9]{3})-`)
	frRe       = regexp.MustCompile(`^- \*\*(FR-[0-9]{3}[a-z]?)\*\*:\s*(.*)$`)
	statusRe   = regexp.MustCompile(`^\*\*Status\*\*:\s*(\S+)`)
	deferredRe = regexp.MustCompile(`^- (FR-[0-9]{3}[a-z]?)\b`)
	qualRe     = regexp.MustCompile(`^[0-9]{3}/FR-[0-9]{3}[a-z]?$`)
)

// LoadCatalog parses specs/*/spec.md under root.
func LoadCatalog(root string) (Catalog, error) {
	dirs, err := os.ReadDir(filepath.Join(root, "specs"))
	if err != nil {
		return nil, err
	}
	cat := Catalog{}
	for _, d := range dirs {
		m := specDirRe.FindStringSubmatch(d.Name())
		if !d.IsDir() || m == nil {
			continue
		}
		path := filepath.Join(root, "specs", d.Name(), "spec.md")
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		var reqs []Requirement
		status := "Draft"
		deferred := map[string]bool{}
		section := ""
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "## ") {
				section = strings.TrimSpace(line[3:])
			}
			if s := statusRe.FindStringSubmatch(line); s != nil {
				status = s[1]
			}
			if r := frRe.FindStringSubmatch(line); r != nil {
				reqs = append(reqs, Requirement{Spec: m[1], ID: r[1], Text: r[2]})
			}
			if section == "Delivery Passes" {
				if r := deferredRe.FindStringSubmatch(line); r != nil {
					deferred[r[1]] = true
				}
			}
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, r := range reqs {
			r.SpecStatus = status
			r.Deferred = deferred[r.ID]
			cat[r.Key()] = r
		}
	}
	return cat, nil
}

// Annotation is one test's declared requirements (data-model.md, Annotation).
type Annotation struct {
	Test         string   // "<import path>.<TestName>", or a file path for non-Go tests
	Requirements []string // qualified IDs
	Suite        string   // unit, golden, storage, integration, e2e, security
	Pos          string   // file:line
}

// Problem is an annotation error, such as an unknown requirement ID.
type Problem struct{ Pos, Msg string }

func (p Problem) String() string { return p.Pos + ": " + p.Msg }

var suiteTags = []string{"golden", "storage", "integration", "e2e", "security"}

// skipDirs are never scanned.
var skipDirs = map[string]bool{".git": true, "build": true, "vendor": true, "devtools": true, "node_modules": true, "specs": true}

// nonGoTest reports whether a file is a non-Go test asset that may carry a
// "# Requirements:" header.
func nonGoTest(name string) bool {
	for _, suf := range []string{"_test.sh", "_test.ps1", "_test.yml", "_test.yaml", "_test.bats"} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

// Scan finds every annotation under root. modulePath is the Go module path
// of root (for test identifiers).
func Scan(root, modulePath string) ([]Annotation, []Problem, error) {
	var anns []Annotation
	var probs []Problem
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if path != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		switch {
		case strings.HasSuffix(path, "_test.go"):
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			suite := FileSuite(f)
			pkg := modulePath
			if dir := filepath.ToSlash(filepath.Dir(rel)); dir != "." {
				pkg += "/" + dir
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Doc == nil || !isTestFunc(fn.Name.Name) {
					continue
				}
				for _, c := range fn.Doc.List {
					text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
					ids, ok := strings.CutPrefix(text, "Requirements:")
					if !ok {
						continue
					}
					pos := fmt.Sprintf("%s:%d", rel, fset.Position(c.Pos()).Line)
					a := Annotation{Test: pkg + "." + fn.Name.Name, Suite: suite, Pos: pos}
					a.Requirements, probs = parseIDs(ids, pos, probs)
					anns = append(anns, a)
				}
			}
		case nonGoTest(d.Name()):
			fh, err := os.Open(path)
			if err != nil {
				return err
			}
			sc := bufio.NewScanner(fh)
			for n := 1; n <= 20 && sc.Scan(); n++ {
				ids, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "# Requirements:")
				if !ok {
					continue
				}
				pos := fmt.Sprintf("%s:%d", rel, n)
				a := Annotation{Test: rel, Suite: "integration", Pos: pos}
				a.Requirements, probs = parseIDs(ids, pos, probs)
				anns = append(anns, a)
			}
			fh.Close()
		}
		return nil
	})
	return anns, probs, err
}

func isTestFunc(name string) bool {
	for _, p := range []string{"Test", "Fuzz", "Benchmark"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func parseIDs(list, pos string, probs []Problem) ([]string, []Problem) {
	var ids []string
	for _, id := range strings.Split(list, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !qualRe.MatchString(id) {
			probs = append(probs, Problem{pos, fmt.Sprintf("%q is not a qualified requirement ID like 012/FR-003", id)})
			continue
		}
		ids = append(ids, id)
	}
	return ids, probs
}

// FileSuite returns the suite of a test file from its //go:build line.
func FileSuite(f *ast.File) string {
	for _, cg := range f.Comments {
		if cg.Pos() > f.Package {
			break
		}
		for _, c := range cg.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				continue
			}
			for _, tag := range suiteTags {
				// "linux && integration" is in the suite too; a file for
				// Linux alone is in none.
				if expr.Eval(func(t string) bool { return t == tag || t == "linux" }) && !expr.Eval(func(t string) bool { return t == "linux" }) {
					return tag
				}
			}
		}
	}
	return "unit"
}

// Outcome of one test in a test run.
type Outcome int

// Outcomes.
const (
	NotRun Outcome = iota
	Pass
	Fail
)

// Status values (contracts/reports.md, requirements[].status).
const (
	Covered   = "covered"
	Failing   = "failing"
	Uncovered = "uncovered"
	Pending   = "pending"
)

// Coverage is the coverage of one requirement.
type Coverage struct {
	ID         string `json:"id"`
	SpecStatus string `json:"spec_status"`
	Tests      int    `json:"tests"`
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	Status     string `json:"status"`
	// Enforced is true when an uncovered status fails `make check`.
	Enforced bool `json:"-"`
}

// Enforced reports whether coverage of r is enforced: its specification is
// being implemented or is implemented, or strict (release) mode is on.
// Requirements deferred to a later delivery pass are enforced only once the
// specification is Implemented.
func Enforced(r Requirement, strict bool) bool {
	if strict {
		return true
	}
	switch r.SpecStatus {
	case "Implemented":
		return true
	case "Implementing":
		return !r.Deferred
	}
	return false
}

// Compute returns coverage for every requirement of the catalog, sorted by
// ID, and the annotation problems (unknown IDs). results maps a test
// identifier to its outcome; nil means no test run is available, in which
// case annotated requirements count as covered.
func Compute(cat Catalog, anns []Annotation, results map[string]Outcome, strict bool) ([]Coverage, []Problem) {
	byReq := map[string][]string{}
	var probs []Problem
	for _, a := range anns {
		for _, id := range a.Requirements {
			if _, ok := cat[id]; !ok {
				probs = append(probs, Problem{a.Pos, fmt.Sprintf("unknown requirement %s", id)})
				continue
			}
			byReq[id] = append(byReq[id], a.Test)
		}
	}
	keys := make([]string, 0, len(cat))
	for k := range cat {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Coverage, 0, len(keys))
	for _, k := range keys {
		r := cat[k]
		c := Coverage{ID: k, SpecStatus: r.SpecStatus, Tests: len(byReq[k]), Enforced: Enforced(r, strict)}
		for _, test := range byReq[k] {
			switch results[test] {
			case Pass:
				c.Passed++
			case Fail:
				c.Failed++
			}
		}
		switch {
		case c.Failed > 0:
			c.Status = Failing
		case c.Tests > 0 && (results == nil || c.Passed > 0):
			c.Status = Covered
		case c.Enforced:
			c.Status = Uncovered
		default:
			c.Status = Pending
		}
		out = append(out, c)
	}
	return out, probs
}

// ModulePath reads the module path from root/go.mod.
func ModulePath(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(l), "module "); ok {
			return strings.TrimSpace(m), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod has no module line", root)
}
