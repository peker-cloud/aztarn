// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var updateBasicCall = flag.Bool("golden.update-basic-call", false, "rewrite testdata/golden/basic-call from the generator")

const basicCallDir = "../../testdata/golden/basic-call"

func sip(lines ...string) []byte {
	var b bytes.Buffer
	body := ""
	if n := len(lines); n > 0 && lines[n-1] != "" && lines[n-1][0] == 'v' { // SDP body as last element
		body = lines[n-1]
		lines = lines[:n-1]
	}
	for _, l := range lines {
		b.WriteString(l + "\r\n")
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return b.Bytes()
}

func rtp(seq uint16, ts uint32, ssrc uint32) []byte {
	b := []byte{0x80, 0x00}
	b = binary.BigEndian.AppendUint16(b, seq)
	b = binary.BigEndian.AppendUint32(b, ts)
	b = binary.BigEndian.AppendUint32(b, ssrc)
	return append(b, make([]byte, 160)...) // 20 ms of PCMU, silent
}

// basicCallFrames is one INVITE dialog between two documentation addresses:
// INVITE, 100, 180, 200 with SDP, ACK, five RTP packets each way, BYE, 200.
func basicCallFrames() []frame {
	const (
		a, b   = "192.0.2.10:5060", "192.0.2.20:5060"
		ra, rb = "192.0.2.10:40000", "192.0.2.20:30000"
		callID = "Call-ID: 6f1d2c3b4a59@example.com"
	)
	via := "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK7a1"
	from := "From: <sip:5550001@example.com>;tag=f1"
	to := "To: <sip:5550002@example.org>"
	toTag := to + ";tag=t2"
	sdp := func(ip string, port int) string {
		return fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 %s\r\ns=-\r\nc=IN IP4 %s\r\nt=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n", ip, ip, port)
	}
	ms := time.Millisecond
	f := []frame{
		{0, a, b, sip("INVITE sip:5550002@example.org SIP/2.0", via, from, to, callID, "CSeq: 1 INVITE", "Contact: <sip:5550001@192.0.2.10:5060>", "Content-Type: application/sdp", sdp("192.0.2.10", 40000))},
		{2 * ms, b, a, sip("SIP/2.0 100 Trying", via, from, to, callID, "CSeq: 1 INVITE")},
		{150 * ms, b, a, sip("SIP/2.0 180 Ringing", via, from, toTag, callID, "CSeq: 1 INVITE")},
		{2100 * ms, b, a, sip("SIP/2.0 200 OK", via, from, toTag, callID, "CSeq: 1 INVITE", "Contact: <sip:5550002@192.0.2.20:5060>", "Content-Type: application/sdp", sdp("192.0.2.20", 30000))},
		{2110 * ms, a, b, sip("ACK sip:5550002@192.0.2.20:5060 SIP/2.0", "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK7a2", from, toTag, callID, "CSeq: 1 ACK")},
	}
	for i := range 5 {
		at := 2120*ms + time.Duration(i)*20*ms
		f = append(f,
			frame{at, ra, rb, rtp(uint16(100+i), uint32(1000+160*i), 0x1a2b3c4d)},
			frame{at + 5*ms, rb, ra, rtp(uint16(700+i), uint32(9000+160*i), 0x5e6f7081)})
	}
	f = append(f,
		frame{5000 * ms, a, b, sip("BYE sip:5550002@192.0.2.20:5060 SIP/2.0", "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK7a3", from, toTag, callID, "CSeq: 2 BYE")},
		frame{5003 * ms, b, a, sip("SIP/2.0 200 OK", "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK7a3", from, toTag, callID, "CSeq: 2 BYE")},
	)
	return f
}

const basicCallCase = `id: basic-call
description: One answered INVITE dialog over UDP between two documentation addresses, with five RTP packets each way and a BYE.
tags: []
origin: synthetic
requirements: [012/FR-002]
profiles: []
reviewed: false
reviewed_by: ""
`

// TestBasicCallCaptureIsReproducible checks that the committed case matches
// its generator. Run with -golden.update-basic-call to rewrite it; the
// rewritten case is unreviewed until a person reads expected/.
func TestBasicCallCaptureIsReproducible(t *testing.T) {
	capture := buildCapture(t, basicCallFrames())
	if *updateBasicCall {
		if err := os.MkdirAll(filepath.Join(basicCallDir, "expected"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(basicCallDir, "capture.pcapng"), capture, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(basicCallDir, "case.yaml"), []byte(basicCallCase), 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := LoadCase(basicCallDir)
		if err != nil {
			t.Fatal(err)
		}
		files, err := Generate(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(basicCallDir, "expected", "packets.yaml"), files["packets.yaml"], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	committed, err := os.ReadFile(filepath.Join(basicCallDir, "capture.pcapng"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, capture) {
		t.Error("testdata/golden/basic-call/capture.pcapng differs from its generator (run go test -run BasicCall -golden.update-basic-call)")
	}
}
