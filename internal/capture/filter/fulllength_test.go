// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

func ep(i int) Endpoint {
	return Endpoint{netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), uint16(10000 + 2*i)}
}

// Requirements: 001/FR-002, 001/FR-012
func TestFullLengthSet(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	s := NewFullLengthSet(4, 2)
	if s.Due(t0) {
		t.Error("empty set due")
	}
	must := func(e Entry) {
		t.Helper()
		if err := s.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	must(Entry{ep(1), PurposeFingerprint, 11, t0.Add(FingerprintTTL)})
	must(Entry{ep(2), PurposeFingerprint, 12, t0.Add(FingerprintTTL)})
	if err := s.Add(Entry{ep(3), PurposeFingerprint, 13, t0.Add(FingerprintTTL)}); !errors.Is(err, ErrFingerprintFull) {
		t.Errorf("fingerprint share: %v", err)
	}
	// A capture of the same endpoint shares it.
	must(Entry{ep(1), PurposeCapture, 900, time.Time{}})
	must(Entry{ep(3), PurposeCapture, 900, time.Time{}})
	must(Entry{ep(4), PurposeLive, 901, time.Time{}})
	if err := s.Add(Entry{ep(5), PurposeCapture, 900, time.Time{}}); !errors.Is(err, ErrSetFull) {
		t.Errorf("set full: %v", err)
	}
	if s.Len() != 4 || s.Count(PurposeFingerprint) != 2 || s.Count(PurposeCapture) != 2 {
		t.Errorf("len %d fp %d capture %d", s.Len(), s.Count(PurposeFingerprint), s.Count(PurposeCapture))
	}
	if !s.Due(t0) {
		t.Error("changed set not due")
	}
	s.Attached(t0)
	// Mapped addresses count as the same endpoint.
	m := ep(4)
	m.Addr = netip.AddrFrom16(m.Addr.As16())
	must(Entry{m, PurposeLive, 901, time.Time{}})
	if s.Len() != 4 || s.Due(t0.Add(time.Second)) {
		t.Error("refreshing an entry changed the set")
	}

	// Fingerprints expire after 3 s; endpoint 1 stays for the capture.
	if n := s.Expire(t0.Add(FingerprintTTL)); n != 2 {
		t.Errorf("expired %d", n)
	}
	if s.Len() != 3 || s.Count(PurposeFingerprint) != 0 {
		t.Errorf("after expiry: %v", s.Endpoints())
	}
	// Changes within 50 ms of the last attach wait.
	s.Attached(t0.Add(FingerprintTTL))
	s.RemoveOwner(PurposeCapture, 900)
	if s.Due(t0.Add(FingerprintTTL + 10*time.Millisecond)) {
		t.Error("re-attach not coalesced")
	}
	if !s.Due(t0.Add(FingerprintTTL + ReattachInterval)) {
		t.Error("re-attach not due after 50 ms")
	}
	if got := s.Endpoints(); len(got) != 1 || got[0] != ep(4) {
		t.Errorf("endpoints %v", got)
	}
	s.Remove(ep(4), PurposeLive, 901)
	if s.Len() != 0 || PurposeLive.String() != "live" {
		t.Errorf("after remove: %d", s.Len())
	}
}
