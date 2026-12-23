// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ladder

import (
	"strings"
	"testing"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

func hop(ms int64, raw string, offset int64) *callv1.Hop {
	o := &callv1.Observation{
		CorrectedNs: 5_000_000_000 + ms*1_000_000, Raw: []byte(raw),
		Src: &agentv1.Endpoint{Ip: []byte{192, 0, 2, 10}, Port: 5060}, Dst: &agentv1.Endpoint{Ip: []byte{198, 51, 100, 20}, Port: 5060},
	}
	if offset != 0 {
		o.Correction = &callv1.ClockCorrection{OffsetNs: offset}
	}
	return &callv1.Hop{Observations: []*callv1.Observation{o}}
}

// Requirements: 003/FR-025
func TestStored(t *testing.T) {
	d := &callv1.CallDetail{Hops: []*callv1.Hop{
		hop(0, "INVITE sip:5550002@example.org SIP/2.0\r\nX: y\r\n\r\n", 0),
		hop(412, "SIP/2.0 200 OK\r\n\r\n", -40_000_000), hop(900, "BYE sip:a\x1b[2J\xff@example.com SIP/2.0\r\n\r\n", 0),
		{},
	}}
	add := []*callv1.LateAddition{
		{Hops: []*callv1.Hop{hop(500, "ACK sip:5550002@example.org SIP/2.0\r\n\r\n", 0), {}}},
		{Hops: []*callv1.Hop{hop(950, "SIP/2.0 200 OK\r\n\r\n", 0)}},
	}
	var b strings.Builder
	for _, l := range Stored(d, add) {
		l.Write(&b)
	}
	const ends = "192.0.2.10:5060 -> 198.51.100.20:5060  "
	want := "         0  " + ends + "INVITE sip:5550002@example.org\n" +
		"    412000  " + ends + "200 OK [corrected 40000 us]\n" +
		"    500000  " + ends + "ACK sip:5550002@example.org [late]\n" +
		"    900000  " + ends + "BYE sip:a\uFFFD[2J\uFFFD@example.com\n" +
		"    950000  " + ends + "200 OK [late]\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	if Stored(nil, nil) != nil {
		t.Error("lines without hops")
	}
}
