// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/pcapio"
)

const anonFixture = "../../testdata/anonymize/identifiers.pcapng"

// Requirements: 012/FR-003
func TestAnonymizeCommand(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.pcapng")
	report := filepath.Join(dir, "report.yaml")
	// Flags before and after the positional arguments.
	code, stdout, stderr := run(t, "en", "anonymize", "--identifiers", "../../testdata/anonymize/identifiers.txt",
		anonFixture, out, "--scrub-agents", "--report", report)
	if code != ExitOK {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.HasPrefix(stdout, "Wrote ") {
		t.Errorf("stdout %q", stdout)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := pcapio.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if cs := r.SectionComments(); len(cs) == 0 || !strings.HasPrefix(cs[0], "anonymized by aztarn "+Version()+"; options=") ||
		!strings.Contains(cs[0], "scrub_agents=true") {
		t.Errorf("section comments %q", cs)
	}
	if _, err := os.Stat(report); err != nil {
		t.Errorf("report: %v", err)
	}

	_, _, stderr = run(t, "es", "anonymize", "--rtp-payload", "keep", anonFixture, filepath.Join(dir, "keep.pcapng"))
	if !strings.Contains(stderr, "Aviso: --rtp-payload keep") {
		t.Errorf("keep warning missing: %q", stderr)
	}

	bad := filepath.Join(dir, "bad.pcap")
	os.WriteFile(bad, []byte("no capture"), 0o644)
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	for _, tc := range []struct {
		args []string
		exit int
		code string
	}{
		{[]string{anonFixture}, ExitUsage, "AZ-2100"},
		{[]string{"--max-ipv4", "763", anonFixture, out}, ExitUsage, "AZ-2100"},
		{[]string{"--rtp-payload", "mute", anonFixture, out}, ExitUsage, "AZ-2100"},
		{[]string{"--time-shift", "later", anonFixture, out}, ExitUsage, "AZ-2100"},
		{[]string{bad, out}, AnonExitInput, "AZ-2110"},
		{[]string{"--max-ipv4", "3", anonFixture, out}, AnonExitPool, "AZ-2120"},
		{[]string{"--mapping", filepath.Join(repo, "m.yaml"), anonFixture, out}, AnonExitMapping, "AZ-2122"},
	} {
		code, _, stderr := run(t, "en", append([]string{"anonymize"}, tc.args...)...)
		if code != tc.exit || !strings.HasPrefix(stderr, tc.code+": ") {
			t.Errorf("%v: exit %d, stderr %q; want %d %s", tc.args, code, stderr, tc.exit, tc.code)
		}
	}
}

// Requirements: 012/FR-003
func TestReplayCommandUsageAndUnavailableSinks(t *testing.T) {
	profile := "../../testdata/synth/profiles/typical.yaml"
	for _, tc := range []struct {
		args []string
		exit int
		code string
	}{
		{[]string{anonFixture}, ExitUsage, "AZ-2100"},                                                               // no sink
		{[]string{"--hep", "udp://192.0.2.1:9060", "--agent", "192.0.2.1:9443", anonFixture}, ExitUsage, "AZ-2100"}, // two sinks
		{[]string{"--agent", "192.0.2.1:9443"}, ExitUsage, "AZ-2100"},                                               // no input
		{[]string{"--agent", "192.0.2.1:9443", "--synth", profile, anonFixture}, ExitUsage, "AZ-2100"},              // both inputs
		{[]string{"--agent", "192.0.2.1:9443", "--speed", "0", anonFixture}, ExitUsage, "AZ-2100"},
		{[]string{"--agent", "192.0.2.1:9443", "--start-at", "yesterday", anonFixture}, ExitUsage, "AZ-2100"},
		{[]string{"--hep", "ftp://192.0.2.1:21", anonFixture}, ExitUsage, "AZ-2100"},
		{[]string{"--agent", "192.0.2.1:9443", anonFixture}, ReplayExitUnavailable, "AZ-2132"},
		{[]string{"--agent", "192.0.2.1:9443", "--synth", profile, "--synth-calls", "3"}, ReplayExitUnavailable, "AZ-2132"},
	} {
		code, _, stderr := run(t, "en", append([]string{"replay"}, tc.args...)...)
		if code != tc.exit || !strings.HasPrefix(stderr, tc.code+": ") {
			t.Errorf("%v: exit %d, stderr %q; want %d %s", tc.args, code, stderr, tc.exit, tc.code)
		}
	}
	if code, out, _ := run(t, "es", "replay", "-h"); code != ExitOK || !strings.Contains(out, "Uso: aztarn replay") {
		t.Errorf("-h: exit %d, %q", code, out)
	}
}
