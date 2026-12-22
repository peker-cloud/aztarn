// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

// Bounds of the full-length set (data-model.md, Full-length entry).
const (
	MaxFullLength            = 512
	MaxFullLengthFingerprint = 128
	FingerprintTTL           = 3 * time.Second
	ReattachInterval         = 50 * time.Millisecond
)

// Purpose is why an endpoint's RTP is returned whole.
type Purpose uint8

// Purposes.
const (
	PurposeFingerprint Purpose = iota
	PurposeCapture
	PurposeLive
)

var purposeNames = [...]string{"fingerprint", "capture", "live"}

func (p Purpose) String() string { return purposeNames[p] }

// Errors of Add.
var (
	ErrSetFull         = errors.New("filter: full-length set is full")
	ErrFingerprintFull = errors.New("filter: fingerprint share of the full-length set is full")
)

// Entry is one full-length entry. Owner is a flow key hash for
// fingerprints and the instruction ID for capture and live audio.
type Entry struct {
	Endpoint  Endpoint
	Purpose   Purpose
	Owner     uint64
	ExpiresAt time.Time // zero: until removed
}

type entryKey struct {
	ep      Endpoint
	purpose Purpose
	owner   uint64
}

// FullLengthSet tracks the entries and when the filter must be
// re-attached. It is owned by the pipeline goroutine and not safe for
// concurrent use.
type FullLengthSet struct {
	max, maxFP   int
	entries      map[entryKey]time.Time
	refs         map[Endpoint]int // entries per endpoint
	fingerprints int
	dirty        bool
	attachedAt   time.Time
}

// NewFullLengthSet returns an empty set with the given caps on distinct
// endpoints and on fingerprint entries.
func NewFullLengthSet(maxEndpoints, maxFingerprint int) *FullLengthSet {
	return &FullLengthSet{
		max: maxEndpoints, maxFP: maxFingerprint,
		entries: map[entryKey]time.Time{}, refs: map[Endpoint]int{},
	}
}

// Add adds or refreshes an entry. A new endpoint is refused when the set
// is full, and a new fingerprint entry when the fingerprint share is
// full.
func (s *FullLengthSet) Add(e Entry) error {
	e.Endpoint.Addr = e.Endpoint.Addr.Unmap()
	k := entryKey{e.Endpoint, e.Purpose, e.Owner}
	if _, ok := s.entries[k]; ok {
		s.entries[k] = e.ExpiresAt
		return nil
	}
	if e.Purpose == PurposeFingerprint && s.fingerprints >= s.maxFP {
		return ErrFingerprintFull
	}
	if s.refs[e.Endpoint] == 0 {
		if len(s.refs) >= s.max {
			return ErrSetFull
		}
		s.dirty = true
	}
	s.entries[k] = e.ExpiresAt
	s.refs[e.Endpoint]++
	if e.Purpose == PurposeFingerprint {
		s.fingerprints++
	}
	return nil
}

func (s *FullLengthSet) remove(k entryKey) {
	if _, ok := s.entries[k]; !ok {
		return
	}
	delete(s.entries, k)
	if k.purpose == PurposeFingerprint {
		s.fingerprints--
	}
	if s.refs[k.ep]--; s.refs[k.ep] == 0 {
		delete(s.refs, k.ep)
		s.dirty = true
	}
}

// Remove removes one entry.
func (s *FullLengthSet) Remove(ep Endpoint, p Purpose, owner uint64) {
	ep.Addr = ep.Addr.Unmap()
	s.remove(entryKey{ep, p, owner})
}

// RemoveOwner removes every entry of an owner and purpose, for example
// when an instruction ends.
func (s *FullLengthSet) RemoveOwner(p Purpose, owner uint64) {
	for k := range s.entries {
		if k.purpose == p && k.owner == owner {
			s.remove(k)
		}
	}
}

// Expire removes the entries whose expiry has passed and returns how
// many were removed.
func (s *FullLengthSet) Expire(now time.Time) int {
	n := 0
	for k, exp := range s.entries {
		if !exp.IsZero() && !now.Before(exp) {
			s.remove(k)
			n++
		}
	}
	return n
}

// Len returns the number of distinct endpoints.
func (s *FullLengthSet) Len() int { return len(s.refs) }

// Count returns the number of entries with a purpose.
func (s *FullLengthSet) Count(p Purpose) int {
	if p == PurposeFingerprint {
		return s.fingerprints
	}
	n := 0
	for k := range s.entries {
		if k.purpose == p {
			n++
		}
	}
	return n
}

// Endpoints returns the distinct endpoints, sorted, for Config.FullLength.
func (s *FullLengthSet) Endpoints() []Endpoint {
	out := make([]Endpoint, 0, len(s.refs))
	for ep := range s.refs {
		out = append(out, ep)
	}
	slices.SortFunc(out, func(a, b Endpoint) int {
		return cmp.Or(a.Addr.Compare(b.Addr), cmp.Compare(a.Port, b.Port))
	})
	return out
}

// Due reports whether the endpoint list changed and the last attach was
// at least ReattachInterval ago, so changes are coalesced.
func (s *FullLengthSet) Due(now time.Time) bool {
	return s.dirty && now.Sub(s.attachedAt) >= ReattachInterval
}

// Attached records that a program with the current endpoints was
// attached at now.
func (s *FullLengthSet) Attached(now time.Time) {
	s.dirty, s.attachedAt = false, now
}
