// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import (
	"errors"
	"net/netip"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/rtp"
)

// Bounds (research.md R-09).
const (
	chunk        = 1024
	IdleForEvict = 30 * time.Second
)

// Key is the 5-tuple of a UDP media flow.
type Key struct{ Src, Dst netip.AddrPort }

// Direction of a flow relative to the dialog's first offer.
type Direction uint8

// Directions.
const (
	OffererToAnswerer Direction = iota
	AnswererToOfferer
)

var dirNames = [...]string{"offerer_to_answerer", "answerer_to_offerer"}

func (d Direction) String() string { return dirNames[d] }

// RTCP packet types counted per flow.
const (
	RTCPSR = iota
	RTCPRR
	RTCPSDES
	RTCPBYE
	RTCPXR
	RTCPEncrypted
	rtcpKinds
)

// Flow is one observed RTP direction matched to an expected endpoint.
type Flow struct {
	Key        Key
	Dialog     dialog.Ref
	MediaIndex int
	Direction  Direction
	Origin     dialog.Origin
	// Set when the flow was matched by port only (NAT): the announced
	// endpoint and the one observed.
	Mismatch  bool
	Announced netip.AddrPort
	Observed  netip.AddrPort
	Encrypted bool // as its description said when it began

	Stats       rtp.Stats
	RTCP        [rtcpKinds]uint64
	Fingerprint Fingerprint

	index uint32
	gen   uint32
	inUse bool

	// Of the window (007 R-05).
	look    *slot
	turn    uint64
	partner Ref // the stream that has the same audio on the other side
}

// Ref identifies a flow slot and generation.
type Ref struct{ Index, Gen uint32 }

// Ref returns the flow's reference.
func (f *Flow) Ref() Ref { return Ref{f.index, f.gen} }

// expectation is an announced endpoint of a dialog's media section.
type expectation struct {
	dialog dialog.Ref
	media  int
	// toward is the direction of packets sent to this endpoint.
	toward Direction
	origin dialog.Origin
	rtcp   bool
	peer   netip.AddrPort // the other side's endpoint of the same section
	secure bool
}

// Errors of Match.
var (
	ErrFull       = errors.New("flow: table full")
	ErrNoExpected = errors.New("flow: no expected endpoint")
)

// Table holds the flows, expected endpoints and candidates. It is owned by
// the pipeline goroutine.
type Table struct {
	Max           int
	MaxCandidates int
	CandidateTTL  time.Duration
	SilenceThresh time.Duration
	FingerprintN  int

	chunks [][]Flow
	n      int
	free   []uint32
	byKey  map[Key]uint32
	active int

	expected map[netip.AddrPort]expectation
	byPort   map[uint16][]netip.AddrPort // announced endpoints by port, for NAT matching
	byDialog map[dialog.Ref][]netip.AddrPort
	flowsOf  map[dialog.Ref][]uint32

	candidates map[Key]*Candidate
	candFree   []*Candidate

	Counters Counters
}

// Counters of the flow table.
type Counters struct {
	Evicted            uint64 // evictions{table="flows"}
	Refused            uint64 // drops{reason="table_full", kind="flow"}
	CandidatesExpired  uint64 // candidates_dropped{reason="expired"}
	CandidatesOverflow uint64 // candidates_dropped{reason="table_full"}
	Promoted           uint64
	Mismatches         uint64
}

// NewTable returns an empty table.
func NewTable(maxFlows, maxCandidates int) *Table {
	return &Table{
		Max: maxFlows, MaxCandidates: maxCandidates, CandidateTTL: 2 * time.Second,
		SilenceThresh: time.Second, FingerprintN: 20,
		byKey: map[Key]uint32{}, expected: map[netip.AddrPort]expectation{},
		byPort: map[uint16][]netip.AddrPort{}, byDialog: map[dialog.Ref][]netip.AddrPort{},
		flowsOf: map[dialog.Ref][]uint32{}, candidates: map[Key]*Candidate{},
	}
}

// Len returns the number of active flows.
func (t *Table) Len() int { return t.active }

// Candidates returns the number of candidates.
func (t *Table) Candidates() int { return len(t.candidates) }

