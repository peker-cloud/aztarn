// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"bytes"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/sdp"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// Kinds of a media section.
const (
	KindAudio = "audio"
	KindImage = "image" // T.38
)

// Sides of a call. The caller is that of the From header of the record.
const (
	Caller = iota
	Callee
)

// Message is a SIP message of the call.
type Message struct {
	Hop        *callv1.Hop
	At         int64 // first observation, clock of the collector
	Src, Dst   netip.AddrPort
	Method     string // of a request
	Status     int    // of a response
	CSeq       uint32
	CSeqMethod string
	Side       int  // who sent it: Caller or Callee
	Repeated   bool // a retransmission
	SDP        bool // it has a session description
	// Direct: a request that comes from the end itself, with the address of
	// its Contact.
	Direct  bool
	Contact netip.Addr
}

// Response tells whether the message answers a request of a method.
func (m *Message) Response(method string) bool { return m.Method == "" && m.CSeqMethod == method }

// Codec is a payload type of a section.
type Codec struct {
	PT   uint8
	Name string // in capitals
	rate uint32 // 0: unknown
}

// Section is a media section of a session description.
type Section struct {
	Kind   string
	Addr   netip.AddrPort // where its sender wants to receive
	Dir    sdp.Direction
	Codecs []Codec
	vad    bool // silence suppression can be in use
}

// Agreement is what both sides agreed on, from a moment on.
type Agreement struct {
	At    int64
	Media [2][]Section // by side
}

// Link is the signaling between two addresses. A server between the ends
// has one with each, where it can announce other addresses.
type Link struct {
	a, b       netip.Addr
	Agreements []Agreement
	n          negotiation
}

// Call is a stored call, read.
type Call struct {
	Rec      *writeq.CallRecord
	Detail   *callv1.CallDetail
	Messages []Message
	Links    []*Link
	Answer   int64 // 0: not answered
	End      int64 // of the conversation: its BYE, or the last that was seen
	Ended    bool  // the end was seen

	Streams []Stream
	Reports []Report
	Scores  []Score // by direction
	Session Session

	set     *definitions.Set
	groups  []group
	offers  [][]Section // every description, in order
	offset  map[string]*callv1.ClockCorrection
	offerer int // who sent the first description
}

var parsers = sync.Pool{New: func() any { return new(parser) }}

type parser struct {
	msg  sip.Message
	body sdp.Session
}

// read parses the messages of a call and follows the offers and answers of
// their session descriptions.
func read(rec *writeq.CallRecord, d *callv1.CallDetail, set *definitions.Set) *Call {
	c := &Call{Rec: rec, Detail: d, set: set, offset: make(map[string]*callv1.ClockCorrection, len(d.GetCorrections())), Messages: make([]Message, 0, len(d.GetHops()))}
	for _, k := range d.GetCorrections() {
		c.offset[k.GetNodeId()] = k
	}
	if rec.AnswerAt != nil {
		c.Answer = rec.AnswerAt.UnixNano()
	}
	if !rec.LastAt.IsZero() {
		c.End = rec.LastAt.UnixNano()
	}
	p := parsers.Get().(*parser)
	defer func() {
		*p = parser{} // do not keep the messages of the call
		parsers.Put(p)
	}()
	callerTag, from := "", ""
	if rec.FromURI != nil {
		from = *rec.FromURI
	}
	for _, h := range d.GetHops() {
		if len(h.GetObservations()) == 0 {
			continue
		}
		o, k := h.GetObservations()[0], h.GetKey()
		m := Message{
			Hop: h, At: o.GetCorrectedNs(), Src: endpoint(o.GetSrc()), Dst: endpoint(o.GetDst()),
			Method: k.GetMethod(), Status: int(k.GetStatus()), CSeq: k.GetCseqNum(), CSeqMethod: k.GetCseqMethod(),
			Repeated: h.GetRetransmission(),
		}
		if _, err := sip.Parse(o.GetRaw(), &p.msg, sip.Limits{MaxMessageBytes: len(o.GetRaw()) + 1}, false); err == nil {
			if callerTag == "" && (from == "" || string(p.msg.FromURI) == from) {
				callerTag = string(p.msg.FromTag)
			}
			sender := p.msg.FromTag
			if !p.msg.IsRequest {
				sender = p.msg.ToTag
			}
			if string(sender) != callerTag {
				m.Side = Callee
			}
			m.contact(&p.msg)
			link := c.link(&m)
			if !m.Repeated && len(p.msg.Body) > 0 && bytes.Contains(bytes.ToLower(p.msg.ContentType), []byte("application/sdp")) && sdp.Parse(p.msg.Body, &p.body) == nil {
				m.SDP = true
				media := sections(&p.body, p.msg.Body)
				if len(c.offers) == 0 {
					c.offerer = m.Side
				}
				c.offers = append(c.offers, media)
				if s, ok := link.n.add(m.Side, m.CSeq, media); ok {
					s.At = m.At
					link.Agreements = append(link.Agreements, s)
				}
			}
			if m.Status >= 300 && !m.Repeated {
				link.n.refused(m.Side, m.CSeq)
			}
		}
		c.Messages = append(c.Messages, m)
	}
	c.ending()
	return c
}

