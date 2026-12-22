// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/hep"
)

var (
	keyedAddr = netip.MustParseAddr("192.0.2.10")
	openAddr  = netip.MustParseAddr("198.51.100.3")
	otherAddr = netip.MustParseAddr("203.0.113.9")
	captured  = time.Date(2026, 12, 22, 10, 0, 0, 123456000, time.UTC)
)

const testKey = "s3cret-hep-key"

func testSources() []config.HEPSource {
	return []config.HEPSource{
		{Name: "edge-proxy", Addresses: []string{"192.0.2.10/32", "127.0.0.1/32", "::1/128"}, NodeIDs: []uint32{2001, 2002}, KeyEnv: "X", Key: []byte(testKey)},
		{Name: "old-pbx", Addresses: []string{"198.51.100.0/28"}, NoKey: true},
	}
}

func mustSources(t testing.TB) *Sources {
	t.Helper()
	s, err := NewSources(testSources())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const sdpBody = "v=0\r\no=- 1 1 IN IP4 192.0.2.10\r\ns=-\r\nc=IN IP4 192.0.2.10\r\nt=0 0\r\nm=audio 40000 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=sendrecv\r\n"

var invite = "INVITE sip:+15550100@example.com SIP/2.0\r\n" +
	"Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-1\r\n" +
	"From: <sip:+15550101@example.com>;tag=a1\r\n" +
	"To: <sip:+15550100@example.com>\r\n" +
	"Call-ID: hep-call-1@example.com\r\n" +
	"CSeq: 1 INVITE\r\n" +
	"Content-Type: application/sdp\r\n" +
	"Content-Length: " + strconv.Itoa(len(sdpBody)) + "\r\n\r\n" + sdpBody

// sipPacket is a valid HEP v3 SIP packet of the keyed source.
func sipPacket() *hep.Packet {
	return &hep.Packet{
		Version: 3, Proto: 17, Src: keyedAddr, Dst: netip.MustParseAddr("198.51.100.20"), SrcPort: 5060, DstPort: 5060,
		Time: captured, Type: hep.TypeSIP, NodeID: 2001, AuthKey: testKey, Payload: []byte(invite),
	}
}

func encode(t testing.TB, p *hep.Packet) []byte {
	t.Helper()
	enc := hep.Encode
	if p.Version == 2 {
		enc = hep.EncodeV2
	}
	b, err := enc(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