func (t *Table) at(i uint32) *Flow { return &t.chunks[i/chunk][i%chunk] }

// Get returns the flow of a reference, or nil.
func (t *Table) Get(r Ref) *Flow {
	if int(r.Index) >= t.n {
		return nil
	}
	f := t.at(r.Index)
	if !f.inUse || f.gen != r.Gen {
		return nil
	}
	return f
}

// Lookup returns the flow of a 5-tuple without allocating.
func (t *Table) Lookup(k Key) *Flow {
	if i, ok := t.byKey[k]; ok {
		return t.at(i)
	}
	return nil
}

// Expect registers the announced endpoints of a dialog, replacing the
// earlier ones, and promotes matching candidates. Promoted candidates are
// returned through promoted.
func (t *Table) Expect(d *dialog.Dialog, now int64, promoted func(*Flow)) {
	t.unexpect(d.Ref)
	var eps []netip.AddrPort
	add := func(ep netip.AddrPort, e expectation) {
		if !ep.IsValid() {
			return
		}
		t.expected[ep] = e
		t.byPort[ep.Port()] = append(t.byPort[ep.Port()], ep)
		eps = append(eps, ep)
	}
	for i := range d.Media {
		m := &d.Media[i]
		if m.Closed {
			continue
		}
		secure := m.Secure != dialog.SecureNone
		// Packets sent to the answerer's endpoint go from offerer to answerer.
		add(m.Answer, expectation{d.Ref, i, OffererToAnswerer, m.Origin, false, m.Offer, secure})
		add(m.Offer, expectation{d.Ref, i, AnswererToOfferer, m.Origin, false, m.Answer, secure})
		if !m.RTCPMux() {
			add(m.AnswerRTCP, expectation{d.Ref, i, OffererToAnswerer, m.Origin, true, m.OfferRTCP, secure})
			add(m.OfferRTCP, expectation{d.Ref, i, AnswererToOfferer, m.Origin, true, m.AnswerRTCP, secure})
		}
	}
	t.byDialog[d.Ref] = eps
	// Promote candidates that now match.
	for k, c := range t.candidates {
		e, announced, observed, ok := t.match(k)
		if !ok || e.rtcp {
			continue
		}
		f, err := t.create(k, e, announced, observed, now)
		if err != nil {
			continue
		}
		f.Stats = c.Stats
		f.Origin = dialog.OriginCandidatePromoted
		t.dropCandidate(k, c)
		t.Counters.Promoted++
		if promoted != nil {
			promoted(f)
		}
	}
}

func (t *Table) unexpect(r dialog.Ref) {
	for _, ep := range t.byDialog[r] {
		if e, ok := t.expected[ep]; ok && e.dialog == r {
			delete(t.expected, ep)
		}
		list := t.byPort[ep.Port()]
		for i, x := range list {
			if x == ep {
				list[i] = list[len(list)-1]
				list = list[:len(list)-1]
				break
			}
		}
		if len(list) == 0 {
			delete(t.byPort, ep.Port())
		} else {
			t.byPort[ep.Port()] = list
		}
	}
	delete(t.byDialog, r)
}

// match finds the expectation for a packet: its destination announced,
// its source announced (packets from that endpoint go the other way), or,
// for NAT, a single announced endpoint on the destination or source port.
// When the other end of the packet is not the endpoint the other side
// announced, announced and observed return both (sdp_address_mismatch).
func (t *Table) match(k Key) (e expectation, announced, observed netip.AddrPort, ok bool) {
	if e, ok := t.expected[k.Dst]; ok {
		if e.peer.IsValid() && k.Src != e.peer {
			return e, e.peer, k.Src, true
		}
		return e, netip.AddrPort{}, netip.AddrPort{}, true
	}
	if e, ok := t.expected[k.Src]; ok {
		e.toward = 1 - e.toward
		if e.peer.IsValid() && k.Dst != e.peer {
			return e, e.peer, k.Dst, true
		}
		return e, netip.AddrPort{}, netip.AddrPort{}, true
	}
	if l := t.byPort[k.Dst.Port()]; len(l) == 1 {
		return t.expected[l[0]], l[0], k.Dst, true
	}
	if l := t.byPort[k.Src.Port()]; len(l) == 1 {
		e := t.expected[l[0]]
		e.toward = 1 - e.toward
		return e, l[0], k.Src, true
	}
	return expectation{}, netip.AddrPort{}, netip.AddrPort{}, false
}

