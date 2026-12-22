// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nodes

import (
	"testing"
	"time"
)

// Requirements: 002/FR-026
func TestEnumValues(t *testing.T) {
	for _, s := range []string{"agent", "hep"} {
		if _, err := ParseKind(s); err != nil {
			t.Errorf("kind %q: %v", s, err)
		}
	}
	for _, s := range []string{"certificate", "hep_key", "none"} {
		if _, err := ParseAuth(s); err != nil {
			t.Errorf("auth %q: %v", s, err)
		}
	}
	for _, s := range []string{"connected", "disconnected", "revoked", "receiving", "idle"} {
		if _, err := ParseConnection(s); err != nil {
			t.Errorf("connection %q: %v", s, err)
		}
	}
	for _, s := range []string{"", "Agent", "sip"} {
		if _, err := ParseKind(s); err == nil {
			t.Errorf("kind %q accepted", s)
		}
		if _, err := ParseAuth(s); err == nil {
			t.Errorf("auth %q accepted", s)
		}
		if _, err := ParseConnection(s); err == nil {
			t.Errorf("connection %q accepted", s)
		}
	}
}

// Requirements: 002/FR-026
func TestAgentDropsPerBoot(t *testing.T) {
	r := New()
	r.AgentDrops("pbx-1", "boot-a", "ring_full", 3)
	r.AgentDrops("pbx-1", "boot-a", "ring_full", 4)
	r.AgentDrops("pbx-1", "boot-a", "queue_full", 1)
	s, _ := r.Get("pbx-1")
	if s.Drops["ring_full"] != 7 || s.Drops["queue_full"] != 1 || s.Kind != KindAgent || s.Auth != AuthCertificate {
		t.Fatalf("boot a: %+v", s)
	}
	r.AgentDrops("pbx-1", "boot-b", "ring_full", 2)
	s, _ = r.Get("pbx-1")
	if s.Drops["ring_full"] != 2 || s.Drops["queue_full"] != 0 || s.BootID != "boot-b" {
		t.Errorf("new boot did not reset: %+v", s)
	}
	// The copy is independent.
	s.Drops["ring_full"] = 99
	if s2, _ := r.Get("pbx-1"); s2.Drops["ring_full"] != 2 {
		t.Error("Get returned shared state")
	}
}

// Requirements: 002/FR-003, 002/FR-026
func TestHEPNodes(t *testing.T) {
	if HEPName("edge-proxy", 2001) != "edge-proxy/2001" {
		t.Errorf("name %q", HEPName("edge-proxy", 2001))
	}
	r := New()
	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	r.HEPPacket("old-pbx", 7, AuthNone, t0)
	r.HEPRefusal("edge-proxy", 2001, AuthHEPKey, "hep_wrong_key", t0)
	s, ok := r.Get("old-pbx/7")
	if !ok || s.Connection != Receiving || s.Auth != AuthNone || s.SourceName != "old-pbx" {
		t.Fatalf("hep node: %+v", s)
	}
	if s, _ := r.Get("edge-proxy/2001"); s.LastRefusal == nil || s.LastRefusal.Reason != "hep_wrong_key" || s.Connection != Idle {
		t.Errorf("refusal: %+v", s)
	}
	r.Sweep(t0.Add(HEPIdleAfter - time.Second))
	if s, _ := r.Get("old-pbx/7"); s.Connection != Receiving {
		t.Error("idle too early")
	}
	r.Sweep(t0.Add(HEPIdleAfter))
	if s, _ := r.Get("old-pbx/7"); s.Connection != Idle {
		t.Error("not idle after 5 minutes")
	}
	if l := r.List(); len(l) != 2 || l[0].ID != "edge-proxy/2001" {
		t.Errorf("list: %+v", l)
	}
	if c := r.Count(KindHEP); c[Idle] != 2 {
		t.Errorf("count: %v", c)
	}
}
