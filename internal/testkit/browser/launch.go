// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package browser finds and runs a local headless Chromium (R-06, R-12).
// This is the minimal launcher the documentation site uses to pre-render
// Mermaid diagrams; the end-to-end harness builds on it.
package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// SkipReason is printed when no browser is found.
const SkipReason = "no Chromium: install chromium or set AZTARN_CHROME (docs/en/testing/prerequisites.md)"

// ErrNotFound means neither AZTARN_CHROME nor PATH names a browser.
var ErrNotFound = errors.New(SkipReason)

// candidates are looked up on PATH, in order.
var candidates = []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"}

// windowsPaths are the usual install locations on Windows developer machines.
var windowsPaths = []string{
	`C:\Program Files\Google\Chrome\Application\chrome.exe`,
	`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
	`C:\Program Files\Chromium\Application\chrome.exe`,
}

// Find returns the browser to run: AZTARN_CHROME when set, otherwise the
// first candidate on PATH.
func Find() (string, error) {
	return find(os.Getenv, exec.LookPath, runtime.GOOS, fileExists)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func find(getenv func(string) string, lookPath func(string) (string, error), goos string, exists func(string) bool) (string, error) {
	if p := getenv("AZTARN_CHROME"); p != "" {
		if !exists(p) {
			return "", fmt.Errorf("AZTARN_CHROME=%s: no such file", p)
		}
		return p, nil
	}
	for _, c := range candidates {
		if p, err := lookPath(c); err == nil {
			return p, nil
		}
	}
	if goos == "windows" {
		for _, p := range windowsPaths {
			if exists(p) {
				return p, nil
			}
		}
	}
	return "", ErrNotFound
}

// Args returns the command line that loads url headless, lets its scripts
// run for budget of virtual time, and prints the resulting DOM.
func Args(profileDir, url string, budget time.Duration) []string {
	return []string{
		"--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--disable-background-networking", "--disable-sync",
		"--user-data-dir=" + profileDir,
		fmt.Sprintf("--virtual-time-budget=%d", budget.Milliseconds()),
		"--dump-dom", url,
	}
}

// DumpDOM runs the browser on url and returns the serialized DOM after
// the page's scripts ran. Each run uses a fresh, temporary profile.
func DumpDOM(ctx context.Context, chrome, url string, budget time.Duration) ([]byte, error) {
	profile, err := os.MkdirTemp("", "aztarn-chrome-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(profile)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, chrome, Args(profile, url, budget)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w: %s", chrome, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return stdout.Bytes(), nil
}
