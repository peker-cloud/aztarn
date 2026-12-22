// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ingest

import (
	"errors"
	"net/netip"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// Kind is the type of an input item (data-model.md "Input item").
type Kind uint8

// Item kinds; the names are the `kind` label of collector_ingest_items_total.
const (
	KindSIP Kind = iota + 1
	KindFlow
	KindRTCP
	KindDialogClose
	KindFingerprint
	KindNonInvite
)

var kindNames = [...]string{"", "sip", "flow", "rtcp", "dialog_close", "fingerprint", "non_invite"}

func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// Source is where an item came from; the `source` metric label.
type Source uint8

// Sources.
const (
	SourceAgent Source = iota + 1
	SourceHEP
)

func (s Source) String() string {
	if s == SourceHEP {
		return "hep"
	}
	return "agent"
}

// MaxCallIDBytes bounds data-model.md `Active call.call_id`.
const MaxCallIDBytes = 1024

// Refusal reasons, the `reason` label of collector_drops_total.
const (
	ReasonCallIDTooLong    = "call_id_too_long"
	ReasonMissingTimestamp = "missing_timestamp"
)

// Refused is returned when an item is not routed; Reason is its drop reason.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return "item refused: " + r.Reason }

// FlowKey is the comparable 5-tuple (UDP) of a media flow.
type FlowKey struct{ Src, Dst netip.AddrPort }

// Reverse returns the key of the opposite direction.
func (k FlowKey) Reverse() FlowKey { return FlowKey{k.Dst, k.Src} }

// IsZero reports whether the key is unset.
func (k FlowKey) IsZero() bool { return !k.Src.IsValid() && !k.Dst.IsValid() }

// Item is the normalized unit routed to a shard (research R-01). Exactly
// one of the payload pointers is set, according to Kind.
type Item struct {
	Kind      Kind
	Source    Source
	Node      string
	CaptureNS int64  // capture time on the node's clock; 0 for flow and non-INVITE items
	Arrival   uint64 // set by the router: arrival order across all inputs
	CallID    []byte // nil when the item reaches its call through the flow index
	Flow      FlowKey

	SIP         *SIP
	FlowSnap    *agentv1.FlowSnapshot
	RTCP        *RTCP
	Close       *agentv1.DialogClose
	Fingerprint *agentv1.Fingerprint
	NonInvite   *agentv1.NonInviteRow
}

// SIP is one observation of a SIP message. Byte slices point into Raw,
// which is kept exactly as captured.
type SIP struct {
	Src, Dst  netip.AddrPort
	Transport agentv1.Transport
	Raw       []byte

	IsRequest      bool
	Method         string // requests
	Status         int    // responses
	CSeq           uint32
	CSeqMethod     string
	FromURI        []byte
	FromTag        []byte
	ToURI          []byte
	ToTag          []byte
	ViaBranch      []byte
	Contact        []byte
	UserAgent      []byte
	Reason         []byte
	SessionExpires uint32
	ContentType    []byte
	Body           []byte
	Parsed         bool // Raw parsed at the collector; false when only the agent's fields are known
}

// RTCP form of a report.
const (
	RTCPBinary  = "binary"
	RTCPHEPJSON = "hep_json"
)

// RTCP is one RTCP report.
type RTCP struct {
	Src, Dst netip.AddrPort
	Form     string
	Report   *agentv1.RtcpReport
}

// Endpoint converts a protocol endpoint; an invalid address gives the zero value.
func Endpoint(e *agentv1.Endpoint) netip.AddrPort {
	if e == nil {
		return netip.AddrPort{}
	}
	a, ok := netip.AddrFromSlice(e.GetIp())
	if !ok {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(e.GetPort()))
}

// FlowKeyOf converts a protocol flow key.
func FlowKeyOf(k *agentv1.FlowKey) FlowKey {
	if k == nil {
		return FlowKey{}
	}
	return FlowKey{Endpoint(k.GetSrc()), Endpoint(k.GetDst())}
}

var errNoCallID = errors.New("no Call-ID")

// NewSIP builds a SIP item from a complete raw message. The message is
// always parsed at the collector, so fields the agent marked as truncated
// are re-extracted from Raw (FR-028) and the body (SDP) is available.
func NewSIP(src Source, node string, captureNS int64, from, to netip.AddrPort, tr agentv1.Transport, raw []byte) (Item, error) {
	if captureNS <= 0 {
		return Item{}, &Refused{ReasonMissingTimestamp}
	}
	var m sip.Message
	if _, err := sip.Parse(raw, &m, sip.Limits{MaxMessageBytes: len(raw) + 1}, false); err != nil {
		return Item{}, err
	}
	if len(m.CallID) == 0 {
		return Item{}, errNoCallID
	}
	if len(m.CallID) > MaxCallIDBytes {
		return Item{}, &Refused{ReasonCallIDTooLong}
	}
	s := &SIP{
		Src: from, Dst: to, Transport: tr, Raw: raw, Parsed: true,
		IsRequest: m.IsRequest, Status: m.Status, CSeq: m.CSeq, CSeqMethod: string(m.CSeqMethod),
		FromURI: m.FromURI, FromTag: m.FromTag, ToURI: m.ToURI, ToTag: m.ToTag, ViaBranch: m.ViaBranch,
		Contact: m.Contact, UserAgent: m.UserAgent, Reason: m.Reason, SessionExpires: m.SessionExpires,
		ContentType: m.ContentType, Body: m.Body,
	}
	if m.IsRequest {
		s.Method = string(m.Method)
	}
	return Item{Kind: KindSIP, Source: src, Node: node, CaptureNS: captureNS, CallID: m.CallID, SIP: s}, nil
}

// FromAgentSIP builds a SIP item from an agent message. When the raw
// message cannot be parsed here, the agent's extracted fields are used
// (they are complete unless listed in truncated_fields).
func FromAgentSIP(node string, msg *agentv1.SipMessage) (Item, error) {
	it, err := NewSIP(SourceAgent, node, msg.GetTsNs(), Endpoint(msg.GetSrc()), Endpoint(msg.GetDst()), msg.GetTransport(), msg.GetRaw())
	if err == nil {
		return it, nil
	}
	if _, refused := errors.AsType[*Refused](err); refused {
		return Item{}, err
	}
	if len(msg.GetTruncatedFields()) > 0 || len(msg.GetCallId()) == 0 {
		return Item{}, err // nothing trustworthy to fall back on
	}
	if len(msg.GetCallId()) > MaxCallIDBytes {
		return Item{}, &Refused{ReasonCallIDTooLong}
	}
	s := &SIP{
		Src: Endpoint(msg.GetSrc()), Dst: Endpoint(msg.GetDst()), Transport: msg.GetTransport(), Raw: msg.GetRaw(),
		IsRequest: msg.Method != nil, Method: msg.GetMethod(), Status: int(msg.GetStatus()),
		CSeq: msg.GetCseqNum(), CSeqMethod: msg.GetCseqMethod(),
		FromURI: msg.GetFromUri(), FromTag: msg.GetFromTag(), ToURI: msg.GetToUri(), ToTag: msg.GetToTag(),
		ViaBranch: msg.GetViaBranch(), Contact: msg.GetContact(), UserAgent: msg.GetUserAgent(), Reason: msg.GetReason(),
	}
	return Item{Kind: KindSIP, Source: SourceAgent, Node: node, CaptureNS: msg.GetTsNs(), CallID: msg.GetCallId(), SIP: s}, nil
}

func checkCallID(id []byte) error {
	if len(id) > MaxCallIDBytes {
		return &Refused{ReasonCallIDTooLong}
	}
	return nil
}

// FromFlowSnapshot builds a flow item. Agents send the Call-ID with it.
func FromFlowSnapshot(node string, f *agentv1.FlowSnapshot) (Item, error) {
	if err := checkCallID(f.GetCallId()); err != nil {
		return Item{}, err
	}
	return Item{Kind: KindFlow, Source: SourceAgent, Node: node, CallID: f.GetCallId(), Flow: FlowKeyOf(f.GetKey()), FlowSnap: f}, nil
}

// FromRTCP builds an RTCP item; it reaches its call by Call-ID when known,
// otherwise by flow key.
func FromRTCP(src Source, node, form string, r *agentv1.RtcpReport) (Item, error) {
	if r.GetTsNs() <= 0 {
		return Item{}, &Refused{ReasonMissingTimestamp}
	}
	if err := checkCallID(r.GetCallId()); err != nil {
		return Item{}, err
	}
	key := FlowKeyOf(r.GetFlow())
	if key.IsZero() {
		key = FlowKey{Endpoint(r.GetSrc()), Endpoint(r.GetDst())}
	}
	return Item{
		Kind: KindRTCP, Source: src, Node: node, CaptureNS: r.GetTsNs(), CallID: r.GetCallId(), Flow: key,
		RTCP: &RTCP{Src: Endpoint(r.GetSrc()), Dst: Endpoint(r.GetDst()), Form: form, Report: r},
	}, nil
}

// FromDialogClose builds a dialog-close item.
func FromDialogClose(node string, d *agentv1.DialogClose) (Item, error) {
	if err := checkCallID(d.GetCallId()); err != nil {
		return Item{}, err
	}
	if d.GetClosedAtNs() <= 0 {
		return Item{}, &Refused{ReasonMissingTimestamp}
	}
	return Item{Kind: KindDialogClose, Source: SourceAgent, Node: node, CaptureNS: d.GetClosedAtNs(), CallID: d.GetCallId(), Close: d}, nil
}

// FromFingerprint builds a fingerprint item, routed by flow key.
func FromFingerprint(node string, f *agentv1.Fingerprint) Item {
	return Item{Kind: KindFingerprint, Source: SourceAgent, Node: node, Flow: FlowKeyOf(f.GetKey()), Fingerprint: f}
}

// FromNonInvite builds a non-INVITE summary item; it goes to the
// aggregates, not to a call.
func FromNonInvite(node string, r *agentv1.NonInviteRow) Item {
	return Item{Kind: KindNonInvite, Source: SourceAgent, Node: node, NonInvite: r}
}
