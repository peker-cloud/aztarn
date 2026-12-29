// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command testrun is `make test`: it runs each suite with
// `go test -json -count=1 -shuffle=<seed>`, keeps the raw streams in
// build/test/<suite>.jsonl, prints the summary and writes
// build/test-report.json (spec 012 R-01, contracts/reports.md).
//
// Suites are separated by build tags: the unit suite is plain `go test`,
// and the golden, storage, integration, e2e and security suites run only
// the tests declared in files with that tag.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/tools/reqcov"
)

var allSuites = []string{"unit", "golden", "storage", "integration", "e2e", "security"}

// offlineSuites run by default.
var offlineSuites = []string{"unit", "golden", "storage", "integration", "e2e", "security"}

func main() {
	suitesFlag := flag.String("suites", os.Getenv("SUITES"), "comma-separated suites (default: all offline suites)")
	race := flag.Bool("race", false, "run with the race detector (CGO_ENABLED=1, tests only)")
	runFlag := flag.String("run", os.Getenv("RUN"), "passed to go test -run")
	seedFlag := flag.Int64("seed", 0, "shuffle seed (default: from the clock)")
	flag.Parse()

	root, err := os.Getwd()
	if err != nil {
		fatal(err)
	}
	suites := offlineSuites
	if *suitesFlag != "" {
		suites = strings.Split(*suitesFlag, ",")
		for _, s := range suites {
			if !slices.Contains(allSuites, s) {
				fatal(fmt.Errorf("unknown suite %q (one of %v)", s, allSuites))
			}
		}
	}
	seed := *seedFlag
	if seed == 0 {
		seed = time.Now().UnixNano() % 1_000_000_000_000
	}
	fmt.Printf("seed %d\n", seed)

	mod, err := reqcov.ModulePath(root)
	if err != nil {
		fatal(err)
	}
	tagged, err := taggedTests(root, mod)
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "build", "test"), 0o755); err != nil {
		fatal(err)
	}

	rep := &Report{Schema: 1, Seed: seed, Go: runtime.Version(), OS: runtime.GOOS + "/" + runtime.GOARCH, Commit: gitCommit(root), Kernel: kernel()}
	outcomes := map[string]reqcov.Outcome{}
	for _, name := range suites {
		fmt.Printf("== %s\n", name)
		s, golden, out := runSuite(root, name, tagged[name], seed, *race, *runFlag)
		rep.Suites = append(rep.Suites, s)
		rep.Golden = append(rep.Golden, golden...)
		for k, v := range out {
			if v == reqcov.Fail || outcomes[k] == reqcov.NotRun {
				outcomes[k] = v
			}
		}
	}

	cat, err := reqcov.LoadCatalog(root)
	if err != nil {
		fatal(err)
	}
	anns, _, err := reqcov.Scan(root, mod)
	if err != nil {
		fatal(err)
	}
	rep.Requirements, _ = reqcov.Compute(cat, anns, outcomes, os.Getenv("STRICT_REQ") == "1")
	for _, s := range rep.Suites {
		rep.Totals.Passed += s.Passed
		rep.Totals.Failed += s.Failed
		if s.Status == "skipped" {
			rep.Totals.SkippedSuites++
		}
	}
	for _, c := range rep.Requirements {
		switch c.Status {
		case reqcov.Uncovered:
			rep.Totals.UncoveredEnforced++
		case reqcov.Pending:
			rep.Totals.Pending++
		}
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	if err := os.WriteFile(filepath.Join(root, "build", "test-report.json"), append(b, '\n'), 0o644); err != nil {
		fatal(err)
	}
	fmt.Println()
	printSummary(os.Stdout, rep)
	os.Exit(exitCode(rep, os.Getenv("STRICT") == "1"))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "testrun:", err)
	os.Exit(1)
}

// runSuite runs one suite and summarizes it. tests maps package import
// paths to the test functions of a tagged suite (nil for unit).
func runSuite(root, name string, tests map[string][]string, seed int64, race bool, run string) (Suite, []GoldenResult, map[string]reqcov.Outcome) {
	args := []string{"test", "-json", "-count=1", "-shuffle=" + strconv.FormatInt(seed, 10)}
	env := os.Environ()
	if race {
		args = append(args, "-race")
		env = append(env, "CGO_ENABLED=1")
	}
	if name == "unit" {
		if run != "" {
			args = append(args, "-run", run)
		}
		args = append(args, "./...")
	} else {
		if len(tests) == 0 {
			reason := fmt.Sprintf("no %s tests exist yet", name)
			if name == "e2e" || name == "security" {
				reason += " (they come with the screens of spec 005)"
			}
			return Suite{Suite: name, Status: "skipped", SkipReason: reason}, nil, nil
		}
		var names, pkgs []string
		for pkg, ts := range tests {
			pkgs = append(pkgs, pkg)
			names = append(names, ts...)
		}
		sort.Strings(pkgs)
		sort.Strings(names)
		names = slices.Compact(names)
		pattern := "^(" + strings.Join(names, "|") + ")$"
		if run != "" {
			pattern = run
		}
		if name == "integration" {
			// A namespace for each package: the interfaces and sockets of
			// one are not seen by another.
			if ns := namespace(); ns != "" {
				args = append(args, "-exec", ns)
			}
		}
		// Every screen in two languages and themes, and every hostile text in
		// every form, take longer than the 10 minutes that go test has by
		// default.
		args = append(args, "-timeout", "60m", "-tags", name, "-run", pattern)
		args = append(args, pkgs...)
	}
	start := time.Now()
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = env
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stdout
	_ = cmd.Run() // failures are in the stream
	raw := stdout.Bytes()
	_ = os.WriteFile(filepath.Join(root, "build", "test", name+".jsonl"), raw, 0o644)
	s, golden, out, err := summarize(name, bytes.NewReader(raw))
	if err != nil {
		s.Status, s.Failed = "failed", s.Failed+1
		s.Failures = append(s.Failures, err.Error())
	}
	if s.DurationMS == 0 {
		s.DurationMS = time.Since(start).Milliseconds()
	}
	return s, golden, out
}

// namespace is the command that starts a test binary in a network
// namespace of its own, or "" when this host allows none: then the tests
// look for another way or skip. Root keeps its users and groups, which
// some tests need.
func namespace() string {
	args := []string{"unshare", "-rn"}
	if os.Geteuid() == 0 {
		args[1] = "-n"
	}
	if exec.Command(args[0], args[1], "true").Run() != nil {
		return ""
	}
	return strings.Join(args, " ")
}

// taggedTests finds, for each tagged suite, the Test functions declared in
// files whose build constraint selects that suite.
func taggedTests(root, mod string) (map[string]map[string][]string, error) {
	out := map[string]map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if path != root && (strings.HasPrefix(n, ".") || n == "build" || n == "testdata" || n == "vendor" || n == "devtools") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		suite := reqcov.FileSuite(f)
		if suite == "unit" {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		pkg := mod
		if r := filepath.ToSlash(rel); r != "." {
			pkg += "/" + r
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
				if out[suite] == nil {
					out[suite] = map[string][]string{}
				}
				out[suite][pkg] = append(out[suite][pkg], fn.Name.Name)
			}
		}
		return nil
	})
	return out, err
}

func gitCommit(root string) string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = root
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func kernel() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
