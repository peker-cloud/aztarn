// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package browser

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// Requirements: 012/FR-012
func TestFind(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	none := func(string) (string, error) { return "", exec.ErrNotFound }
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	if p, err := find(env("/opt/chromium/chrome"), none, "linux", yes); err != nil || p != "/opt/chromium/chrome" {
		t.Errorf("AZTARN_CHROME: %q, %v", p, err)
	}
	if _, err := find(env("/missing"), none, "linux", no); err == nil || !strings.Contains(err.Error(), "AZTARN_CHROME=/missing") {
		t.Errorf("missing AZTARN_CHROME: %v", err)
	}
	onPath := func(name string) (string, error) {
		if name == "google-chrome" {
			return "/usr/bin/google-chrome", nil
		}
		return "", exec.ErrNotFound
	}
	if p, _ := find(env(""), onPath, "linux", no); p != "/usr/bin/google-chrome" {
		t.Errorf("PATH lookup: %q", p)
	}
	if _, err := find(env(""), none, "linux", yes); !errors.Is(err, ErrNotFound) {
		t.Errorf("nothing found: %v", err)
	}
	if p, _ := find(env(""), none, "windows", func(p string) bool { return p == windowsPaths[1] }); p != windowsPaths[1] {
		t.Errorf("windows path: %q", p)
	}
}

// Requirements: 012/FR-012
func TestArgs(t *testing.T) {
	a := Args("/tmp/profile", "file:///tmp/d1.html", 10*time.Second)
	for _, want := range []string{"--headless=new", "--user-data-dir=/tmp/profile", "--virtual-time-budget=10000", "--dump-dom"} {
		if !slices.Contains(a, want) {
			t.Errorf("args %v lack %s", a, want)
		}
	}
	if a[len(a)-1] != "file:///tmp/d1.html" {
		t.Errorf("url is not last: %v", a)
	}
	if slices.Contains(a, "--no-sandbox") {
		t.Error("the sandbox must stay on")
	}
}
