// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hep

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"reflect"
	"testing"
	"time"
)

var at = time.Date(2026, 12, 21, 12, 30, 0, 123456000, time.UTC)

func full(src, dst string) *Packet {
	return &Packet{
		Version: 3, Family: FamilyIPv4, Proto: 17,
		Src: netip.MustParseAddr(src), Dst: netip.MustParseAddr(dst),
		SrcPort: 5060, DstPort: 5080, Time: at, Type: TypeSIP,
		NodeID: 2001, NodeName: "node-a", AuthKey: "secret", CorrelationID: "call-1@example.com",
		VLAN: 42, HasVLAN: true, KeepAlive: 30,
		Payload: []byte("BYE sip:alice@example.com SIP/2.0\r\n\r\n"),
		Extra:   []Chunk{{Vendor: 0x0003, Type: 0x0020, Data: []byte{1, 2}}},
	}
}

// Requirements: 012/FR-003
func TestV3RoundTripWithEveryChunk(t *testing.T) {
	v6 := full("2001:db8::1", "2001:db8::2")
	v6.Family = FamilyIPv6
	rtcp := full("192.0.2.1", "192.0.2.2")
	rtcp.Type, rtcp.Compressed, rtcp.HasVLAN, rtcp.VLAN = TypeRTCP, true, false, 0
	for _, in := range []*Packet{full("192.0.2.1", "198.51.100.2"), v6, rtcp} {
		b, err := Encode(in)
		if err != nil {
			t.Fatal(err)
		}
		if string(b[:4]) != "HEP3" || int(binary.BigEndian.Uint16(b[4:])) != len(b) {
			t.Fatalf("bad header % x", b[:6])
		}
		out, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(in, out) {
			t.Errorf("round trip:\n in %+v\nout %+v", in, out)
		}
	}
}

// Requirements: 012/FR-003
func TestV2RoundTripAndLayout(t *testing.T) {
	in := &Packet{Version: 2, Family: FamilyIPv4, Proto: 17, Src: netip.MustParseAddr("192.0.2.1"), Dst: netip.MustParseAddr("192.0.2.2"), SrcPort: 5060, DstPort: 5060, Time: at, NodeID: 7, Type: TypeSIP, Payload: []byte("OPTIONS")}
	b, err := EncodeV2(in)
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 2 || b[1] != 28 || b[2] != FamilyIPv4 || binary.BigEndian.Uint16(b[4:]) != 5060 {
		t.Errorf("header % x", b[:8])
	}
	if sec := binary.LittleEndian.Uint32(b[16:]); sec != uint32(at.Unix()) {
		t.Errorf("seconds %d", sec)
	}
	out, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip:\n in %+v\nout %+v", in, out)
	}
	v6 := *in
	v6.Src, v6.Dst, v6.Family = netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2"), FamilyIPv6
	b, _ = EncodeV2(&v6)
	out, err = Decode(b)
	if err != nil || out.Src != v6.Src || !bytes.Equal(out.Payload, v6.Payload) {
		t.Errorf("IPv6 v2: %v %+v", err, out)
	}
}

func TestDecodeRejectsMalformed(t *testing.T) {
	good, _ := Encode(full("192.0.2.1", "192.0.2.2"))
	long := append([]byte{}, good...)
	binary.BigEndian.PutUint16(long[4:], uint16(len(good)+1))
	badChunk := append([]byte{}, good...)
	binary.BigEndian.PutUint16(badChunk[6+4:], 3) // first chunk length below 6
	mixed := full("192.0.2.1", "192.0.2.2")
	mixed.Dst = netip.MustParseAddr("2001:db8::2")
	cases := map[string][]byte{
		"empty":         nil,
		"bad magic":     []byte("HEP4\x00\x06"),
		"length > data": long,
		"short chunk":   badChunk,
		"no addresses":  []byte("HEP3\x00\x06"),
		"v2 short":      {2, 28, 2, 17, 0, 1},
		"v2 family":     append([]byte{2, 28, 99, 17, 0, 1, 0, 1}, make([]byte, 20)...),
		"truncated":     good[:len(good)-3],
	}
	for name, b := range cases {
		if _, err := Decode(b); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Encode(mixed); err == nil {
		t.Error("mixed address families encoded")
	}
}
