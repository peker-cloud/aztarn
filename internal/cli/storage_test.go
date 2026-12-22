// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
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
	if code, _, errOut := run(t, "en", "storage", "rehydrate"); code != CollectorExitRuntime || errOut == "" {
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

// Every storage command works on the files of standalone mode, and none
// creates or changes them.
//
// Requirements: 003/FR-016, 003/FR-025
func TestStorageCommandsSQLite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(t.TempDir(), "standalone.yaml")
	if err := os.WriteFile(path, []byte("storage: {sqlite: {dir: '"+filepath.ToSlash(dir)+"'}, disk: {min_free_pct: 1}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"check", "days", "maintain", "call 00000000000000000000000000000000"} {
		args := append([]string{"storage"}, strings.Fields(name)...)
		code, out, errOut := run(t, "en", append(args, "--standalone", "--config", path)...)
		if code != CollectorExitRuntime || !strings.Contains(out+errOut, "AZ-1201") {
			t.Errorf("%s without files: %d %q %q", name, code, out, errOut)
		}
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("a command created the directory")
	}
	s, err := sqlite.Open(t.Context(), sqlite.Options{Dir: dir}, sqlite.StartOptions{Days: []storage.Date{storage.DateOf(time.Now()).Add(-20)}})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, "es", "storage", "maintain", "--standalone", "--config", path); code != StorageExitRunning || !strings.Contains(errOut, "en ejecución") {
		t.Errorf("maintain while a collector runs: %d %q", code, errOut)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, "en", "storage", "maintain", "--standalone", "--config", path); code != ExitOK || !strings.Contains(out, "Dropped: call of") {
		t.Errorf("maintain: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := run(t, "en", "storage", "call", "00000000000000000000000000000000", "--standalone", "--config", path); code != StorageExitNotFound {
		t.Errorf("call: %d %q", code, errOut)
	}
}

// Requirements: 003/FR-016
func TestDefaultConfig(t *testing.T) {
	const both = config.DefaultPath + config.StandalonePath
	for _, c := range []struct {
		flag       bool
		files      string
		standalone bool
	}{
		{false, both, false},
		{false, "", false},
		{false, config.DefaultPath, false},
		{false, config.StandalonePath, true},
		{true, both, true},
	} {
		got := defaultConfig(c.flag, func(p string) bool { return strings.Contains(c.files, p) })
		if got.standalone != c.standalone || (got.path == config.StandalonePath) != c.standalone {
			t.Errorf("--standalone %v with %q: %+v", c.flag, c.files, got)
		}
	}
}

// Requirements: 003/FR-016
func TestStandaloneCheckConfig(t *testing.T) {
	td := filepath.Join("..", "..", "testdata", "collector")
	if code, _, errOut := run(t, "en", "standalone", "--check-config", "--config", filepath.Join(td, "standalone.yaml")); code != ExitOK {
		t.Errorf("exit %d: %s", code, errOut)
	}
	// Without the defaults of standalone mode the file asks for a server.
	if code, _, _ := run(t, "en", "collector", "--check-config", "--config", filepath.Join(td, "standalone.yaml")); code != CollectorExitConfig {
		t.Errorf("as a collector file: exit %d", code)
	}
	if code, _, errOut := run(t, "es", "standalone", "--check-config", "--config", filepath.Join(td, "invalid.yaml")); code != CollectorExitConfig || errOut == "" {
		t.Errorf("invalid file: exit %d", code)
	}
	if code, _, _ := run(t, "en", "standalone", "nope"); code != ExitUsage {
		t.Errorf("unknown subcommand: exit %d", code)
	}
	if code, _, _ := run(t, "en", "standalone", "--config", "x"); code != ExitUsage {
		t.Errorf("without --check-config: exit %d", code)
	}
}
