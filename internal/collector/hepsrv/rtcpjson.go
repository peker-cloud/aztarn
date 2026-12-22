// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/rtcp"
)

// MaxRTCPJSON bounds the JSON form of an RTCP report.
const MaxRTCPJSON = 16 << 10

// ErrRTCP is an RTCP payload that cannot be decoded (hep_rtcp_malformed).
var ErrRTCP = errors.New("hepsrv: malformed RTCP report")

// The JSON report form of HEP type 5. Fields not listed here are ignored;
// a listed field of the wrong JSON type refuses the report.
type jsonReport struct {
	Type        *uint32     `json:"type"`
	SSRC        uint32      `json:"ssrc"`
	ReportCount *uint32     `json:"report_count"`
	Sender      *jsonSender `json:"sender_information"`
	Blocks      []jsonBlock `json:"report_blocks"`
}

type jsonSender struct {
	NTPSec       uint32 `json:"ntp_timestamp_sec"`
	NTPUsec      uint32 `json:"ntp_timestamp_usec"`
	RTPTimestamp uint32 `json:"rtp_timestamp"`
	Packets      uint32 `json:"packets"`
	Octets       uint32 `json:"octets"`
}

type jsonBlock struct {
	SourceSSRC   uint32 `json:"source_ssrc"`
	FractionLost uint32 `json:"fraction_lost"`
	PacketsLost  int32  `json:"packets_lost"`
	HighestSeqNo uint32 `json:"highest_seq_no"`
	IAJitter     uint32 `json:"ia_jitter"`
	LSR          uint32 `json:"lsr"`
	DLSR         uint32 `json:"dlsr"`
}

// maxBlocks is the largest report count of an SR or RR (5 bits).
const maxBlocks = 31

// DecodeRTCPJSON decodes the JSON report form into one SR or RR packet.
func DecodeRTCPJSON(b []byte) ([]*agentv1.RtcpPacket, error) {
	if len(b) > MaxRTCPJSON {
		return nil, fmt.Errorf("%w: %d bytes", ErrRTCP, len(b))
	}
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return nil, fmt.Errorf("%w: not a JSON object", ErrRTCP)
	}
	var r jsonReport
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRTCP, err)
	}
	if len(r.Blocks) > maxBlocks || r.ReportCount != nil && *r.ReportCount > maxBlocks {
		return nil, fmt.Errorf("%w: more than %d report blocks", ErrRTCP, maxBlocks)
	}
	pk := &agentv1.RtcpPacket{Type: 201, Ssrc: r.SSRC}
	if r.Sender != nil {
		if r.Sender.NTPUsec >= 1_000_000 {
			return nil, fmt.Errorf("%w: ntp_timestamp_usec %d", ErrRTCP, r.Sender.NTPUsec)
		}
		pk.Type = 200
		frac := uint64(r.Sender.NTPUsec) << 32 / 1_000_000
		pk.Sender = &agentv1.RtcpSenderInfo{
			NtpTimestamp: uint64(r.Sender.NTPSec)<<32 | frac,
			RtpTimestamp: r.Sender.RTPTimestamp, PacketCount: r.Sender.Packets, OctetCount: r.Sender.Octets,
		}
	}
	if r.Type != nil {
		if *r.Type != 200 && *r.Type != 201 {
			return nil, fmt.Errorf("%w: type %d is not SR or RR", ErrRTCP, *r.Type)
		}
		pk.Type = *r.Type
	}
	for _, b := range r.Blocks {
		if b.FractionLost > 255 {
			return nil, fmt.Errorf("%w: fraction_lost %d", ErrRTCP, b.FractionLost)
		}
		pk.Reports = append(pk.Reports, &agentv1.RtcpReportBlock{
			Ssrc: b.SourceSSRC, FractionLost: b.FractionLost, CumulativeLost: b.PacketsLost,
			HighestSeq: b.HighestSeqNo, Jitter: b.IAJitter, Lsr: b.LSR, Dlsr: b.DLSR,
		})
	}
	return []*agentv1.RtcpPacket{pk}, nil
}

// rtcpPackets converts a parsed compound packet the way the agent does:
// one SR per sender, one RR per other reporter, SDES CNAMEs, BYE and XR.
func rtcpPackets(c *rtcp.Compound) []*agentv1.RtcpPacket {
	var out []*agentv1.RtcpPacket
	senders, reports := c.Senders(), c.Reports()
	blocks := func(reporter uint32) []*agentv1.RtcpReportBlock {
		var bs []*agentv1.RtcpReportBlock
		for _, b := range reports {
			if b.Reporter == reporter {
				bs = append(bs, &agentv1.RtcpReportBlock{
					Ssrc: b.SSRC, FractionLost: uint32(b.FractionLost), CumulativeLost: b.CumLost,
					HighestSeq: b.HighestSeq, Jitter: b.Jitter, Lsr: b.LSR, Dlsr: b.DLSR,
				})
			}
		}
		return bs
	}
	done := map[uint32]bool{}
	for _, s := range senders {
		done[s.SSRC] = true
		out = append(out, &agentv1.RtcpPacket{
			Type: 200, Ssrc: s.SSRC, Reports: blocks(s.SSRC),
			Sender: &agentv1.RtcpSenderInfo{NtpTimestamp: s.NTP, RtpTimestamp: s.RTPTime, PacketCount: s.PacketCount, OctetCount: s.OctetCount},
		})
	}
	for _, b := range reports {
		if !done[b.Reporter] {
			done[b.Reporter] = true
			out = append(out, &agentv1.RtcpPacket{Type: 201, Ssrc: b.Reporter, Reports: blocks(b.Reporter)})
		}
	}
	for _, n := range c.CNAMEs() {
		cname := string(n.CNAME)
		out = append(out, &agentv1.RtcpPacket{Type: 202, Ssrc: n.SSRC, Cname: &cname})
	}
	if byes := c.Byes(); len(byes) > 0 {
		out = append(out, &agentv1.RtcpPacket{Type: 203, ByeSsrcs: append([]uint32(nil), byes...)})
	}
	if v := c.VoIP(); len(v) > 0 {
		pk := &agentv1.RtcpPacket{Type: 207, Ssrc: v[0].Reporter}
		for _, m := range v {
			pk.VoipMetrics = append(pk.VoipMetrics, &agentv1.RtcpVoipMetrics{
				Ssrc: m.SSRC, LossRate: uint32(m.LossRate), DiscardRate: uint32(m.DiscardRate),
				BurstDensity: uint32(m.BurstDensity), GapDensity: uint32(m.GapDensity),
				BurstDuration: uint32(m.BurstDuration), GapDuration: uint32(m.GapDuration),
				RoundTripDelay: uint32(m.RoundTripDelay), EndSystemDelay: uint32(m.EndSystemDelay),
				SignalLevel: uint32(uint8(m.SignalLevel)), NoiseLevel: uint32(uint8(m.NoiseLevel)),
				Rerl: uint32(m.RERL), Gmin: uint32(m.Gmin), RFactor: uint32(m.RFactor), ExtRFactor: uint32(m.ExtRFactor),
				MosLq: uint32(m.MOSLQ), MosCq: uint32(m.MOSCQ), RxConfig: uint32(m.RXConfig),
				JbNominal: uint32(m.JBNominal), JbMaximum: uint32(m.JBMaximum), JbAbsMax: uint32(m.JBAbsMax),
			})
		}
		out = append(out, pk)
	}
	return out
}
