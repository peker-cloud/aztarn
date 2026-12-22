// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"errors"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/hep"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"google.golang.org/protobuf/proto"
)

const srJSON = `{"type":200,"ssrc":305419896,"report_count":1,
 "sender_information":{"ntp_timestamp_sec":3900000000,"ntp_timestamp_usec":500000,"rtp_timestamp":160,"packets":50,"octets":8000},
 "report_blocks":[{"source_ssrc":2271560481,"fraction_lost":12,"packets_lost":-1,"highest_seq_no":70000,"ia_jitter":40,"lsr":11,"dlsr":65536,"future_field":[1,2]}],
 "report_blocks_xr":{"type":7},"unknown":"ignored"}`

// Requirements: 002/FR-002
func TestRTCPJSON(t *testing.T) {
	pks, err := DecodeRTCPJSON([]byte(srJSON))
	if err != nil {
		t.Fatal(err)
	}
	want := &agentv1.RtcpPacket{
		Type: 200, Ssrc: 305419896,
		Sender:  &agentv1.RtcpSenderInfo{NtpTimestamp: 3900000000<<32 | 1<<31, RtpTimestamp: 160, PacketCount: 50, OctetCount: 8000},
		Reports: []*agentv1.RtcpReportBlock{{Ssrc: 2271560481, FractionLost: 12, CumulativeLost: -1, HighestSeq: 70000, Jitter: 40, Lsr: 11, Dlsr: 65536}},
	}
	if len(pks) != 1 || !proto.Equal(pks[0], want) {
		t.Fatalf("got %v\nwant %v", pks, want)
	}
	rr, err := DecodeRTCPJSON([]byte(`{"ssrc":1,"report_blocks":[]}`))
	if err != nil || rr[0].GetType() != 201 || rr[0].Sender != nil {
		t.Errorf("receiver report: %v %v", rr, err)
	}

	for name, in := range map[string]string{
		"string ssrc":        `{"ssrc":"1"}`,
		"negative ssrc":      `{"ssrc":-1}`,
		"fractional jitter":  `{"report_blocks":[{"ia_jitter":1.5}]}`,
		"blocks not a list":  `{"report_blocks":{}}`,
		"fraction above 255": `{"report_blocks":[{"fraction_lost":256}]}`,
		"too many blocks":    `{"report_count":32}`,
		"usec out of range":  `{"sender_information":{"ntp_timestamp_usec":1000000}}`,
		"SDES type":          `{"type":202}`,
		"array":              `[{"ssrc":1}]`,
		"null":               `null`,
		"trailing data":      `{"ssrc":1} {}`,
		"truncated":          `{"ssrc":1`,
		"too large":          `{"x":"` + strings.Repeat("a", MaxRTCPJSON) + `"}`,
	} {
		if _, err := DecodeRTCPJSON([]byte(in)); !errors.Is(err, ErrRTCP) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The JSON form becomes an RTCP item with form hep_json; binary RTCP goes
// through internal/rtcp; both are refused as hep_rtcp_malformed when they
// do not decode.
//
// Requirements: 002/FR-002, 002/FR-027
func TestRTCPItems(t *testing.T) {
	src := mustSources(t).Lookup(keyedAddr)
	rtcpPacket := func(payload string, corr string) *hep.Packet {
		p := sipPacket()
		p.Type, p.Payload, p.CorrelationID = hep.TypeRTCP, []byte(payload), corr
		p.SrcPort, p.DstPort = 40001, 50001
		return p
	}
	it, reason := Normalize(rtcpPacket(srJSON, "hep-call-1@example.com"), src)
	if reason != "" || it.Kind != ingest.KindRTCP || it.RTCP.Form != ingest.RTCPHEPJSON || string(it.CallID) != "hep-call-1@example.com" {
		t.Fatalf("JSON report: %q %+v", reason, it)
	}
	// RFC 3550 receiver report with one block, then SDES CNAME.
	rr := "\x81\xc9\x00\x07\x00\x00\x00\x01" + "\x00\x00\x00\x02" + "\x05\x00\x00\x03" + "\x00\x00\x00\x10" + "\x00\x00\x00\x20" + "\x00\x00\x00\x00" + "\x00\x00\x00\x00" +
		"\x81\xca\x00\x03\x00\x00\x00\x01\x01\x03abc\x00\x00\x00"
	it, reason = Normalize(rtcpPacket(rr, ""), src)
	if reason != "" || it.RTCP.Form != ingest.RTCPBinary || it.CallID != nil {
		t.Fatalf("binary report: %q %+v", reason, it)
	}
	if it.Flow.Src.Port() != 40001 || it.Flow.Dst.Port() != 50001 {
		t.Errorf("flow key %v", it.Flow)
	}
	pks := it.RTCP.Report.GetPackets()
	if len(pks) != 2 || pks[0].GetType() != 201 || pks[0].GetReports()[0].GetCumulativeLost() != 3 || pks[1].GetCname() != "abc" {
		t.Errorf("binary packets: %v", pks)
	}
	for name, payload := range map[string]string{
		"bad JSON":       `{"ssrc":"x"}`,
		"not RTCP":       "hello",
		"short binary":   "\x81\xc9\x00",
		"empty":          "",
		"too long JSON":  `{"x":"` + strings.Repeat("a", MaxRTCPJSON) + `"}`,
		"bad length RR":  "\x81\xc9\x00\x09\x00\x00\x00\x01",
		"version 1 RTCP": "\x41\xc9\x00\x01\x00\x00\x00\x01",
	} {
		if _, reason := Normalize(rtcpPacket(payload, ""), src); reason != ReasonRTCPMalformed {
			t.Errorf("%s: %q", name, reason)
		}
	}
}

func FuzzHEPRTCPJSON(f *testing.F) {
	f.Add([]byte(srJSON))
	f.Add([]byte(`{"ssrc":1,"report_blocks":[{"fraction_lost":255}]}`))
	f.Add([]byte(`{"sender_information":null}`))
	f.Fuzz(func(t *testing.T, in []byte) {
		pks, err := DecodeRTCPJSON(in)
		if err != nil {
			if !errors.Is(err, ErrRTCP) {
				t.Fatalf("error not ErrRTCP: %v", err)
			}
			return
		}
		if len(in) > MaxRTCPJSON || len(pks) != 1 || len(pks[0].GetReports()) > maxBlocks {
			t.Fatalf("accepted %d bytes as %v", len(in), pks)
		}
		if ty := pks[0].GetType(); ty != 200 && ty != 201 {
			t.Fatalf("type %d", ty)
		}
	})
}
