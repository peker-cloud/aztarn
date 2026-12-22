// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Requirements: 001/FR-026
func TestAgentCheckConfig(t *testing.T) {
	good := writeConfig(t, "collector:\n  addresses: [\"collector.example.net:9060\"]\ncapture:\n  interfaces: [eth0]\n")
	code, out, errOut := run(t, "en", "agent", "--check-config", "--no-system", "--config", good)
	if code != 0 || !strings.Contains(out, "is valid") || errOut != "" {
		t.Errorf("valid: %d %q %q", code, out, errOut)
	}
	code, out, _ = run(t, "es", "agent", "--check-config", "--no-system", "--config", good)
	if code != 0 || !strings.Contains(out, "es válida") {
		t.Errorf("spanish: %d %q", code, out)
	}

	bad := writeConfig(t, "collector:\n  addresses: [nohost]\ncapture:\n  interfaces: [eth0]\nbatch:\n  interval: 30s\n")
	code, _, errOut = run(t, "es", "agent", "--check-config", "--no-system", "--config", bad)
	if code != AgentExitConfig {
		t.Errorf("invalid: exit %d", code)
	}
	for _, want := range []string{"AZ-1040: invalid configuration at collector.addresses[0]", "AZ-1041: configuration value out of range at batch.interval"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}

	unknown := writeConfig(t, "colector: {}\n")
	if code, _, errOut := run(t, "en", "agent", "--check-config", "--config", unknown); code != AgentExitConfig || !strings.Contains(errOut, "colector") {
		t.Errorf("unknown key: %d %q", code, errOut)
	}
	if code, _, errOut := run(t, "en", "agent", "--check-config", "--config", filepath.Join(t.TempDir(), "missing.yaml")); code != AgentExitConfig || !strings.HasPrefix(errOut, "AZ-1040") {
		t.Errorf("missing file: %d %q", code, errOut)
	}
}

// Requirements: 001/FR-026
func TestAgentCommandGroup(t *testing.T) {
	if code, out, _ := run(t, "en", "agent", "--help"); code != 0 || !strings.Contains(out, "aztarn agent run") {
		t.Errorf("help: %d %q", code, out)
	}
	if code, _, _ := run(t, "en", "agent"); code != ExitUsage {
		t.Errorf("no subcommand: %d", code)
	}
	if code, _, errOut := run(t, "en", "agent", "fly"); code != ExitUsage || !strings.HasPrefix(errOut, "AZ-2101") {
		t.Errorf("unknown subcommand: %d %q", code, errOut)
	}
	if code, _, errOut := run(t, "en", "agent", "enroll", "--collector", "c.example.net:9061"); code != ExitUsage || !strings.HasPrefix(errOut, "AZ-2100") {
		t.Errorf("enroll without token: %d %q", code, errOut)
	}
	if code, _, _ := run(t, "en", "agent", "status", "--json", "--diag"); code != ExitUsage {
		t.Errorf("status --json --diag: %d", code)
	}
	sock := filepath.Join(t.TempDir(), "agent.sock")
	if code, _, errOut := run(t, "en", "agent", "status", "--socket", sock); code != AgentExitNotRunning || !strings.HasPrefix(errOut, "AZ-1050") {
		t.Errorf("no agent: %d %q", code, errOut)
	}
	bad := writeConfig(t, "log: {level: loud}\n")
	if code, _, _ := run(t, "en", "agent", "run", "--config", bad); code != AgentExitConfig {
		t.Errorf("run with bad config: %d", code)
	}
}
