// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/correlation"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/query"
)

// State is data-model.md `Active call.state`; the values are live.State's.
type State = live.State

// The states of a call.
const (
	Trying      = live.Trying
	Early       = live.Early
	Confirmed   = live.Confirmed
	Terminating = live.Terminating
	Failed      = live.Failed
	Closed      = live.Closed
)

// ParseState accepts only the values of data-model.md.
func ParseState(s string) (State, error) {
	switch v := State(s); v {
	case Trying, Early, Confirmed, Terminating, Failed, Closed:
		return v, nil
	}
	return "", fmt.Errorf("%q is not a call state", s)
}

// MaxObservations bounds data-model.md `Hop.observations`.
const MaxObservations = 8

// Fixed per-call bounds of evidence that is not SIP or media (data-model.md
// "Bounds").
const (
	MaxCloses       = 64 // agent dialog close records
	MaxFingerprints = 64 // stream fingerprints

	maxOverflowNames = 32 // methods counted apart in Active call.overflow
)

// Drop reasons of the assembly (collector_drops_total).
const (
	ReasonActiveCallsCap  = "active_calls_cap"
	ReasonHopsCap         = "hops_cap"
	ReasonFlowsCap        = "flows_cap"
	ReasonRTCPCap         = "rtcp_cap"
	ReasonDialogsCap      = "dialogs_cap"
	ReasonObservationsCap = "observations_cap"
	ReasonClosesCap       = "closes_cap"
	ReasonFingerprintsCap = "fingerprints_cap"
	ReasonOrderConflicts  = "order_conflicts"
)

// Limits are the per-call caps of contracts/configuration.md limits.*.
type Limits struct {
	ActiveCalls     int
	HopsPerCall     int
	RawBytesPerCall int64
	FlowsPerCall    int
	RTCPPerCall     int
	DialogsPerCall  int
}

// UUID is a random (v4) call identifier, the idempotency key of writes.
type UUID [16]byte

// NewUUID returns a random UUID.
func NewUUID() UUID {
	var u UUID
	_, _ = rand.Read(u[:])
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	return u
}

func (u UUID) String() string {
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:], u[10:])
	return string(b[:])
}

// HopKey identifies one SIP message across nodes (research R-11).
type HopKey struct {
	CSeq       uint32
	CSeqMethod string
	Method     string // requests
	Status     int    // responses
	Branch     string
	ToTag      string // tells forked responses apart
	BodyHash   uint64
}

// Observation is one capture of a hop on a node.
type Observation struct {
	Node        string
	Source      ingest.Source
	CaptureNS   int64 // node clock
	CorrectedNS int64 // collector clock
	Correction  clockcorr.Record
	Src, Dst    netip.AddrPort
	Transport   agentv1.Transport
	Raw         []byte // exactly as captured
	Arrival     uint64
}

// Hop is one SIP message of a call (data-model.md Hop).
type Hop struct {
	Seq            uint32 // causal position from 1; 0 until ordered
	Key            HopKey
	IsRequest      bool
	FromTag, ToTag string
	Line           string // "INVITE sip:…" or "180 Ringing"
	Retransmission bool
	Uncorrected    bool
	Observations   []Observation
	sdp            bool // its body was read as SDP
	emitted        bool
}

// First returns the first observation.
func (h *Hop) First() *Observation { return &h.Observations[0] }

// Dialog is one dialog of a call, keyed by From and To tags.
type Dialog struct {
	FromTag, ToTag string
	State          State
	SessionExpires uint32 // seconds; 0 when not negotiated
	EstablishedNS  int64  // corrected time of the 2xx; 0 when not confirmed
}

// Flow is one media flow seen by a node, attached to its call.
type Flow struct {
	Node     string
	Key      ingest.FlowKey
	Snapshot *agentv1.FlowSnapshot
	AtAnswer *agentv1.RtpStats // last snapshot before the answer; nil without early media
	Series   *Series           // nil when it was not kept

	coveredAt int64 // when the coverage was last told, collector clock
}

// RTCP is one RTCP report of a call.
type RTCP struct {
	Node string
	*ingest.RTCP
	CaptureNS int64
}

