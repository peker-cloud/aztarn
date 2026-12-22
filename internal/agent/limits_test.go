// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"

	"github.com/peker-cloud/aztarn/internal/agent/config"
)

// Requirements: 001/FR-028
func TestLimitsAtStartAndAfterReload(t *testing.T) {
	procs, mem := runtime.GOMAXPROCS(0), debug.SetMemoryLimit(-1)
	t.Cleanup(func() {
		runtime.GOMAXPROCS(procs)
		debug.SetMemoryLimit(mem)
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.yaml")
	write := func(body string) *config.Config {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Defaults: one processor and 20 MiB.
	const base = "collector:\n  addresses: [\"collector.example.com:9060\"]\ncapture:\n  interfaces: [eth0]\n"
	ApplyLimits(write(base))
	if runtime.GOMAXPROCS(0) != 1 || debug.SetMemoryLimit(-1) != 20<<20 {
		t.Errorf("defaults: procs %d, limit %d", runtime.GOMAXPROCS(0), debug.SetMemoryLimit(-1))
	}
	// After a reload with new values (what SIGHUP does).
	c, err := Reload(path, nil, write(base+"limits:\n  max_procs: 2\n  memory_soft: 32MiB\n"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOMAXPROCS(0) != 2 || debug.SetMemoryLimit(-1) != 32<<20 || c.Limits.MaxProcs != 2 {
		t.Errorf("after reload: procs %d, limit %d", runtime.GOMAXPROCS(0), debug.SetMemoryLimit(-1))
	}
}

// Requirements: 001/FR-001
func TestKernelAtLeast(t *testing.T) {
	for rel, want := range map[string]bool{
		"6.18.33.2-microsoft-standard-WSL2": true, "3.2.0": true, "3.1.10": false, "2.6.32-754.el6": false, "garbage": false,
	} {
		if KernelAtLeast(rel, 3, 2) != want {
			t.Errorf("%s: want %v", rel, want)
		}
	}
	if id := NewBootID(); len(id) != 36 || id[14] != '4' || id == NewBootID() {
		t.Errorf("boot id %q", id)
	}
}
