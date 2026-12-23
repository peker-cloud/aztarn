// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/peker-cloud/aztarn/internal/agent/instr"

	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/rtp"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// warm returns a pipeline that has seen a generated call up to its first
// RTCP report, with one RTP and one RTCP packet of that call.
func warm(tb testing.TB) (p *Pipeline, rtpPk, rtcpPk capture.Packet) {
	tb.Helper()
	prof := profile()
	prof.CallMix.AnswerRatio = 1
	prof.Duration.Mu, prof.Duration.CapS = 2.5, 10
	frames, _ := synth.Generate(prof, synth.Options{Calls: 1, CPS: 1, Start: synth.Epoch})
	p, err := New(testConfig(), transport.NewQueue(1<<30), metrics.New(), frames[0].Time.UnixNano())
	if err != nil {
		tb.Fatal(err)
	}
	// An idle instruction manager costs nothing on the packet path.
	p.NewInstructions(instr.Config{}, instr.Deps{})
	for _, f := range frames {
		pk := capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
		p.Packet(&pk)
		d := &p.pkt
		if d.proto != 17 || d.dport < 10000 || p.flows.Len() == 0 {
			continue
		}
		switch {
		case rtp.LooksLikeRTCP(d.payload) || len(d.payload) > 1 && d.payload[1] == 200:
			if rtcpPk.Data == nil {
				rtcpPk = pk
			}
		case rtpPk.Data == nil && p.flows.Lookup(keyOf(p)) != nil:
			rtpPk = pk
		}
		if rtpPk.Data != nil && rtcpPk.Data != nil {
			return p, rtpPk, rtcpPk
		}
	}
	tb.Fatal("no RTP or RTCP in the generated call")
	return
}

// Requirements: 001/FR-014
func TestPacketPathsDoNotAllocate(t *testing.T) {
	p, rtpPk, rtcpPk := warm(t)
	for name, pk := range map[string]*capture.Packet{"rtp": &rtpPk, "rtcp": &rtcpPk} {
		p.Packet(pk) // first use fills the pools
		if n := testing.AllocsPerRun(1000, func() { p.Packet(pk) }); n != 0 {
			t.Errorf("%s: %v allocations per packet", name, n)
		}
	}
	if n := testing.AllocsPerRun(1000, func() { p.dialogs.Lookup([]byte("missing@example.com")) }); n != 0 {
		t.Errorf("sip index: %v allocations", n)
	}
}

func BenchmarkRTPPath(b *testing.B) {
	p, pk, _ := warm(b)
	b.ReportAllocs()
	for b.Loop() {
		p.Packet(&pk)
	}
}

func BenchmarkRTCPPath(b *testing.B) {
	p, _, pk := warm(b)
	b.ReportAllocs()
	for b.Loop() {
		p.Packet(&pk) // a full batch flushes itself at batch.max_bytes
	}
}

// BenchmarkSIPOutsideDialog measures an OPTIONS that belongs to no dialog:
// what a SIP flood costs per message (001 SC-005).
func BenchmarkSIPOutsideDialog(b *testing.B) {
	p, pk, _ := warm(b)
	msg := "OPTIONS sip:bob@example.com SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.66:5060;branch=z9hG4bKflood\r\n" +
		"From: <sip:probe@example.com>;tag=f1\r\nTo: <sip:bob@example.com>\r\nCall-ID: flood@example.com\r\n" +
		"CSeq: 1 OPTIONS\r\nMax-Forwards: 70\r\nContent-Length: 0\r\n\r\n"
	hdr := make([]byte, 42, 42+len(msg))
	hdr[12], hdr[14], hdr[22], hdr[23] = 0x08, 0x45, 64, 17
	binary.BigEndian.PutUint16(hdr[16:], uint16(28+len(msg)))
	copy(hdr[26:], []byte{192, 0, 2, 66, 198, 51, 100, 20})
	binary.BigEndian.PutUint16(hdr[34:], 5060)
	binary.BigEndian.PutUint16(hdr[36:], 5060)
	binary.BigEndian.PutUint16(hdr[38:], uint16(8+len(msg)))
	pk.Data = append(hdr, msg...)
	pk.WireLen = len(pk.Data)
	p.Packet(&pk)
	if !bytes.Equal(p.msg.Method, []byte("OPTIONS")) {
		b.Fatal("the OPTIONS was not parsed")
	}
	b.ReportAllocs()
	for b.Loop() {
		p.Packet(&pk)
	}
}

// BenchmarkSIPIndex measures the Call-ID lookup with 5,000 dialogs.
func BenchmarkSIPIndex(b *testing.B) {
	p, _, _ := warm(b)
	ids := make([][]byte, 5000)
	for i := range ids {
		ids[i] = []byte(fmt.Sprintf("bench-%d@example.com", i))
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		p.dialogs.Lookup(ids[i%len(ids)])
		i++
	}
}
