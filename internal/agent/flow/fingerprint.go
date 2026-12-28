// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import "github.com/peker-cloud/aztarn/internal/rtp"

// MaxFingerprint is the largest number of hashes per fingerprint.
const MaxFingerprint = 64

// Fingerprint holds the payload hashes of the first packets of a flow
// (research.md R-03). Payloads are hashed in place and never kept.
type Fingerprint struct {
	Want           int   // hashes wanted; 0 disables
	FirstAt        int64 // capture time of the first payload
	FirstSeq       uint16
	FirstTimestamp uint32
	hashes         [MaxFingerprint]uint64
	n              int
	Complete       bool
	Reported       bool // sent in a batch, complete or partial
	// NotLookedAt counts the streams in progress that could have the same
	// audio and had no place in the window (007 R-05).
	NotLookedAt uint32
}

// Hashes returns the hashes computed so far.
func (f *Fingerprint) Hashes() []uint64 { return f.hashes[:f.n] }

// Active reports whether the fingerprint still wants packets.
func (f *Fingerprint) Active() bool {
	return f.Want > 0 && !f.Complete && !f.Reported
}

// Add hashes the payload of one packet, captured at a moment, and reports
// whether the fingerprint just became complete. Packets without payload (cut
// by the kernel filter) are ignored. A payload equal to the one before it
// does not count: silence is the same in every call (007 R-04).
func (f *Fingerprint) Add(h *rtp.Header, payload []byte, at int64) bool {
	if !f.Active() || len(payload) == 0 {
		return false
	}
	hash := FNV1a64(payload)
	if f.n == 0 {
		f.FirstAt, f.FirstSeq, f.FirstTimestamp = at, h.Seq, h.Timestamp
	} else if hash == f.hashes[f.n-1] {
		return false
	}
	f.hashes[f.n] = hash
	f.n++
	if f.n >= min(f.Want, MaxFingerprint) {
		f.Complete = true
		return true
	}
	return false
}

// FNV1a64 is 64-bit FNV-1a, the same values as hash/fnv's New64a, without
// allocating.
func FNV1a64(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}
