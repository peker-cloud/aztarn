// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *Files {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Requirements: 002/FR-025
func TestDirectoryChecks(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, ErrDirMode) {
		t.Errorf("missing dir: %v", err)
	}
	if !checkModes {
		t.Skip("file modes carry no permissions on this OS")
	}
	dir := filepath.Join(t.TempDir(), "wide")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); !errors.Is(err, ErrDirMode) || !strings.Contains(err.Error(), "0750") {
		t.Errorf("0750 dir: %v", err)
	}
}

// Requirements: 002/FR-025, 002/FR-026
func TestRoundTrip(t *testing.T) {
	f := newStore(t)
	if n, err := f.Nodes(); err != nil || len(n) != 0 {
		t.Fatalf("empty store: %v %v", n, err)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	nodes := []NodeRecord{
		{ID: "pbx-1", Kind: "agent", FirstEnrolled: now, Cert: Cert{Serial: "0a1b", NotAfter: now.Add(90 * 24 * time.Hour)}, BootID: "b1", LastAppliedSeq: 42},
		{ID: "edge-1", Kind: "agent", Revoked: &Revocation{At: now, Actor: "root"}},
	}
	if err := f.SaveNodes(nodes); err != nil {
		t.Fatal(err)
	}
	got, err := f.Nodes()
	if err != nil || len(got) != 2 || got[0].LastAppliedSeq != 42 || got[1].Revoked == nil || !got[0].Cert.NotAfter.Equal(nodes[0].Cert.NotAfter) {
		t.Fatalf("nodes: %+v %v", got, err)
	}
	used := now.Add(time.Hour)
	tokens := []TokenRecord{{ID: bytes.Repeat([]byte{1}, 16), SecretSHA256: bytes.Repeat([]byte{2}, 32), ExpiresAt: now, NodeName: "edge-2", CreatedBy: Actor{UID: 0, User: "root"}, UsedAt: &used, NodeID: "edge-2"}}
	if err := f.SaveTokens(tokens); err != nil {
		t.Fatal(err)
	}
	gt, err := f.Tokens()
	if err != nil || len(gt) != 1 || !bytes.Equal(gt[0].SecretSHA256, tokens[0].SecretSHA256) || gt[0].UsedAt == nil {
		t.Fatalf("tokens: %+v %v", gt, err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.Dir(), fileTokens)); bytes.Contains(b, []byte("secret\"")) {
		t.Error("a secret field was written")
	}
	if err := f.WriteSecret(FileCAKey, []byte("key")); err != nil {
		t.Fatal(err)
	}
	if b, err := f.ReadSecret(FileCAKey); err != nil || string(b) != "key" {
		t.Errorf("secret: %q %v", b, err)
	}
	if checkModes {
		if fi, _ := os.Stat(filepath.Join(f.Dir(), FileCAKey)); fi.Mode().Perm() != 0o600 {
			t.Errorf("key mode %04o", fi.Mode().Perm())
		}
	}
}

// Requirements: 002/FR-025
func TestLengthLimits(t *testing.T) {
	f := newStore(t)
	long := strings.Repeat("a", MaxNodeID+1)
	if err := f.SaveNodes([]NodeRecord{{ID: long}}); err == nil {
		t.Error("65-character node ID saved")
	}
	if err := f.SaveNodes([]NodeRecord{{ID: long[:MaxNodeID]}}); err != nil {
		t.Errorf("64-character node ID: %v", err)
	}
	tok := TokenRecord{ID: make([]byte, 16), SecretSHA256: make([]byte, 32), NodeName: long}
	if err := f.SaveTokens([]TokenRecord{tok}); err == nil {
		t.Error("65-character node name saved")
	}
	// A file edited by hand is checked on load too.
	if err := os.WriteFile(filepath.Join(f.Dir(), fileNodes), []byte(`[{"id":"`+long+`"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Nodes(); err == nil {
		t.Error("loaded a 65-character node ID")
	}
	if !ValidNodeID("edge-1") || ValidNodeID("Edge_1") || ValidNodeID(long) {
		t.Error("ValidNodeID")
	}
}

// Requirements: 002/FR-025
func TestInterruptedWrite(t *testing.T) {
	f := newStore(t)
	if err := f.SaveNodes([]NodeRecord{{ID: "pbx-1"}}); err != nil {
		t.Fatal(err)
	}
	// A crash between writing the temp file and the rename leaves the temp
	// file behind and the previous content in place.
	stale := filepath.Join(f.Dir(), tempPrefix+fileNodes+"-123")
	if err := os.WriteFile(stale, []byte(`[{"id":"half`), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := Open(f.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Error("stale temp file not removed")
	}
	if n, err := g.Nodes(); err != nil || len(n) != 1 || n[0].ID != "pbx-1" {
		t.Errorf("after interrupted write: %+v %v", n, err)
	}
	entries, _ := os.ReadDir(f.Dir())
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}