// contact reads the address of the Contact of a request without another hop
// before.
func (m *Message) contact(p *sip.Message) {
	if !p.IsRequest || len(p.Contact) == 0 {
		return
	}
	vias := 0
	for _, h := range p.Headers() {
		if h.Known == sip.KnownVia {
			vias += 1 + bytes.Count(h.Value, []byte{','})
		}
	}
	host := p.Contact
	if i := bytes.IndexByte(host, '@'); i >= 0 {
		host = host[i+1:]
	} else if i := bytes.IndexByte(host, ':'); i >= 0 {
		host = host[i+1:]
	}
	if i := bytes.IndexAny(host, ";>?"); i >= 0 {
		host = host[:i]
	}
	if a, err := netip.ParseAddrPort(string(host)); err == nil {
		m.Contact = a.Addr().Unmap()
	} else if a, err := netip.ParseAddr(strings.Trim(string(host), "[]")); err == nil {
		m.Contact = a.Unmap()
	}
	m.Direct = vias == 1 && m.Contact.IsValid()
}

// link returns that of a message.
func (c *Call) link(m *Message) *Link {
	a, b := m.Src.Addr(), m.Dst.Addr()
	if b.Less(a) {
		a, b = b, a
	}
	for _, l := range c.Links {
		if l.a == a && l.b == b {
			return l
		}
	}
	l := &Link{a: a, b: b}
	c.Links = append(c.Links, l)
	return l
}

// ending finds when the conversation ended.
func (c *Call) ending() {
	for i := range c.Messages {
		if m := &c.Messages[i]; m.Method == "BYE" {
			c.End, c.Ended = m.At, true
			return
		} else if m.Method == "CANCEL" || m.Response("INVITE") && m.Status >= 300 && m.Status != 401 && m.Status != 407 {
			c.Ended = c.Answer == 0
		}
	}
	for _, f := range c.Detail.GetFlows() {
		c.End = max(c.End, c.corrected(f.GetNodeId(), f.GetSnapshot().GetStats().GetLastAtNs()))
	}
}

func endpoint(e *agentv1.Endpoint) netip.AddrPort {
	a, ok := netip.AddrFromSlice(e.GetIp())
	if !ok {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(e.GetPort()))
}

