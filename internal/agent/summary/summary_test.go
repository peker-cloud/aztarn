// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package summary

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/peker-cloud/aztarn/internal/sip"
)

func parse(t *testing.T, start string) *sip.Message {
	t.Helper()
	raw := start + "\r\nCall-ID: x\r\nCSeq: 1 OPTIONS\r\nContent-Length: 0\r\n\r\n"
	var m sip.Message
	if _, err := sip.Parse([]byte(raw), &m, sip.Limits{}, false); err != nil {
		t.Fatal(err)
	}
	return &m
}

// Requirements: 001/FR-009
func TestSummaryRows(t *testing.T) {
	tb := NewTable(ModeSummary, 0, 0)
	a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")
	opt, reg := parse(t, "OPTIONS sip:a@example.com SIP/2.0"), parse(t, "REGISTER sip:example.com SIP/2.0")
	ok200, e404 := parse(t, "SIP/2.0 200 OK"), parse(t, "SIP/2.0 404 Not Found")
	for i := range 3 {
		if tb.Observe(int64(i), a, opt, UDP) {
			t.Error("summary mode forwarded")
		}
	}
	tb.Observe(5, a, opt, TCP)
	tb.Observe(6, b, reg, UDP)
	tb.Observe(7, a, ok200, UDP)
	tb.Observe(8, a, e404, WS)
	rows := tb.Flush()
	want := []string{"192.0.2.1 OPTIONS udp 3 0-2", "192.0.2.1 OPTIONS tcp 1 5-5", "2001:db8::1 REGISTER udp 1 6-6", "192.0.2.1 2xx udp 1 7-7", "192.0.2.1 4xx ws 1 8-8"}
	if len(rows) != len(want) {
		t.Fatalf("rows %+v", rows)
	}
	for i, r := range rows {
		if got := fmt.Sprintf("%s %s %s %d %d-%d", r.SourceIP, r.MethodOrClass, r.Transport, r.Count, r.FirstAt, r.LastAt); got != want[i] {
			t.Errorf("row %d: %s, want %s", i, got, want[i])
		}
	}
	if len(tb.Flush()) != 0 {
		t.Error("window not reset")
	}
}

// Requirements: 001/FR-009
func TestRowCapAndModes(t *testing.T) {
	tb := NewTable(ModeSummary, 0, 4)
	opt := parse(t, "OPTIONS sip:a@example.com SIP/2.0")
	for i := range 10 {
		tb.Observe(int64(i), netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), opt, UDP)
	}
	rows := tb.Flush()
	if len(rows) != 5 || rows[4].MethodOrClass != "other" || rows[4].Count != 6 || tb.Overflow != 6 {
		t.Errorf("cap: %d rows, other %+v, overflow %d", len(rows), rows[len(rows)-1], tb.Overflow)
	}
	full := NewTable(ModeFull, 0, 0)
	if !full.Observe(1, netip.MustParseAddr("192.0.2.1"), opt, UDP) {
		t.Error("full mode did not forward")
	}
	sample := NewTable(ParseMode("sample"), 3, 0)
	var fwd int
	for i := range 9 {
		if sample.Observe(int64(i), netip.MustParseAddr("192.0.2.1"), opt, UDP) {
			fwd++
		}
	}
	if fwd != 3 || ParseMode("summary") != ModeSummary || ParseMode("full") != ModeFull {
		t.Errorf("sample forwarded %d of 9", fwd)
	}
	ip := netip.MustParseAddr("192.0.2.1")
	sample.Observe(0, ip, opt, UDP)
	if n := testing.AllocsPerRun(100, func() { sample.Observe(1, ip, opt, UDP) }); n != 0 {
		t.Errorf("%v allocations for a known row", n)
	}
}
