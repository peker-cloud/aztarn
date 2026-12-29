// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"encoding/hex"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/access/places"
)

// ID identifies a call.
type ID [16]byte

// String is the canonical 8-4-4-4-12 form.
func (id ID) String() string {
	h := hex.EncodeToString(id[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ParseID reads the canonical form.
func ParseID(s string) (id ID, ok bool) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return id, false
	}
	b, err := hex.DecodeString(s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:])
	if err != nil {
		return id, false
	}
	return ID(b), true
}

// Message is a SIP message of a leg, with its position in it.
type Message struct {
	Seq uint32
	Raw []byte
}

// Tags of a dialog.
type Tags struct{ From, To string }

// Flow is one stream of a leg, as a node saw it.
type Flow struct {
	Node      string
	Src, Dst  netip.AddrPort
	Codec     string // empty when it is not known
	Encrypted bool
	Silences  []Pause // its last pauses, in order
}

// Pause is a silence of a stream, from its corrected start.
type Pause struct{ Start, Length int64 }

// Print is the fingerprint of a stream: a hash for each of its payloads.
type Print struct {
	Node     string
	Src, Dst netip.AddrPort
	Hashes   []uint64

	First       int64 // corrected time of the first payload; 0 is not known
	Uncorrected bool  // the offset of the clock of the node is not known
	InProgress  bool  // the stream had started before
	NotLookedAt int   // streams in progress that the node left out
}

// Leg is what the collector knows of a call when it says something about it.
// Times are corrected, in nanoseconds, and 0 is not known.
type Leg struct {
	ID     ID
	CallID string
	Day    int32 // where it is, or would be, stored
	Nodes  []string
	// Tenants and Trunks are those of the call, for who may see it.
	Tenants, Trunks [2]string

	Start, Ringing, Answer, End int64

	Trunk          string // incoming
	Caller, Callee string // digits
	Src, Dst       netip.AddrPort
	Invites        []Message // the initial ones, in every place that saw them
	Dialogs        []Tags
	Refer          int64 // when a REFER was seen
	Flows          []Flow
	Prints         []Print // since the last time

	Closed bool
	// Discarded: it closed and nobody stores it.
	Discarded bool
}

// MaxCallID is the longest Call-ID that another system can give: what an
// agent sends of one is not longer.
const MaxCallID = 256

// Ref names a leg in a link.
type Ref struct {
	ID     ID
	CallID string
	Day    int32
	Start  int64
}

// Places are where the leg was, for the limits of who asks.
func (l *Leg) Places() places.Places {
	return places.Places{Tenants: l.Tenants, Trunks: l.Trunks, Nodes: l.Nodes}
}

func (l *Leg) ref() Ref { return Ref{ID: l.ID, CallID: l.CallID, Day: l.Day, Start: l.Start} }

// Before orders legs by start, and by identifier when it is the same.
func (r Ref) Before(o Ref) bool {
	if r.Start != o.Start {
		return r.Start < o.Start
	}
	return string(r.ID[:]) < string(o.ID[:])
}
