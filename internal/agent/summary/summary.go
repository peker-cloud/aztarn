// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package summary

import (
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/sip"
)

// MaxRows is the number of rows per batch window (data-model.md).
const MaxRows = 4096

// Mode is sip.non_invite.mode.
type Mode uint8

// Modes.
const (
	ModeSummary Mode = iota // count only
	ModeFull                // forward every message
	ModeSample              // forward one message in SampleEvery per method
)

// ParseMode maps the configuration value.
func ParseMode(s string) Mode {
	switch s {
	case "full":
		return ModeFull
	case "sample":
		return ModeSample
	}
	return ModeSummary
}

// Transport of a summarized message.
type Transport uint8

// Transports.
const (
	UDP Transport = iota
	TCP
	WS
)

var transportNames = [...]string{"udp", "tcp", "ws"}

func (t Transport) String() string { return transportNames[t] }

const methodLen = 16

type rowKey struct {
	src       netip.Addr
	method    [methodLen]byte // method or "1xx".."6xx"
	transport Transport
}

// Row is one summary row (data-model.md, Non-INVITE summary row).
type Row struct {
	SourceIP      netip.Addr
	MethodOrClass string
	Transport     Transport
	Count         uint64
	FirstAt       int64
	LastAt        int64
}

// Table counts SIP messages outside dialogs for one batch window. It is
// owned by the pipeline goroutine.
type Table struct {
	Mode        Mode
	SampleEvery uint64
	Max         int

	rows    map[rowKey]*Row
	order   []*Row
	other   Row
	sampled map[[methodLen]byte]uint64

	Overflow uint64 // non_invite_overflow_total
}

// NewTable returns an empty table.
func NewTable(mode Mode, sampleEvery int, max int) *Table {
	if max <= 0 {
		max = MaxRows
	}
	if sampleEvery <= 0 {
		sampleEvery = 1
	}
	return &Table{
		Mode: mode, SampleEvery: uint64(sampleEvery), Max: max,
		rows: map[rowKey]*Row{}, sampled: map[[methodLen]byte]uint64{},
		other: Row{MethodOrClass: "other"},
	}
}

func methodKey(m *sip.Message) [methodLen]byte {
	var k [methodLen]byte
	if m.IsRequest {
		copy(k[:], m.Method)
		return k
	}
	k[0], k[1], k[2] = byte('0'+m.Status/100), 'x', 'x'
	return k
}

func keyString(k [methodLen]byte) string {
	n := 0
	for n < methodLen && k[n] != 0 {
		n++
	}
	return string(k[:n])
}

// Observe counts a message outside any dialog and reports whether it is
// forwarded whole: always in full mode, the first of every SampleEvery
// per method in sample mode, never in summary mode.
func (t *Table) Observe(at int64, src netip.Addr, m *sip.Message, tr Transport) bool {
	k := rowKey{src: src, method: methodKey(m), transport: tr}
	r, ok := t.rows[k]
	if !ok {
		if len(t.rows) >= t.Max {
			t.Overflow++
			r = &t.other
			if r.Count == 0 {
				r.FirstAt = at
			}
		} else {
			r = &Row{SourceIP: src, MethodOrClass: keyString(k.method), Transport: tr, FirstAt: at}
			t.rows[k] = r
			t.order = append(t.order, r)
		}
	}
	r.Count++
	r.LastAt = at
	switch t.Mode {
	case ModeFull:
		return true
	case ModeSample:
		n := t.sampled[k.method]
		t.sampled[k.method] = n + 1
		return n%t.SampleEvery == 0
	}
	return false
}

// Flush returns the rows of the window in first-seen order, with the
// other row last when it counted anything, and starts a new window.
func (t *Table) Flush() []Row {
	out := make([]Row, 0, len(t.order)+1)
	for _, r := range t.order {
		out = append(out, *r)
	}
	if t.other.Count > 0 {
		out = append(out, t.other)
	}
	clear(t.rows)
	t.order = t.order[:0]
	t.other = Row{MethodOrClass: "other"}
	return out
}