// Call is data-model.md Active call. It is owned by one shard goroutine.
type Call struct {
	UUID          UUID
	CallID        string
	State         State
	Partial       bool
	Dialogs       []*Dialog
	Hops          []*Hop
	RawBytes      int64
	Flows         []*Flow
	Media         []netip.AddrPort // receiving endpoints announced in SDP
	RTCP          []RTCP
	Overflow      map[string]uint64 // messages beyond the per-call caps, by method
	OrderConflict bool
	FirstNS       int64 // corrected
	LastNS        int64 // corrected
	AnsweredNS    int64 // corrected time of the first 2xx to the initial INVITE; 0 when not answered
	Nodes         []string
	Closes        []*agentv1.DialogClose
	Fingerprints  []*agentv1.Fingerprint
	FlowsCut      bool // a flow beyond the per-call cap was not kept
	CloseReason   string
	Outcome       State     // the state when the call closed
	ClosedAt      time.Time // when the shard closed it, collector clock

	// What its nodes could have seen (spec 006 R-04), filled when the call
	// closes or is copied.
	Coverage    []CoveredPair
	CoverageCut bool // there was more than Coverage holds
	Drops       []nodes.Drop

	// Caller and callee as the first INVITE gave them.
	FromURI, ToURI string
	Src, Dst       netip.AddrPort

	presence    *Presence                   // where it counts while it is in progress
	announced   map[string][]netip.AddrPort // SDP endpoints by sender
	mediaAddrs  []netip.Addr                // announced or seen, also those replaced
	initialCSeq uint32                      // CSeq of the latest initial INVITE
	byKey       map[HopKey][]*Hop
	dirty       bool // changed since the last live emission
	media       bool // there is something that the last correlation summary did not say
	signals     signals
	told        told
	streams     map[netip.AddrPort]stream
	prints      []correlation.Print // fingerprints since the last correlation summary
	countersNew bool                // flows changed since the last live emission
	lastEmitNS  int64
	newestNS    int64 // corrected capture time of the newest data

	// Close rule inputs, on the collector's clock when the shard applied
	// the data (R-08).
	createdAt      int64
	activityAt     int64 // last SIP message
	mediaAt        int64 // last flow snapshot or RTCP report; 0 when none
	answeredAt     int64
	sessionAt      int64 // last 2xx that negotiated a session timer
	sessionExpires uint32
	cancelled      bool
	seq            uint64 // creation order in the shard
	evictIdx       int    // position in its eviction heap plus one; 0 when in none
	evictClass     evictClass
	timers         [timerKinds]timer
	look           looked
	named          named

	// FinalStatus is the final response to the initial INVITE (0 when
	// none), which stays when it is a 2xx; Reason the Reason header of the
	// BYE, CANCEL or final response that ended the call.
	FinalStatus int
	Reason      string
	bye         bool // one was seen
}

// noteSIP records what the close rules and the summary need from a
// message applied at nowNS.
func (c *Call) noteSIP(m *ingest.SIP, nowNS int64) {
	c.activityAt = nowNS
	if c.AnsweredNS != 0 && c.answeredAt == 0 {
		c.answeredAt = nowNS
	}
	switch {
	case m.IsRequest && m.Method == "CANCEL":
		c.cancelled = true
		if !c.accepted() { // after that, it is for another branch or too late
			c.setReason(m)
		}
	case m.IsRequest && m.Method == "BYE":
		c.bye = true
		c.setReason(m)
	case !m.IsRequest && m.Status >= 200 && (m.CSeqMethod == "INVITE" || m.CSeqMethod == "UPDATE"):
		if m.SessionExpires > 0 {
			c.sessionAt, c.sessionExpires = nowNS, m.SessionExpires
		}
		// The latest final response to the current initial INVITE: a
		// challenge followed by a new INVITE is replaced by its answer. What
		// another branch of a fork answers after a 2xx changes nothing.
		if m.CSeqMethod == "INVITE" && (m.CSeq == c.initialCSeq || c.initialCSeq == 0) && !c.accepted() {
			c.FinalStatus = m.Status
			if m.Status >= 300 {
				c.setReason(m)
			} else if !c.bye {
				c.Reason = "" // of a branch that failed, or of a CANCEL that came too late
			}
		}
	}
}

// accepted reports whether a 2xx answered the initial INVITE.
func (c *Call) accepted() bool { return c.FinalStatus/100 == 2 }

func (c *Call) setReason(m *ingest.SIP) {
	if len(m.Reason) > 0 && c.Reason == "" {
		c.Reason = string(m.Reason)
	}
}

func newCall(callID string) *Call {
	return &Call{UUID: NewUUID(), CallID: callID, State: Trying, byKey: map[HopKey][]*Hop{}, Overflow: map[string]uint64{}}
}

func (c *Call) addNode(n string) {
	if !slices.Contains(c.Nodes, n) {
		c.Nodes = append(c.Nodes, n)
		slices.Sort(c.Nodes)
	}
}

