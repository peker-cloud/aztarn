// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package netns runs an integration test inside new user and network
// namespaces (spec 012 R-05), so it can capture on its own loopback
// interface with AF_PACKET and talk TLS over it without root and without
// touching the host's network.
//
// Use it at the start of a test:
//
//	func TestAgentToCollector(t *testing.T) {
//		if !netns.Run(t) {
//			return // ran (and was reported) inside the namespace
//		}
//		// inside: only "lo", already up
//	}
//
// When unprivileged user namespaces are disabled it falls back to
// `sudo -n unshare --net`; when that is not possible either, the test is
// skipped with the exact sysctl to change.
package netns

import (
	"os"
	"strings"
)

// EnvInside marks the re-executed test binary.
const EnvInside = "AZTARN_NETNS_INSIDE"

// knobs are the kernel settings that disable unprivileged user namespaces,
// with the value that disables them and the command that enables them.
var knobs = []struct{ path, off, fix string }{
	{"/proc/sys/kernel/unprivileged_userns_clone", "0", "sudo sysctl -w kernel.unprivileged_userns_clone=1"},
	{"/proc/sys/kernel/apparmor_restrict_unprivileged_userns", "1", "sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0"},
	{"/proc/sys/user/max_user_namespaces", "0", "sudo sysctl -w user.max_user_namespaces=15000"},
}

// Fixes returns the commands that enable unprivileged user namespaces,
// one per kernel setting (read with readFile) that disables them; none
// when they are enabled.
func Fixes(readFile func(string) ([]byte, error)) []string {
	var fixes []string
	for _, k := range knobs {
		if b, err := readFile(k.path); err == nil && strings.TrimSpace(string(b)) == k.off {
			fixes = append(fixes, k.fix)
		}
	}
	return fixes
}

// SkipMessage explains why the namespace could not be created and how to
// fix it, from the kernel settings read with readFile.
func SkipMessage(readFile func(string) ([]byte, error)) string {
	fixes := Fixes(readFile)
	msg := "no network namespace: unprivileged user namespaces are disabled and sudo -n is not available"
	if len(fixes) > 0 {
		msg += "; run: " + strings.Join(fixes, " && ")
	} else {
		msg += "; allow passwordless sudo for unshare, or enable user namespaces"
	}
	return msg + " (docs/en/testing/prerequisites.md)"
}

// Inside reports whether this process is the re-executed test.
func Inside() bool { return os.Getenv(EnvInside) == "1" }

// runPattern turns a test name into a -test.run pattern that selects
// exactly that test (and its parents for a subtest).
func runPattern(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = "^" + quoteMeta(p) + "$"
	}
	return strings.Join(parts, "/")
}

func quoteMeta(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
