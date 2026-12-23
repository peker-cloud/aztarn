// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sdp

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

const offer = `v=0
o=alice 2890844526 2890844526 IN IP4 192.0.2.10
s=-
c=IN IP4 192.0.2.10
t=0 0
a=sendonly
m=audio 49170 RTP/AVP 0 8 97 101
a=rtpmap:97 opus/48000/2
a=rtpmap:101 telephone-event/8000
a=rtcp:49180 IN IP4 198.51.100.7
a=ssrc:12345 cname:a@example.org
a=ssrc:12345 msid:x
a=ssrc:777 cname:a@example.org
m=video 51372/2 RTP/SAVP 31
c=IN IP6 2001:db8::5
a=recvonly
a=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:QUJD
m=audio 0 UDP/TLS/RTP/SAVPF 111
a=rtcp-mux
a=fingerprint:sha-256 AB:CD
a=inactive
`

// Requirements: 001/FR-008
func TestParseOffer(t *testing.T) {
	var s Session
	if err := Parse(crlf(offer), &s); err != nil {
		t.Fatal(err)
	}
	m := s.Media()
	if len(m) != 3 || s.Truncated {
		t.Fatalf("%d sections, truncated %v", len(m), s.Truncated)
	}
	a := m[0]
	if string(a.Type) != "audio" || a.Port != 49170 || a.Addr != netip.MustParseAddr("192.0.2.10") || a.Dir != SendOnly {
		t.Errorf("audio: %s %d %v %v", a.Type, a.Port, a.Addr, a.Dir)
	}
	if !slices.Equal(a.Formats(), []uint8{0, 8, 97, 101}) || len(a.RTPMaps()) != 2 || a.RTPMaps()[0].Channels != 2 {
		t.Errorf("formats %v maps %+v", a.Formats(), a.RTPMaps())
	}
	if a.RTCPPort != 49180 || a.RTCPAddr != netip.MustParseAddr("198.51.100.7") || a.RTCPMux || a.Secure() {
		t.Errorf("rtcp %d %v mux %v secure %v", a.RTCPPort, a.RTCPAddr, a.RTCPMux, a.Secure())
	}
	if !slices.Equal(a.SSRCs(), []uint32{12345, 777}) {
		t.Errorf("ssrcs %v", a.SSRCs())
	}
	for pt, want := range map[uint8]uint32{0: 8000, 8: 8000, 97: 48000, 101: 8000, 9: 8000} {
		if r, ok := a.ClockRate(pt); !ok || r != want {
			t.Errorf("clock rate of %d = %d %v", pt, r, ok)
		}
	}
	if _, ok := a.ClockRate(96); ok {
		t.Error("dynamic payload type without rtpmap has a clock rate")
	}
	v := m[1]
	if v.Port != 51372 || v.Addr != netip.MustParseAddr("2001:db8::5") || v.Dir != RecvOnly || !v.Crypto || !v.Secure() {
		t.Errorf("video %+v", v)
	}
	if r, _ := v.ClockRate(31); r != 90000 {
		t.Errorf("H261 rate %d", r)
	}
	d := m[2]
	if d.Port != 0 || !d.RTCPMux || !d.Fingerprint || d.Dir != Inactive || d.Dir.String() != "inactive" {
		t.Errorf("closed section %+v", d)
	}
}

// Requirements: 001/FR-008
func TestLimitsAndErrors(t *testing.T) {
	var b strings.Builder
	b.WriteString("v=0\nc=IN IP4 192.0.2.1\n")
	for i := range MaxMedia + 2 {
		fmt.Fprintf(&b, "m=audio %d RTP/AVP 0\n", 10000+2*i)
	}
	var s Session
	if err := Parse([]byte(b.String()), &s); err != nil || len(s.Media()) != MaxMedia || !s.Truncated {
		t.Errorf("media limit: %d %v %v", len(s.Media()), s.Truncated, err)
	}
	b.Reset()
	b.WriteString("v=0\nm=audio 10000 RTP/AVP 0\n")
	for i := range MaxAttributes + 5 {
		fmt.Fprintf(&b, "a=ssrc:%d\n", i)
	}
	b.WriteString("a=rtcp-mux\n")
	if err := Parse([]byte(b.String()), &s); err != nil || !s.Truncated || s.Media()[0].RTCPMux || len(s.Media()[0].SSRCs()) != MaxSSRCs {
		t.Errorf("attribute limit: %v %v", s.Truncated, err)
	}
	for in, want := range map[string]error{
		"":                            ErrVersion,
		"v=1\n":                       ErrVersion,
		"v=0\nc=IN IP4\n":             ErrConnection,
		"v=0\nc=IN IP4 2001:db8::1\n": ErrConnection,
		"v=0\nm=audio x RTP/AVP 0\n":  ErrMedia,
		"v=0\nm=audio\n":              ErrMedia,
	} {
		if err := Parse([]byte(in), &s); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", in, err, want)
		}
	}
	// A host name in c= is not an error; the address is unknown.
	if err := Parse([]byte("v=0\nc=IN IP4 media.example.com\nm=audio 4000 RTP/AVP 0\n"), &s); err != nil || s.Media()[0].Addr.IsValid() {
		t.Errorf("host name: %v %v", s.Media()[0].Addr, err)
	}
}

// Requirements: 003/FR-002
func TestEncoding(t *testing.T) {
	var s Session
	if err := Parse([]byte("v=0\r\nc=IN IP4 192.0.2.10\r\nm=audio 10000 RTP/AVP 96 18 0 97\r\na=rtpmap:96 opus/48000/2\r\na=rtpmap:0 PCMU/8000\r\n"), &s); err != nil {
		t.Fatal(err)
	}
	for pt, want := range map[uint8]string{96: "opus", 18: "G729", 0: "PCMU", 97: ""} {
		if got := s.Media()[0].Encoding(pt); got != want {
			t.Errorf("payload type %d: %q, want %q", pt, got, want)
		}
	}
}
