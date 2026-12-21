// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hep

import (
	"bytes"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// PayloadType classifies a UDP or TCP payload for HEP: SIP, RTCP or RTP,
// or 0 when it is none of them.
func PayloadType(payload []byte) uint8 {
	switch {
	case looksSIP(payload):
		return TypeSIP
	case len(payload) >= 8 && payload[0]>>6 == 2 && payload[1] >= 200 && payload[1] <= 207:
		return TypeRTCP
	case len(payload) >= 12 && payload[0]>>6 == 2:
		return TypeRTP
	}
	return 0
}

func looksSIP(b []byte) bool {
	if bytes.HasPrefix(b, []byte("SIP/2.0 ")) {
		return true
	}
	line, _, ok := bytes.Cut(b, []byte("\r\n"))
	return ok && bytes.HasSuffix(line, []byte(" SIP/2.0")) && bytes.IndexByte(line, ' ') > 0
}

// FromPacket wraps a decoded UDP or TCP packet in a HEP v3 packet with the
// capture time t. It reports false for other packets.
func FromPacket(p *netpkt.Packet, t time.Time, typ uint8) (*Packet, bool) {
	h := &Packet{Version: 3, Src: p.IP.Src, Dst: p.IP.Dst, Time: t, Type: typ, Payload: p.Payload}
	switch {
	case p.UDP != nil:
		h.Proto, h.SrcPort, h.DstPort = netpkt.ProtoUDP, p.UDP.SrcPort, p.UDP.DstPort
	case p.TCP != nil:
		h.Proto, h.SrcPort, h.DstPort = netpkt.ProtoTCP, p.TCP.SrcPort, p.TCP.DstPort
	default:
		return nil, false
	}
	if p.IP.Version == 6 {
		h.Family = FamilyIPv6
	} else {
		h.Family = FamilyIPv4
	}
	if len(p.VLANs) > 0 {
		h.VLAN, h.HasVLAN = p.VLANs[0], true
	}
	return h, true
}
