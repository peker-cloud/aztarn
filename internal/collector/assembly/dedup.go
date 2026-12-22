// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
)

// fnv64 is FNV-1a 64 of b.
func fnv64(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

// keyOf is the deduplication key of a message (R-11).
func keyOf(s *ingest.SIP) HopKey {
	k := HopKey{CSeq: s.CSeq, CSeqMethod: s.CSeqMethod, Branch: string(s.ViaBranch), ToTag: string(s.ToTag), BodyHash: fnv64(s.Body)}
	if s.IsRequest {
		k.Method = s.Method
	} else {
		k.Status = s.Status
	}
	return k
}

// KeyOf is the hop key of a message, as stored in the detail block.
func KeyOf(s *ingest.SIP) HopKey { return keyOf(s) }

// placement says where an observation goes.
type placement int

const (
	newHop     placement = iota // a message not seen yet
	sameHop                     // a copy of a hop seen on another node
	retransHop                  // the same message again on the same node
)

// place finds the hop an observation of key on node at corrected time
// belongs to (R-11): a hop with the same key seen on another node within
// the window is the same hop; on the same node it is a retransmission.
func place(c *Call, key HopKey, node string, correctedNS, window int64) (placement, *Hop) {
	retrans := false
	var match *Hop
	for _, h := range c.byKey[key] {
		seenHere := false
		near := false
		for i := range h.Observations {
			o := &h.Observations[i]
			if o.Node == node {
				seenHere = true
			}
			if d := o.CorrectedNS - correctedNS; d <= window && d >= -window {
				near = true
			}
		}
		switch {
		case seenHere:
			retrans = true
		case near && match == nil:
			match = h
		}
	}
	switch {
	case match != nil:
		return sameHop, match
	case retrans:
		return retransHop, nil
	}
	return newHop, nil
}
