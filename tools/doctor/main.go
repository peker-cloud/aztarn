// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command doctor is `make doctor`: it checks the prerequisites of the test
// suites (contracts/make-targets.md) and prints how to fix each missing
// one. `doctor pull-test-images` is `make pull-test-images`, the one setup
// step that uses the network: it pulls the pinned PostgreSQL image.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/peker-cloud/aztarn/internal/testkit/netns"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

const prereqDoc = "docs/en/testing/prerequisites.md"

// Env is what doctor inspects; tests use a fake.
type Env interface {
	pg.Env
	GOOS() string
	ReadFile(path string) ([]byte, error)
	// Output runs a command with extra environment variables and returns
	// its standard output and whether it exited with status 0.
	Output(env []string, name string, args ...string) (string, bool)
}

type osEnv struct{ pg.Env }

func (osEnv) GOOS() string                      { return runtime.GOOS }
func (osEnv) ReadFile(p string) ([]byte, error) { return os.ReadFile(p) }
func (osEnv) Output(env []string, name string, args ...string) (string, bool) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	return string(out), err == nil
}

// Item is one prerequisite.
type Item struct {
	Name   string
	OK     bool
	Detail string // what was found
	Fix    string // how to fix it when missing
	Suites string // suites that need it
}

var toolchainRe = regexp.MustCompile(`(?m)^toolchain\s+(go\S+)`)

// Diagnose checks every prerequisite. root is the repository root.
func Diagnose(env Env, root string) []Item {
	var items []Item

	// Go toolchain.
	want := "go1.27.5"
	if b, err := env.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		if m := toolchainRe.FindSubmatch(b); m != nil {
			want = string(m[1])
		}
	}
	got, ok := env.Output(nil, "go", "env", "GOVERSION")
	got = strings.TrimSpace(got)
	items = append(items, Item{
		Name: "Go toolchain", OK: ok && got == want, Detail: orNone(got),
		Fix: "install " + want + " (https://go.dev/dl/) or let GOTOOLCHAIN=auto fetch it once", Suites: "all",
	})

	// Module cache: every module present, verified without the network.
	_, ok = env.Output([]string{"GOPROXY=off", "GOFLAGS=-mod=mod"}, "go", "mod", "verify")
	items = append(items, Item{
		Name: "Go module cache", OK: ok, Detail: map[bool]string{true: "all modules present and verified", false: "modules missing or modified"}[ok],
		Fix: "run go mod download once while online", Suites: "all",
	})

	// PostgreSQL option of R-04.
	c := pg.Choose(env)
	items = append(items, Item{
		Name: "PostgreSQL", OK: c.Option != pg.None, Detail: c.Option.String() + " " + c.Detail,
		Fix: "set AZTARN_TEST_PG_DSN, install initdb and postgres (or set AZTARN_PG_BIN), or run make pull-test-images", Suites: "storage",
	})

	// Chromium for the e2e suite and screenshots.
	chromium := env.Getenv("AZTARN_CHROME")
	if chromium == "" {
		for _, n := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
			if p, err := env.LookPath(n); err == nil {
				chromium = p
				break
			}
		}
	}
	items = append(items, Item{
		Name: "Chromium", OK: chromium != "", Detail: orNone(chromium),
		Fix: "install Chromium from your distribution, or set AZTARN_CHROME to its path", Suites: "e2e, screenshots",
	})

	// User namespaces and sudo -n for the integration suite.
	if env.GOOS() != "linux" {
		items = append(items, Item{
			Name: "User namespaces", Detail: "not Linux (" + env.GOOS() + ")",
			Fix: "run the integration suite on Linux", Suites: "integration",
		})
	} else {
		fixes := netns.Fixes(env.ReadFile)
		items = append(items, Item{
			Name: "User namespaces", OK: len(fixes) == 0,
			Detail: map[bool]string{true: "unprivileged user namespaces enabled", false: "disabled"}[len(fixes) == 0],
			Fix:    strings.Join(fixes, " && "), Suites: "integration",
		})
		_, sudo := env.Output(nil, "sudo", "-n", "true")
		items = append(items, Item{
			Name: "sudo -n (fallback)", OK: sudo || len(fixes) == 0,
			Detail: map[bool]string{true: "available", false: "not available"}[sudo],
			Fix:    "only needed when user namespaces are disabled: allow passwordless sudo for unshare", Suites: "integration",
		})
	}
	return items
}

func orNone(s string) string {
	if s == "" {
		return "not found"
	}
	return s
}

// Print writes the report and returns the exit code: 0 when everything is
// present, 1 otherwise.
func Print(w io.Writer, items []Item) int {
	code := 0
	for _, it := range items {
		mark := "ok     "
		if !it.OK {
			mark, code = "MISSING", 1
		}
		fmt.Fprintf(w, "%s  %-20s %s  [%s]\n", mark, it.Name, strings.TrimSpace(it.Detail), it.Suites)
		if !it.OK && it.Fix != "" {
			fmt.Fprintf(w, "         fix: %s\n", it.Fix)
		}
	}
	if code != 0 {
		fmt.Fprintf(w, "\nSuites without their prerequisites are reported as skipped by make test (failed with STRICT=1). See %s.\n", prereqDoc)
	}
	return code
}

// PullTestImages pulls the pinned PostgreSQL image with docker or podman.
func PullTestImages(env Env, w io.Writer) int {
	for _, engine := range []string{"docker", "podman"} {
		if _, err := env.LookPath(engine); err != nil {
			continue
		}
		fmt.Fprintf(w, "%s pull %s\n", engine, pg.Image)
		if out, ok := env.Output(nil, engine, "pull", pg.Image); !ok {
			fmt.Fprint(w, out)
			return 1
		}
		return 0
	}
	fmt.Fprintln(w, "neither docker nor podman is installed; see "+prereqDoc)
	return 1
}

func main() {
	env := osEnv{pg.OSEnv}
	if len(os.Args) > 1 && os.Args[1] == "pull-test-images" {
		os.Exit(PullTestImages(env, os.Stdout))
	}
	root, _ := os.Getwd()
	os.Exit(Print(os.Stdout, Diagnose(env, root)))
}
