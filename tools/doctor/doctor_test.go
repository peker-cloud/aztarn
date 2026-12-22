// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

type fakeEnv struct {
	goos  string
	vars  map[string]string
	paths map[string]bool
	files map[string]string
	cmds  map[string]string // "name args" → stdout; missing means failure
}

func (f fakeEnv) Getenv(k string) string { return f.vars[k] }
func (f fakeEnv) LookPath(p string) (string, error) {
	if f.paths[p] {
		return "/usr/bin/" + p, nil
	}
	return "", errors.New("not found")
}

func (f fakeEnv) Run(name string, args ...string) bool {
	_, ok := f.cmds[name+" "+strings.Join(args, " ")]
	return ok
}
func (f fakeEnv) GOOS() string { return f.goos }
func (f fakeEnv) ReadFile(p string) ([]byte, error) {
	if s, ok := f.files[strings.ReplaceAll(p, "\\", "/")]; ok {
		return []byte(s), nil
	}
	return nil, errors.New("missing")
}

func (f fakeEnv) Output(_ []string, name string, args ...string) (string, bool) {
	s, ok := f.cmds[name+" "+strings.Join(args, " ")]
	return s, ok
}

func complete() fakeEnv {
	return fakeEnv{
		goos:  "linux",
		vars:  map[string]string{"AZTARN_TEST_PG_DSN": "postgres://localhost/x"},
		paths: map[string]bool{"chromium": true},
		files: map[string]string{"r/go.mod": "module x\n\ngo 1.27\n\ntoolchain go1.27.1\n", "/proc/sys/user/max_user_namespaces": "15000\n"},
		cmds:  map[string]string{"go env GOVERSION": "go1.27.1\n", "go mod verify": "all modules verified\n"},
	}
}

// Requirements: 012/FR-001
func TestAllPrerequisitesPresent(t *testing.T) {
	var buf bytes.Buffer
	if code := Print(&buf, Diagnose(complete(), "r")); code != 0 {
		t.Fatalf("exit %d:\n%s", code, buf.String())
	}
	if strings.Contains(buf.String(), "MISSING") {
		t.Error(buf.String())
	}
}

// Requirements: 012/FR-001
func TestEachMissingPrerequisiteHasItsFix(t *testing.T) {
	env := complete()
	env.vars = nil
	env.paths = nil
	env.cmds = map[string]string{"go env GOVERSION": "go1.26.0\n"}
	env.files["/proc/sys/kernel/unprivileged_userns_clone"] = "0\n"
	var buf bytes.Buffer
	if code := Print(&buf, Diagnose(env, "r")); code != 1 {
		t.Fatalf("exit %d", code)
	}
	out := buf.String()
	for _, want := range []string{
		"MISSING  Go toolchain         go1.26.0", "install go1.27.1",
		"MISSING  Go module cache", "go mod download",
		"MISSING  PostgreSQL", "make pull-test-images",
		"MISSING  Chromium", "AZTARN_CHROME",
		"MISSING  User namespaces", "sudo sysctl -w kernel.unprivileged_userns_clone=1",
		"MISSING  sudo -n (fallback)",
		"docs/en/testing/prerequisites.md",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	other := complete()
	other.goos = "windows"
	buf.Reset()
	Print(&buf, Diagnose(other, "r"))
	if !strings.Contains(buf.String(), "run the integration suite on Linux") {
		t.Errorf("non-Linux report:\n%s", buf.String())
	}
}

// Requirements: 012/FR-001
func TestPullTestImages(t *testing.T) {
	env := complete()
	var buf bytes.Buffer
	if PullTestImages(env, &buf) != 1 || !strings.Contains(buf.String(), "neither docker nor podman") {
		t.Errorf("without engines: %s", buf.String())
	}
	env.paths = map[string]bool{"podman": true}
	for k := range env.cmds {
		delete(env.cmds, k)
	}
	buf.Reset()
	if PullTestImages(env, &buf) != 1 {
		t.Error("a failed pull returned 0")
	}
	env.cmds["podman pull "+imageForTest()] = ""
	buf.Reset()
	if PullTestImages(env, &buf) != 0 || !strings.Contains(buf.String(), "@sha256:") {
		t.Errorf("pull: %s", buf.String())
	}
}

func imageForTest() string { return pg.Image }
