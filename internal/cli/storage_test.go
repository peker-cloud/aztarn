// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every command of spec 003 answers -h and is listed; until its phase
// lands it fails with a message instead of doing nothing.
//
// Requirements: 003/FR-021
func TestStorageCommandTree(t *testing.T) {
	_, help, _ := run(t, "en", "help")
	for _, name := range []string{"standalone", "storage", "backup", "restore"} {
		if !strings.Contains(help, "\n  "+name) {
			t.Errorf("%s is not listed", name)
		}
	}
	for _, args := range [][]string{
		{"standalone"},
		{"storage"},
		{"storage", "check"},
		{"storage", "days"},
		{"storage", "call"},
		{"storage", "maintain"},
		{"storage", "rehydrate"},
		{"backup"},
		{"restore"},
	} {
		code, out, _ := run(t, "es", append(args, "-h")...)
		if code != ExitOK || !strings.HasPrefix(out, "Uso: aztarn "+args[0]) {
			t.Errorf("%v -h: %d %q", args, code, out)
		}
	}
	if code, _, errOut := run(t, "en", "storage", "nope"); code != ExitUsage || !strings.Contains(errOut, "AZ-") {
		t.Errorf("unknown subcommand: %d %q", code, errOut)
	}
	if code, _, errOut := run(t, "en", "backup"); code != CollectorExitRuntime || errOut == "" {
		t.Errorf("pending command: %d %q", code, errOut)
	}
}

// Requirements: 003/FR-025
func TestStorageArguments(t *testing.T) {
	memory := filepath.Join(t.TempDir(), "collector.yaml")
	if err := os.WriteFile(memory, []byte("storage: {backend: memory}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args string
		exit int
	}{
		{"storage call", ExitUsage},
		{"storage call nope", ExitUsage},
		{"storage call 00000000-0000-0000-00000000-00000000", ExitUsage},
		{"storage call a b", ExitUsage},
		{"storage check extra", ExitUsage},
		{"storage days extra", ExitUsage},
		{"storage maintain extra", ExitUsage},
		{"storage days --config " + memory, CollectorExitRuntime},
		{"storage maintain --config " + memory, CollectorExitRuntime},
		{"storage maintain --config nowhere.yaml", CollectorExitConfig},
		{"storage check --config " + memory, CollectorExitRuntime},
		{"storage call 00000000000000000000000000000000 --config " + memory, CollectorExitRuntime},
	} {
		if code, _, errOut := run(t, "en", strings.Fields(c.args)...); code != c.exit || errOut == "" {
			t.Errorf("%s: %d %q", c.args, code, errOut)
		}
	}
}