func sections(s *sdp.Session, body []byte) []Section {
	lower := bytes.ToLower(body)
	out := make([]Section, len(s.Media()))
	for i := range s.Media() {
		m := &s.Media()[i]
		x := Section{Kind: strings.ToLower(string(m.Type)), Addr: netip.AddrPortFrom(m.Addr.Unmap(), m.Port), Dir: m.Dir}
		if x.Kind == "" {
			x.Kind = KindAudio
		}
		for _, pt := range m.Formats() {
			k := Codec{PT: pt, Name: strings.ToUpper(m.Encoding(pt))}
			k.rate, _ = m.ClockRate(pt)
			x.Codecs = append(x.Codecs, k)
			switch k.Name {
			case "CN":
				x.vad = true
			case "G729", "G729A":
				x.vad = x.vad || !bytes.Contains(lower, []byte("annexb=no"))
			case "G723":
				x.vad = x.vad || !bytes.Contains(lower, []byte("annexa=no"))
			}
		}
		out[i] = x
	}
	return out
}

// negotiation follows the offers and answers (RFC 3264). A 200 that repeats
// the description of a 183, or that comes from another branch of a fork, is
// another answer to the same offer.
type negotiation struct {
	begun    bool
	offerer  int
	offer    []Section
	answered bool
	cseq     uint32 // of the last offer or answer
	agreed   Agreement
}

// add takes a description and returns the session when it is an answer.
func (n *negotiation) add(side int, cseq uint32, media []Section) (Agreement, bool) {
	answer := n.begun && side != n.offerer && (!n.answered || cseq == n.cseq)
	if !answer {
		if n.begun && n.answered && side == n.offerer && cseq == n.cseq {
			return Agreement{}, false // the offer again
		}
		n.begun, n.offerer, n.offer, n.answered, n.cseq = true, side, media, false, cseq
		return Agreement{}, false
	}
	n.answered, n.cseq = true, cseq
	n.agreed.Media[n.offerer], n.agreed.Media[side] = n.offer, media
	return n.agreed, true
}

// refused drops an offer that got an error.
func (n *negotiation) refused(side int, cseq uint32) {
	if n.begun && !n.answered && side != n.offerer && cseq == n.cseq {
		n.answered = true
	}
}

// inForce returns the agreement at a moment, or nil.
func (l *Link) inForce(at int64) *Agreement {
	for i := len(l.Agreements) - 1; i >= 0; i-- {
		if l.Agreements[i].At <= at {
			return &l.Agreements[i]
		}
	}
	return nil
}

// corrected turns a time of a node into that of the collector.
func (c *Call) corrected(node string, ns int64) int64 {
	if ns == 0 {
		return 0
	}
	return ns - c.offset[node].GetOffsetNs()
}

// format finds what a payload type of a media section means, in the newest
// description that has it: its kind of media and its codec.
func (c *Call) format(index uint32, pt uint8) (kind string, k Codec) {
	for i := len(c.offers) - 1; i >= 0; i-- {
		if s := c.offers[i]; int(index) < len(s) {
			if j := slices.IndexFunc(s[index].Codecs, func(k Codec) bool { return k.PT == pt }); j >= 0 {
				return s[index].Kind, s[index].Codecs[j]
			}
			if kind == "" {
				kind = s[index].Kind
			}
		}
	}
	if kind == "" {
		kind = KindAudio
	}
	var m sdp.Media
	k = Codec{PT: pt, Name: strings.ToUpper(m.Encoding(pt))}
	k.rate, _ = sdp.StaticClockRate(pt)
	return kind, k
}

// speech returns the codec of a section that carries the voice, for a stream
// whose last packet was a tone or comfort noise.
func (c *Call) speech(index uint32) Codec {
	for i := len(c.offers) - 1; i >= 0; i-- {
		if s := c.offers[i]; int(index) < len(s) {
			for _, k := range s[index].Codecs {
				if k.Name != "" && !aside(k.Name) {
					return k
				}
			}
		}
	}
	return Codec{}
}

// aside tells the payload formats that are not a codec.
func aside(name string) bool { return name == "TELEPHONE-EVENT" || name == "CN" }

func when(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}
