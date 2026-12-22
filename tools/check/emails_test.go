// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Addresses are assembled at run time so that this file holds none.
var (
	personal = "carol" + "@" + "mail.invalid"
	fine     = "alice" + "@" + "example.com"
	noreply  = "12345+someone" + "@" + "users.noreply.github.com"
)

func emailsRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".githooks"), 0o755)
	allow, err := os.ReadFile(filepath.Join("..", "..", allowlistFile))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, allowlistFile), allow, 0o644)
	return root
}

// fakeGit answers ls-files with the given files and log with the given
// metadata and patches.
func fakeGit(files []string, meta, patches string) gitRunner {
	return func(args ...string) ([]byte, error) {
		switch {
		case args[0] == "ls-files":
			return []byte(strings.Join(files, "\x00") + "\x00"), nil
		case args[0] == "log" && slices.Contains(args, "-p"):
			return []byte(patches), nil
		case args[0] == "log":
			return []byte(meta), nil
		}
		return nil, errors.New("unexpected git call")
	}
}

// Requirements: 012/FR-015
func TestEmailsInFilesTextAndBinary(t *testing.T) {
	root := emailsRepo(t)
	os.WriteFile(filepath.Join(root, "notes.md"), []byte("line one\ncontact "+fine+"\nwrite to "+personal+"\n"), 0o644)
	pcap := append([]byte{0x0a, 0x0d, 0x0d, 0x0a, 0, 1, 2, '\n'}, []byte("From: <sip:"+personal+">\r\n")...)
	os.WriteFile(filepath.Join(root, "capture.pcapng"), pcap, 0o644)
	os.WriteFile(filepath.Join(root, "clean.go"), []byte("package x // "+noreply+"\n"), 0o644)
	r := checkEmails(root, fakeGit([]string{"notes.md", "capture.pcapng", "clean.go", allowlistFile}, "", ""))
	want := []string{
		"notes.md:3: email address not on the allowlist",
		"capture.pcapng:4: email address not on the allowlist",
	}
	if r.OK || !slices.Equal(r.Lines, want) {
		t.Errorf("got %q, want %q", r.Lines, want)
	}
	for _, l := range r.Lines {
		if strings.Contains(l, "@") {
			t.Errorf("output shows the address: %q", l)
		}
	}
}

// Requirements: 012/FR-015
func TestEmailsInHistory(t *testing.T) {
	root := emailsRepo(t)
	meta := "abc1234" + fieldSep + personal + fieldSep + noreply + fieldSep +
		"feat: x\n\nCo-Authored-By: Claude <noreply@anthropic.com>\nSigned-off-by: Carol <" + personal + ">\n" + recSep +
		"\ndef5678" + fieldSep + noreply + fieldSep + noreply + fieldSep + "fix: y\n" + recSep
	patches := recSep + "abc1234\ndiff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -0,0 +1,2 @@\n+hello\n+mail " + personal + "\n" +
		recSep + "def5678\ndiff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,1 @@\n-mail " + personal + "\n+mail " + fine + "\n"
	r := checkEmails(root, fakeGit(nil, meta, patches))
	want := []string{
		"commit abc1234: author address not on the allowlist",
		"commit abc1234: message line 4: email address not on the allowlist",
		"commit abc1234: added line in a.txt: email address not on the allowlist",
	}
	if r.OK || !slices.Equal(r.Lines, want) {
		t.Errorf("got %q\nwant %q", r.Lines, want)
	}
	if r := checkEmails(root, fakeGit(nil, "", "")); !r.OK {
		t.Errorf("empty history: %q", r.Lines)
	}
}

// Requirements: 012/FR-015
func TestEmailsAllowlistIsShared(t *testing.T) {
	allow, err := loadAllowlist(filepath.Join("..", "..", allowlistFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{fine, noreply, "bob" + "@" + "biloxi.example.org", "noreply" + "@" + "anthropic.com", "git" + "@" + "github.com"} {
		if !allowed(a, allow) {
			t.Errorf("%q should be allowed", a)
		}
	}
	for _, a := range []string{personal, "x" + "@" + "example.company"} {
		if allowed(a, allow) {
			t.Errorf("%q should not be allowed", a)
		}
	}
}
