// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// manyAddresses writes a capture with n distinct IPv4 source addresses,
// taken from the three documentation /24s including .0 and .255 (768 in
// all), so that 763 can be reached without leaving them.
func manyAddresses(t *testing.T, n int) string {
	b := &capBuilder{t: t}
	pools := []string{"192.0.2", "198.51.100", "203.0.113"}
	for i := range n {
		src := fmt.Sprintf("%s.%d:5060", pools[i/256], i%256)
		b.udp(time.Duration(i)*time.Millisecond, src, "192.0.2.1:5060", []byte("hello"))
	}
	path := filepath.Join(t.TempDir(), "many.pcapng")
	writeFrames(t, path, b)
	return path
}

// Requirements: 012/FR-003
func TestIPv4PoolHolds762Addresses(t *testing.T) {
	m := NewMapping()
	seen := map[string]bool{}
	for i := range MaxIPv4 {
		s, err := m.next(pendingEntry{kind: KindIPv4, text: fmt.Sprint(i)}, nil)
		if err != nil {
			t.Fatalf("address %d: %v", i+1, err)
		}
		if seen[s] || !synthetic[KindIPv4].MatchString(s) {
			t.Fatalf("address %d: %q", i+1, s)
		}
		seen[s] = true
	}
	if _, err := m.next(pendingEntry{kind: KindIPv4, text: "x"}, nil); !errcode.Is(err, errcode.AnonIPv4PoolExhausted) {
		t.Errorf("763rd address: %v", err)
	}
}

// Requirements: 012/FR-003
func TestIPv4PoolExhaustionAt763(t *testing.T) {
	// Every test address comes from the documentation ranges, so the 763
	// originals here also occupy the pool; the count check refuses them
	// before any allocation.
	_, out, err := run(t, manyAddresses(t, 763), nil)
	if !errcode.Is(err, errcode.AnonIPv4PoolExhausted) {
		t.Fatalf("763 addresses: %v", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Error("output written although the pool ran out")
	}
	// --max-ipv4 can lower the limit.
	_, _, err = run(t, manyAddresses(t, 10), func(o *Options) { o.MaxIPv4 = 5 })
	if !errcode.Is(err, errcode.AnonIPv4PoolExhausted) {
		t.Errorf("max-ipv4 5 with 10 addresses: %v", err)
	}
}

// Requirements: 012/FR-003
func TestMappingInsideAGitWorkingTreeIsRefused(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	in, _ := fixture(t)
	_, out, err := run(t, in, func(o *Options) { o.MappingOut = filepath.Join(repo, "sub", "mapping.yaml") })
	if !errcode.Is(err, errcode.AnonMappingInRepo) {
		t.Fatalf("got %v", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Error("output written although the mapping was refused")
	}
	if GitWorkingTree(filepath.Join(t.TempDir(), "m.yaml")) != "" {
		t.Error("a directory outside any repository was taken for one")
	}
}

// Requirements: 012/FR-003
func TestSurvivorsFailAndDeleteTheOutput(t *testing.T) {
	// The decimal form of 192.0.2.10 is not rewritten by the literal pass
	// but is searched for by verification.
	ip := netip.MustParseAddr("192.0.2.10").As4()
	dec := uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
	b := &capBuilder{t: t}
	b.udp(0, "192.0.2.10:5060", "198.51.100.30:5060", sipMsg("OPTIONS sip:bob@biloxi.example.org SIP/2.0", []string{
		fmt.Sprintf("X-Source: %d", dec),
		"Call-ID: 0123456789abcdef",
	}, ""))
	in := filepath.Join(t.TempDir(), "in.pcapng")
	writeFrames(t, in, b)
	rep, out, err := run(t, in, nil)
	if !errcode.Is(err, errcode.AnonSurvivors) {
		t.Fatalf("got %v", err)
	}
	if rep.Survivors[KindIPv4] != 1 {
		t.Errorf("survivors %v", rep.Survivors)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Error("output kept despite surviving identifiers")
	}
	// Without verification the same run succeeds (and is the operator's
	// responsibility).
	if _, _, err := run(t, in, func(o *Options) { o.Verify = false }); err != nil {
		t.Errorf("--verify=false: %v", err)
	}
}

// Requirements: 012/FR-003
func TestUnparseableInput(t *testing.T) {
	in := filepath.Join(t.TempDir(), "bad.pcapng")
	if err := os.WriteFile(in, []byte("not a capture at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, in, nil); !errcode.Is(err, errcode.InputUnparseable) {
		t.Errorf("got %v", err)
	}
}
