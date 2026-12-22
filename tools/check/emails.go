// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// The emails sub-check (R-19, FR-015) looks for email addresses that are
// not on the allowlist in every tracked and untracked-but-not-ignored file,
// read as bytes (captures included), and in the current branch's history:
// author and committer, messages and trailers, and every added patch line.
// It reports where, never the address.

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

const allowlistFile = ".githooks/allowed-emails"

func init() {
	register(Check{Name: "emails", Run: func(c *Ctx) Result { return checkEmails(c.Root, gitIn(c.Root)) }})
}

// gitRunner runs git with the given arguments in the repository.
type gitRunner func(args ...string) ([]byte, error)

func gitIn(root string) gitRunner {
	return func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		return cmd.Output()
	}
}

// loadAllowlist reads one regular expression per line; blank lines and
// '#' comments are skipped.
func loadAllowlist(path string) ([]*regexp.Regexp, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []*regexp.Regexp
	for i, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		re, err := regexp.Compile(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %v", allowlistFile, i+1, err)
		}
		out = append(out, re)
	}
	return out, nil
}

func allowed(addr string, allow []*regexp.Regexp) bool {
	for _, re := range allow {
		if re.MatchString(addr) {
			return true
		}
	}
	return false
}

// hitLines returns the 1-based line numbers of data that hold an address
// not on the allowlist. Binary data is split at '\n' like text.
func hitLines(data []byte, allow []*regexp.Regexp) []int {
	var out []int
	for i, line := range bytes.Split(data, []byte("\n")) {
		for _, m := range emailRe.FindAll(line, -1) {
			if !allowed(string(m), allow) {
				out = append(out, i+1)
				break
			}
		}
	}
	return out
}

func checkEmails(root string, git gitRunner) Result {
	allow, err := loadAllowlist(filepath.Join(root, allowlistFile))
	if err != nil {
		return Result{Lines: []string{"emails: " + err.Error()}}
	}
	var out []string
	list, err := git("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return Result{Lines: []string{"emails: git ls-files: " + err.Error()}}
	}
	for _, rel := range strings.Split(strings.TrimRight(string(list), "\x00"), "\x00") {
		if rel == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue // deleted in the working tree
		}
		for _, n := range hitLines(data, allow) {
			out = append(out, fmt.Sprintf("%s:%d: email address not on the allowlist", rel, n))
		}
	}
	hist, err := scanHistory(git, allow)
	if err != nil {
		out = append(out, "emails: git log: "+err.Error())
	}
	out = append(out, hist...)
	return Result{OK: len(out) == 0, Lines: out}
}

const (
	recSep   = "\x1e"
	fieldSep = "\x1f"
)

// scanHistory checks the current branch: identities, messages (trailers
// included) and added patch lines.
func scanHistory(git gitRunner, allow []*regexp.Regexp) ([]string, error) {
	var out []string
	meta, err := git("log", "--format=%h"+fieldSep+"%ae"+fieldSep+"%ce"+fieldSep+"%B"+recSep)
	if err != nil {
		return nil, err
	}
	out = append(out, scanLogMeta(meta, allow)...)
	patches, err := git("log", "-p", "--no-ext-diff", "--text", "--no-color", "--format="+recSep+"%h")
	if err != nil {
		return out, err
	}
	return append(out, scanPatches(patches, allow)...), nil
}

func scanLogMeta(meta []byte, allow []*regexp.Regexp) []string {
	var out []string
	for _, rec := range strings.Split(string(meta), recSep) {
		rec = strings.TrimLeft(rec, "\n")
		f := strings.SplitN(rec, fieldSep, 4)
		if len(f) != 4 {
			continue
		}
		hash := f[0]
		if f[1] != "" && !allowed(f[1], allow) {
			out = append(out, fmt.Sprintf("commit %s: author address not on the allowlist", hash))
		}
		if f[2] != "" && !allowed(f[2], allow) {
			out = append(out, fmt.Sprintf("commit %s: committer address not on the allowlist", hash))
		}
		for _, n := range hitLines([]byte(f[3]), allow) {
			out = append(out, fmt.Sprintf("commit %s: message line %d: email address not on the allowlist", hash, n))
		}
	}
	return out
}

func scanPatches(patches []byte, allow []*regexp.Regexp) []string {
	var out []string
	hash, file := "", ""
	sc := bufio.NewScanner(bytes.NewReader(patches))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		switch {
		case bytes.HasPrefix(line, []byte(recSep)):
			hash, file = string(line[len(recSep):]), ""
		case bytes.HasPrefix(line, []byte("+++ ")):
			file = strings.TrimPrefix(string(line[4:]), "b/")
		case bytes.HasPrefix(line, []byte("+")):
			if len(hitLines(line[1:], allow)) > 0 {
				out = append(out, fmt.Sprintf("commit %s: added line in %s: email address not on the allowlist", hash, file))
			}
		}
	}
	if err := sc.Err(); err != nil {
		out = append(out, "emails: reading patches: "+err.Error())
	}
	return out
}
