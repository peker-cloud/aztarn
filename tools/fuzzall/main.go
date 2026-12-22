// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command fuzzall is `make fuzz`: it lists every Fuzz target with
// `go test -list '^Fuzz'` and runs each one for FUZZTIME (default 60s).
// FUZZ is a regular expression matched against "<package>.<Name>" (default
// ".", every target).
// A crash makes Go write the failing input to the package's
// testdata/fuzz/<Name>/ directory, which `go test` then replays; fuzzall
// exits 1 and lists the new files.
//
// With -seed-from-golden it first extracts SIP, SDP, RTCP and HEP payloads
// from testdata/golden/*/capture.pcapng into the corpora of the targets
// named in -seed-map ("sip=internal/sip.FuzzParse,...").
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/peker-cloud/aztarn/internal/golden"
)

// Target is one fuzz target (data-model.md Fuzz target).
type Target struct {
	Package string // import path
	Name    string // FuzzXxx
	Dir     string // package directory
}

// CorpusDir is Fuzz target.corpus_dir.
func (t Target) CorpusDir() string { return filepath.Join(t.Dir, "testdata", "fuzz", t.Name) }

// Runner runs the go command; tests replace it.
type Runner interface {
	// Go runs `go args...` in dir and returns its combined output and
	// whether it exited with status 0.
	Go(dir string, args ...string) ([]byte, bool)
}

type osRunner struct{}

func (osRunner) Go(dir string, args ...string) ([]byte, bool) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return out, err == nil
}

// List returns the fuzz targets of the module at root.
func List(r Runner, root string) ([]Target, error) {
	dirsOut, ok := r.Go(root, "list", "-f", "{{.ImportPath}} {{.Dir}}", "./...")
	if !ok {
		return nil, fmt.Errorf("go list: %s", dirsOut)
	}
	dirs := map[string]string{}
	for l := range strings.Lines(string(dirsOut)) {
		if path, dir, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			dirs[path] = dir
		}
	}
	out, ok := r.Go(root, "test", "-list", "^Fuzz", "-run", "^$", "./...")
	if !ok {
		return nil, fmt.Errorf("go test -list: %s", out)
	}
	return parseList(out, dirs), nil
}

// parseList reads `go test -list` output: target names, then a line
// "ok <package> <time>" (or "?  <package> [no test files]") per package.
func parseList(out []byte, dirs map[string]string) []Target {
	var targets, pending []Target
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		switch {
		case len(f) == 1 && strings.HasPrefix(f[0], "Fuzz"):
			pending = append(pending, Target{Name: f[0]})
		case len(f) >= 2 && (f[0] == "ok" || f[0] == "?"):
			for _, t := range pending {
				t.Package, t.Dir = f[1], dirs[f[1]]
				targets = append(targets, t)
			}
			pending = nil
		}
	}
	return targets
}

// Filter keeps the targets whose "<package>.<Name>" matches the regular
// expression filter (empty: all).
func Filter(targets []Target, filter string) ([]Target, error) {
	if filter == "" {
		return targets, nil
	}
	re, err := regexp.Compile(filter)
	if err != nil {
		return nil, fmt.Errorf("FUZZ: %w", err)
	}
	var out []Target
	for _, t := range targets {
		if re.MatchString(t.Package + "." + t.Name) {
			out = append(out, t)
		}
	}
	return out, nil
}

// corpusFiles lists the files in a target's corpus directory.
func corpusFiles(t Target) map[string]bool {
	files := map[string]bool{}
	entries, _ := os.ReadDir(t.CorpusDir())
	for _, e := range entries {
		files[e.Name()] = true
	}
	return files
}

// RunAll fuzzes each target for fuzztime and returns the new crasher files.
func RunAll(r Runner, w io.Writer, targets []Target, fuzztime string) (crashers []string, failed bool) {
	for _, t := range targets {
		before := corpusFiles(t)
		fmt.Fprintf(w, "== %s.%s (%s)\n", t.Package, t.Name, fuzztime)
		out, ok := r.Go(t.Dir, "test", "-run", "^$", "-fuzz", "^"+t.Name+"$", "-fuzztime", fuzztime, ".")
		if ok {
			continue
		}
		failed = true
		var added []string
		for name := range corpusFiles(t) {
			if !before[name] {
				added = append(added, filepath.Join(t.CorpusDir(), name))
			}
		}
		sort.Strings(added)
		crashers = append(crashers, added...)
		fmt.Fprintf(w, "%s\n", bytes.TrimSpace(out))
		for _, c := range added {
			fmt.Fprintf(w, "new crasher: %s (commit it with the fix; go test replays it)\n", c)
		}
	}
	return crashers, failed
}

// SeedFromGolden writes the payloads of every golden capture into the
// corpora named by seedMap (kind → "<package>.<FuzzName>").
func SeedFromGolden(w io.Writer, root string, targets []Target, seedMap map[string]string) error {
	caps, _ := filepath.Glob(filepath.Join(root, "testdata", "golden", "*", "capture.pcapng"))
	for _, c := range caps {
		seeds, err := golden.ExtractSeeds(c)
		if err != nil {
			return fmt.Errorf("%s: %w", c, err)
		}
		for kind, data := range seeds {
			name, ok := seedMap[kind]
			if !ok {
				continue
			}
			i := slices.IndexFunc(targets, func(t Target) bool {
				return t.Package+"."+t.Name == name || strings.HasSuffix(t.Package+"."+t.Name, "/"+name)
			})
			if i < 0 {
				return fmt.Errorf("seed map: no fuzz target %s", name)
			}
			for _, d := range data {
				if _, err := golden.WriteCorpusFile(targets[i].CorpusDir(), d); err != nil {
					return err
				}
			}
			fmt.Fprintf(w, "%s: %d %s seeds -> %s\n", filepath.Base(filepath.Dir(c)), len(data), kind, targets[i].CorpusDir())
		}
	}
	return nil
}

func parseSeedMap(s string) map[string]string {
	m := map[string]string{}
	for p := range strings.SplitSeq(s, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok {
			m[k] = v
		}
	}
	return m
}

func main() {
	seed := flag.Bool("seed-from-golden", false, "extract seeds from golden captures before fuzzing")
	seedMap := flag.String("seed-map", "", "kind=package.FuzzName pairs for -seed-from-golden (kinds: sip, sdp, rtcp, hep)")
	list := flag.Bool("list", false, "list the targets and exit")
	flag.Parse()
	fuzztime := os.Getenv("FUZZTIME")
	if fuzztime == "" {
		fuzztime = "60s"
	}
	root, _ := os.Getwd()
	targets, err := List(osRunner{}, root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fuzzall:", err)
		os.Exit(1)
	}
	if *seed {
		if err := SeedFromGolden(os.Stdout, root, targets, parseSeedMap(*seedMap)); err != nil {
			fmt.Fprintln(os.Stderr, "fuzzall:", err)
			os.Exit(1)
		}
	}
	if targets, err = Filter(targets, os.Getenv("FUZZ")); err != nil {
		fmt.Fprintln(os.Stderr, "fuzzall:", err)
		os.Exit(1)
	}
	if *list {
		for _, t := range targets {
			fmt.Printf("%s.%s\n", t.Package, t.Name)
		}
		return
	}
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "fuzzall: no fuzz targets match")
		os.Exit(1)
	}
	crashers, failed := RunAll(osRunner{}, os.Stdout, targets, fuzztime)
	fmt.Printf("\n%d targets, %d new crashers\n", len(targets), len(crashers))
	if failed {
		os.Exit(1)
	}
}
