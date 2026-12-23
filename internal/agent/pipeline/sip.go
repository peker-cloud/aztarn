// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"bytes"
	"errors"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/instr"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/hep"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/sdp"
	"github.com/peker-cloud/aztarn/internal/sip"
)

var (
	methodInvite = []byte("INVITE")
	sdpType      = []byte("application/sdp")
)

// sip handles one complete SIP message: dialogs and SDP, then forwarding
// (always inside a dialog; outside, by the non-INVITE mode).
func (p *Pipeline) sip(raw []byte, tr summary.Transport) {
	m := &p.msg
	if _, err := sip.Parse(raw, m, sip.Limits{MaxMessageBytes: p.cfg.MaxMessageBytes}, tr != summary.UDP); err != nil {
		if errors.Is(err, sip.ErrIncomplete) {
			p.m.parseError("incomplete", 1)
		} else {
			p.m.parseError(sip.Reason(err), 1)
		}
		return
	}
	proto := uint8(6)
	if tr == summary.UDP {
		proto = 17
	}
	p.offerHEP(hep.TypeSIP, proto, netip.AddrPortFrom(p.pkt.src, p.pkt.sport), netip.AddrPortFrom(p.pkt.dst, p.pkt.dport), nil, m.Raw)
	d := p.dialogs.Lookup(m.CallID)
	initial := m.IsRequest && bytes.Equal(m.Method, methodInvite) && len(m.ToTag) == 0
	ended := d != nil && d.State == dialog.Closed // its last messages (FR-032)
	if ended && initial {
		p.dialogs.Release(d) // for example after a 401: another attempt
		d = nil
	}
	forward := true
	switch {
	case d != nil:
		p.dialogs.OnMessage(d, p.at, m, p.onClose)
		if d.State == dialog.Closed {
			d = nil // forwarded; the close record is already queued
		} else if ended && p.busy() {
			p.instr.CallStarted(instr.Call{ID: d.CallID(), Numbers: [][]byte{uriUser(m.FromURI), uriUser(m.ToURI)}})
		}
	case initial:
		var err error
		d, err = p.dialogs.Create(p.at, m, p.onClose)
		if err != nil {
			d = nil // counted by the table: drops{reason="table_full", kind="dialog"}
		} else if p.busy() {
			p.instr.CallStarted(instr.Call{ID: d.CallID(), Numbers: [][]byte{uriUser(m.FromURI), uriUser(m.ToURI)}})
		}
	default:
		forward = p.summary.Observe(p.at, p.pkt.src, m, tr)
	}
	if d != nil && len(m.Body) > 0 && isSDP(m) {
		if err := sdp.Parse(m.Body, &p.sess); err == nil {
			if d.ApplySDP(p.at, m, &p.sess) {
				p.flows.Expect(d, p.at, p.onPromote)
				if p.busy() && p.instr.Follows(d.CallID()) {
					p.instr.Media(d.CallID(), mediaEndpoints(d))
				}
			}
		} else {
			p.m.parseError("sdp", 1)
		}
	}
	if p.busy() {
		var id []byte
		if d != nil {
			id = d.CallID()
		}
		p.instr.Packet(id, false, p.at, netip.AddrPortFrom(p.pkt.src, p.pkt.sport), netip.AddrPortFrom(p.pkt.dst, p.pkt.dport), m.Raw)
	}
	if forward {
		if p.builder.AddSIP(p.sipProto(m, tr)) {
			p.Flush(p.wall())
		}
	}
}

// wall returns the time used to close a batch that filled up between
// ticks: the packet time keeps windows ordered without reading the clock.
func (p *Pipeline) wall() int64 { return max(p.at, p.builder.WindowStart()) }

func isSDP(m *sip.Message) bool {
	ct := m.ContentType
	if i := bytes.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = bytes.TrimSpace(ct)
	return len(ct) == 0 && bytes.HasPrefix(m.Body, []byte("v=0")) || bytes.EqualFold(ct, sdpType)
}

// Field bounds for the extracted fields (data-model.md); raw is always complete.
const (
	maxTag   = dialog.MaxTag
	maxField = 1024
)

// sipProto builds the forwarded message. raw is copied once into the
// batch arena; the extracted fields are slices of that copy.
func (p *Pipeline) sipProto(m *sip.Message, tr summary.Transport) *agentv1.SipMessage {
	raw := p.builder.Copy(m.Raw)
	rebase := func(f []byte) []byte {
		if f == nil {
			return nil
		}
		off := cap(m.Raw) - cap(f)
		if off < 0 || off+len(f) > len(raw) {
			return nil
		}
		return raw[off : off+len(f) : off+len(f)]
	}
	out := &agentv1.SipMessage{
		Raw: raw, TsNs: p.at, Transport: batch.Transport(tr),
		Src: batch.Endpoint(netip.AddrPortFrom(p.pkt.src, p.pkt.sport)),
		Dst: batch.Endpoint(netip.AddrPortFrom(p.pkt.dst, p.pkt.dport)),
	}
	if p.iface >= 0 && p.iface < len(p.cfg.Interfaces) {
		out.Interface = p.cfg.Interfaces[p.iface]
	}
	field := func(name string, f []byte, max int) []byte {
		f = rebase(f)
		if len(f) > max {
			out.TruncatedFields = append(out.TruncatedFields, name)
			return f[:max]
		}
		return f
	}
	out.CallId = field("call_id", m.CallID, dialog.MaxCallID)
	out.FromUri = field("from_uri", m.FromURI, maxField)
	out.FromTag = field("from_tag", m.FromTag, maxTag)
	out.ToUri = field("to_uri", m.ToURI, maxField)
	out.ToTag = field("to_tag", m.ToTag, maxTag)
	out.ViaBranch = field("via_branch", m.ViaBranch, maxField)
	out.Contact = field("contact", m.Contact, maxField)
	out.UserAgent = field("user_agent", m.UserAgent, maxField)
	out.Reason = field("reason", m.Reason, maxField)
	if m.IsRequest {
		s := string(m.Method)
		out.Method = &s
	} else {
		st := uint32(m.Status)
		out.Status = &st
	}
	if m.CSeqMethod != nil {
		n, cm := m.CSeq, string(m.CSeqMethod)
		out.CseqNum, out.CseqMethod = &n, &cm
	}
	for _, name := range p.cfg.CustomHeaders {
		if v := m.Get(name); v != nil {
			if out.CustomHeaders == nil {
				out.CustomHeaders = map[string][]byte{}
			}
			out.CustomHeaders[name] = field(name, v, maxField)
		}
	}
	return out
}
