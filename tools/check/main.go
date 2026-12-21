// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command check runs the `make check` sub-checks. Each sub-check writes its
// findings to build/check/<name>.txt and reports pass or fail; the command
// exits 1 when any sub-check failed.
//
//	go run ./tools/check            # every sub-check
//	go run ./tools/check vet emails # a subset
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Result is the outcome of one sub-check. Lines are findings, one per line,
// written to the report file and echoed when the sub-check fails.
type Result struct {
	OK    bool
	Lines []string
}

// Ctx is what a sub-check gets.
type Ctx struct {
	Root string // repository root
}

// Check is one sub-check.
type Check struct {
	Name string
	Run  func(c *Ctx) Result
}

var registry []Check

func register(c Check) { registry = append(registry, c) }

func main() {
	root, err := findRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "check:", err)
		os.Exit(1)
	}
	if len(os.Args) > 1 && os.Args[1] == "translated" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: check translated <page>")
			os.Exit(1)
		}
		if err := runTranslated(root, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "check:", err)
			os.Exit(1)
		}
		return
	}
	os.Exit(run(&Ctx{Root: root}, os.Args[1:]))
}

func run(c *Ctx, names []string) int {
	selected := registry
	if len(names) > 0 {
		selected = nil
		for _, n := range names {
			i := slices.IndexFunc(registry, func(k Check) bool { return k.Name == n })
			if i < 0 {
				fmt.Fprintf(os.Stderr, "check: unknown sub-check %q\n", n)
				return 1
			}
			selected = append(selected, registry[i])
		}
	}
	dir := filepath.Join(c.Root, "build", "check")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "check:", err)
		return 1
	}
	failed := 0
	for _, k := range selected {
		r := k.Run(c)
		status := "pass"
		if !r.OK {
			status = "FAIL"
			failed++
		}
		body := strings.Join(append(slices.Clone(r.Lines), status), "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, k.Name+".txt"), []byte(body), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "check:", err)
			return 1
		}
		fmt.Printf("%-16s %s\n", k.Name, status)
		if !r.OK || k.Name == "docs" { // docs reports stub counts even when it passes
			for _, l := range r.Lines {
				fmt.Printf("    %s\n", l)
			}
		}
	}
	if failed > 0 {
		fmt.Printf("%d of %d sub-checks failed (reports in build/check/)\n", failed, len(selected))
		return 1
	}
	return 0
}

// findRoot walks up from the working directory to the module root.
func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && bytes.Contains(b, []byte("module github.com/peker-cloud/aztarn\n")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("repository root (go.mod of github.com/peker-cloud/aztarn) not found")
		}
		dir = parent
	}
}

// command runs name with args in dir and returns combined output lines.
func command(dir string, env []string, name string, args ...string) ([]string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return lines(out), err
}

func lines(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		if l := strings.TrimRight(sc.Text(), "\r"); l != "" {
			out = append(out, l)
		}
	}
	return out
}