// Expectation describes what an endpoint is announced for.
type Expectation struct {
	Dialog     dialog.Ref
	MediaIndex int
	Direction  Direction
	RTCP       bool
}

// ExpectedFor returns the expectation a packet matches, for RTCP routing.
func (t *Table) ExpectedFor(k Key) (Expectation, bool) {
	e, _, _, ok := t.match(k)
	return Expectation{e.dialog, e.media, e.toward, e.rtcp}, ok
}

// Match returns the flow of an RTP packet, creating it when the packet
// matches an announced endpoint. ErrNoExpected means the caller should
// keep the packet as a candidate.
func (t *Table) Match(k Key, now int64) (*Flow, error) {
	if f := t.Lookup(k); f != nil {
		return f, nil
	}
	e, announced, observed, ok := t.match(k)
	if !ok || e.rtcp {
		return nil, ErrNoExpected
	}
	return t.create(k, e, announced, observed, now)
}

func (t *Table) create(k Key, e expectation, announced, observed netip.AddrPort, now int64) (*Flow, error) {
	if t.active >= t.Max && !t.evict(now) {
		t.Counters.Refused++
		return nil, ErrFull
	}
	var idx uint32
	if n := len(t.free); n > 0 {
		idx, t.free = t.free[n-1], t.free[:n-1]
	} else {
		if t.n%chunk == 0 {
			t.chunks = append(t.chunks, make([]Flow, chunk))
		}
		idx = uint32(t.n)
		t.n++
	}
	f := t.at(idx)
	*f = Flow{
		Key: k, Dialog: e.dialog, MediaIndex: e.media, Direction: e.toward, Origin: e.origin, Encrypted: e.secure,
		index: idx, gen: f.gen + 1, inUse: true,
	}
	f.Stats.SilenceThreshold = t.SilenceThresh
	if announced.IsValid() {
		f.Mismatch, f.Announced, f.Observed = true, announced, observed
		t.Counters.Mismatches++
	}
	f.Fingerprint.Want = t.FingerprintN
	t.byKey[k] = idx
	t.flowsOf[e.dialog] = append(t.flowsOf[e.dialog], idx)
	t.active++
	return f, nil
}

func (t *Table) evict(now int64) bool {
	var victim *Flow
	for i := range t.n {
		f := t.at(uint32(i))
		if !f.inUse || time.Duration(now-f.Stats.LastAt) < IdleForEvict {
			continue
		}
		if victim == nil || f.Stats.LastAt < victim.Stats.LastAt {
			victim = f
		}
	}
	if victim == nil {
		return false
	}
	t.Counters.Evicted++
	t.remove(victim)
	return true
}

func (t *Table) remove(f *Flow) {
	delete(t.byKey, f.Key)
	list := t.flowsOf[f.Dialog]
	for i, x := range list {
		if x == f.index {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(t.flowsOf, f.Dialog)
	} else {
		t.flowsOf[f.Dialog] = list
	}
	f.inUse = false
	t.active--
	t.free = append(t.free, f.index)
}

// FlowsOf calls fn for every flow of a dialog.
func (t *Table) FlowsOf(r dialog.Ref, fn func(*Flow)) {
	for _, i := range t.flowsOf[r] {
		fn(t.at(i))
	}
}

// Each calls fn for every active flow.
func (t *Table) Each(fn func(*Flow)) {
	for i := range t.n {
		if f := t.at(uint32(i)); f.inUse {
			fn(f)
		}
	}
}

// CloseDialog removes a dialog's expectations and flows, calling fn for
// each flow before it is removed (for the dialog's final record).
func (t *Table) CloseDialog(r dialog.Ref, fn func(*Flow)) {
	t.unexpect(r)
	for _, i := range append([]uint32(nil), t.flowsOf[r]...) {
		f := t.at(i)
		if fn != nil {
			fn(f)
		}
		t.remove(f)
	}
}
