// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"bytes"
	"errors"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/hep"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/rtcp"
)

// maxRTCPRaw is how much of a binary RTCP payload is kept raw, as agents do.
const maxRTCPRaw = 1500

// Normalize turns a packet that passed Check into the same input item as
// agent data: SIP through internal/sip and internal/sdp, RTCP in either
// form. The node is `<source>/<capture id>`. A payload that cannot be
// used gives its refusal reason: a SIP message that does not parse or has
// no Call-ID is hep_malformed.
func Normalize(p *hep.Packet, src *Source) (ingest.Item, string) {
	node := nodes.HEPName(src.Name, p.NodeID)
	ns := p.Time.UnixNano()
	from := netip.AddrPortFrom(p.Src.Unmap(), p.SrcPort)
	to := netip.AddrPortFrom(p.Dst.Unmap(), p.DstPort)
	var (
		it  ingest.Item
		err error
	)
	switch p.Type {
	case hep.TypeSIP:
		it, err = ingest.NewSIP(ingest.SourceHEP, node, ns, from, to, transport(p.Proto), p.Payload)
	case hep.TypeRTCP:
		r := &agentv1.RtcpReport{TsNs: ns, Src: endpoint(from), Dst: endpoint(to)}
		if p.CorrelationID != "" {
			r.CallId = []byte(p.CorrelationID)
		}
		form := ingest.RTCPBinary
		if t := bytes.TrimLeft(p.Payload, " \t\r\n"); len(t) > 0 && t[0] == '{' {
			form = ingest.RTCPHEPJSON
			if r.Packets, err = DecodeRTCPJSON(p.Payload); err != nil {
				return ingest.Item{}, ReasonRTCPMalformed
			}
		} else {
			var c rtcp.Compound
			if len(p.Payload) == 0 || p.Payload[0]>>6 != 2 || rtcp.Parse(p.Payload, &c, false) != nil {
				return ingest.Item{}, ReasonRTCPMalformed
			}
			r.Packets = rtcpPackets(&c)
			r.Raw = p.Payload[:min(len(p.Payload), maxRTCPRaw)]
		}
		it, err = ingest.FromRTCP(ingest.SourceHEP, node, form, r)
	default:
		return ingest.Item{}, ReasonUnsupportedType
	}
	if err != nil {
		if r, ok := errors.AsType[*ingest.Refused](err); ok {
			return ingest.Item{}, r.Reason
		}
		return ingest.Item{}, ReasonMalformed
	}
	return it, ""
}

func transport(proto uint8) agentv1.Transport {
	switch proto {
	case 17:
		return agentv1.Transport_TRANSPORT_UDP
	case 6:
		return agentv1.Transport_TRANSPORT_TCP
	}
	return agentv1.Transport_TRANSPORT_UNSPECIFIED
}

func endpoint(a netip.AddrPort) *agentv1.Endpoint {
	if !a.IsValid() {
		return nil
	}
	return &agentv1.Endpoint{Ip: a.Addr().AsSlice(), Port: uint32(a.Port())}
}