// dialog returns the dialog of the tags, creating it within the cap. ok is
// false when the cap was reached.
func (c *Call) dialog(from, to string, limit int) (d *Dialog, ok bool) {
	for _, d := range c.Dialogs {
		if (d.FromTag == from && d.ToTag == to) || (d.FromTag == to && d.ToTag == from) {
			return d, true
		}
	}
	if len(c.Dialogs) >= limit {
		return nil, false
	}
	d = &Dialog{FromTag: from, ToTag: to, State: Early}
	c.Dialogs = append(c.Dialogs, d)
	return d, true
}

// InitialInvites returns the INVITE hops that open the call, in order. After
// a challenge only those of the last attempt count.
func (c *Call) InitialInvites() []*Hop {
	var out []*Hop
	for _, h := range c.Hops {
		if h.Key.Method != "INVITE" || h.ToTag != "" || h.Retransmission {
			continue
		}
		if len(out) > 0 && out[0].Key.CSeq != h.Key.CSeq {
			if h.Key.CSeq < out[0].Key.CSeq {
				continue
			}
			out = out[:0]
		}
		out = append(out, h)
	}
	return out
}

// Path returns the sender of the first INVITE and the receiver of the last
// hop that continues it, so that live and stored calls agree. Neither is
// valid when no INVITE was seen.
func (c *Call) Path() (src, dst netip.AddrPort) {
	invites := c.InitialInvites()
	if len(invites) == 0 {
		return src, dst
	}
	first := invites[0].First()
	src, dst = first.Src, first.Dst
	for _, h := range invites[1:] {
		if o := h.First(); o.Src.Addr() == dst.Addr() && o.Dst.Addr() != src.Addr() {
			dst = o.Dst
		}
	}
	return src, dst
}

// Row is the call's live index row.
func (c *Call) Row() *live.IndexRow {
	src, dst := c.Path()
	return &live.IndexRow{
		CallUUID: c.UUID.String(), CallID: c.CallID, State: c.State, Partial: c.Partial,
		Caller: UserPart(c.FromURI), Callee: UserPart(c.ToURI), FromURI: c.FromURI, ToURI: c.ToURI,
		NodeIDs: slices.Clone(c.Nodes), Src: src, Dst: dst, FirstAt: time.Unix(0, c.FirstNS).UTC(),
		Hops: len(c.Hops), Flows: len(c.Flows), Media: c.liveMedia(), Provisional: c.look.found,
		TrunkIn: c.named.TrunkIn, TrunkOut: c.named.TrunkOut, Tenant: c.named.Tenant, TenantOut: c.named.TenantOut, CallerDigits: c.named.Caller, CalleeDigits: c.named.Callee,
	}
}

// line is the one-line summary of a message.
func line(s *ingest.SIP) string {
	if s.IsRequest {
		_, uri, _ := cutRequestLine(s.Raw)
		if uri != "" {
			return s.Method + " " + uri
		}
		return s.Method
	}
	_, _, phrase := cutRequestLine(s.Raw)
	if phrase != "" {
		return strconv.Itoa(s.Status) + " " + phrase
	}
	return strconv.Itoa(s.Status)
}

// cutRequestLine splits the first line of a message in three parts.
func cutRequestLine(raw []byte) (a, b, c string) {
	end := len(raw)
	for i, ch := range raw {
		if ch == '\r' || ch == '\n' {
			end = i
			break
		}
	}
	first := string(raw[:end])
	parts := [3]string{}
	n := 0
	start := 0
	for i := 0; i < len(first) && n < 2; i++ {
		if first[i] == ' ' {
			parts[n] = first[start:i]
			n++
			start = i + 1
		}
	}
	parts[n] = first[start:]
	return parts[0], parts[1], parts[2]
}

// Aggregate outcomes of a closed call (data-model.md "Per-minute
// aggregate.name" for kind outcome).
const (
	OutcomeAnswered  = "answered"
	OutcomeFailed    = "failed"
	OutcomeCancelled = "cancelled"
	OutcomeEvicted   = "evicted"
	OutcomeDropped   = "dropped"
)

// Result is the aggregate outcome of a closed call.
func (c *Call) Result() string {
	switch {
	case c.CloseReason == CloseEvicted:
		return OutcomeEvicted
	case c.AnsweredNS != 0:
		return OutcomeAnswered
	case c.cancelled:
		return OutcomeCancelled
	}
	return OutcomeFailed
}

// Cancelled reports whether a CANCEL was seen.
func (c *Call) Cancelled() bool { return c.cancelled }

// UserPart is the user part of a SIP or tel URI.
func UserPart(uri string) string { return query.UserPart(uri) }
