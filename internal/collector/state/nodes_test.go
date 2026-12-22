// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"errors"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 002/FR-003, 002/FR-026
func TestChooseID(t *testing.T) {
	ns, err := OpenNodes(newStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if id := ns.ChooseID("edge-1", "whatever"); id != "edge-1" {
		t.Errorf("intended: %s", id)
	}
	for host, want := range map[string]string{
		"PBX-1.example.com": "pbx-1-example-com", "  ": "agent", "édge_2": "dge-2",
		strings.Repeat("a", 80): strings.Repeat("a", 64),
	} {
		if got := ns.ChooseID("", host); got != want || !ValidNodeID(got) {
			t.Errorf("%q: %q, want %q", host, got, want)
		}
	}
	_ = ns.Enroll("pbx-1", Cert{Serial: "01"}, t0)
	_ = ns.Enroll("pbx-1-2", Cert{Serial: "02"}, t0)
	if id := ns.ChooseID("", "PBX-1"); id != "pbx-1-3" {
		t.Errorf("suffix: %s", id)
	}
	long := strings.Repeat("b", 64)
	_ = ns.Enroll(long, Cert{}, t0)
	if id := ns.ChooseID("", long); len(id) != 64 || !strings.HasSuffix(id, "-2") {
		t.Errorf("long suffix: %s", id)
	}
}

// Requirements: 002/FR-004, 002/FR-025
func TestNodePersistence(t *testing.T) {
	st := newStore(t)
	ns, _ := OpenNodes(st)
	if err := ns.Enroll("edge-1", Cert{Serial: "aa"}, t0); err != nil {
		t.Fatal(err)
	}
	if ns.Resume("edge-1", "boot-1") != 0 {
		t.Error("new boot resumes from 0")
	}
	ns.Applied("edge-1", "boot-1", 7)
	if ns.Resume("edge-1", "boot-1") != 8 || ns.LastApplied("edge-1", "boot-1") != 7 {
		t.Error("resume")
	}
	if err := ns.Flush(); err != nil {
		t.Fatal(err)
	}
	again, _ := OpenNodes(st)
	if again.Resume("edge-1", "boot-1") != 8 {
		t.Error("progress not persisted")
	}
	if again.Resume("edge-1", "boot-2") != 0 || again.LastApplied("edge-1", "boot-1") != 0 {
		t.Error("a new boot resets the sequence")
	}
	if _, err := again.Revoke("nobody", "root", t0); !errcode.Is(err, errcode.CollectorNodeUnknown) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := again.RevokeAudited("edge-1", "root", t0, func(NodeRecord) error { return errors.New("audit full") }); err == nil || again.Revoked("edge-1") {
		t.Fatal("revoked without its audit record")
	}
	r, err := again.Revoke("edge-1", "root", t0)
	if err != nil || r.Revoked == nil || !again.Revoked("edge-1") {
		t.Fatalf("revoke: %v", err)
	}
	third, _ := OpenNodes(st)
	if !third.Revoked("edge-1") || third.Revoked("other") {
		t.Error("revocation not persisted")
	}
	_ = third.Renewed("edge-1", Cert{Serial: "bb"})
	if r, _ := third.Get("edge-1"); r.Cert.Serial != "bb" {
		t.Error("renewal")
	}
	// Re-enrolling with the node's name clears the revocation.
	_ = third.Enroll("edge-1", Cert{Serial: "cc"}, t0)
	if third.Revoked("edge-1") || len(third.List()) != 1 {
		t.Error("re-enrollment")
	}
}
