// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dialog

import (
	"fmt"
	"testing"
	"time"
	"unsafe"
)

func rejected(t *testing.T, tb *Table, c *call) {
	t.Helper()
	c.send("SIP/2.0 486 Busy Here", "INVITE", "b2")
	if c.d.State != Closed || len(c.closed) == 0 || tb.Get(c.d.Ref) != nil {
		t.Fatalf("state %v closed %d", c.d.State, len(c.closed))
	}
}

// A finished dialog is recognized until 5 s after its last message, and
// its close record is sent once, at the final response.
// Requirements: 001/FR-032
func TestLingerIdle(t *testing.T) {
	tb, clk := newTable(10)
	c := newCall(t, tb, clk, "idle")
	rejected(t, tb, c)
	closedAt := c.d.ClosedAt
	for range 4 {
		c.advance(time.Second)
	}
	if tb.Lookup([]byte("idle")) != c.d {
		t.Fatal("gone after 4 s")
	}
	c.send("ACK sip:bob@example.com SIP/2.0", "ACK", "b2")
	for range 4 {
		c.advance(time.Second)
	}
	if tb.Lookup([]byte("idle")) != c.d || c.d.ClosedAt != closedAt || c.d.CloseReason != ReasonRejected {
		t.Fatal("the ACK did not keep the dialog, or changed its end")
	}
	c.advance(time.Second)
	c.advance(time.Second)
	if tb.Lookup([]byte("idle")) != nil || tb.Lingering() != 0 || len(c.closed) != 1 {
		t.Fatalf("lingering %d closed %d", tb.Lingering(), len(c.closed))
	}
}

// Messages that keep arriving hold the slot for at most 32 s.
// Requirements: 001/FR-032
func TestLingerMaximum(t *testing.T) {
	tb, clk := newTable(10)
	c := newCall(t, tb, clk, "max")
	rejected(t, tb, c)
	n := 0
	for tb.Lookup([]byte("max")) != nil && n < 60 {
		c.send("SIP/2.0 486 Busy Here", "INVITE", "b2")
		c.advance(time.Second)
		n++
	}
	if n < 32 || n > 33 || len(c.closed) != 1 {
		t.Fatalf("released after %d s, closed %d", n, len(c.closed))
	}
}

// A 2xx opens a rejected or cancelled dialog again, never one that ended
// with BYE; the call then ends as any other.
// Requirements: 001/FR-032, 001/FR-010
func TestLingerReopens(t *testing.T) {
	tb, clk := newTable(10)
	r := newCall(t, tb, clk, "fork")
	rejected(t, tb, r)
	r.send("SIP/2.0 200 OK", "INVITE", "other")
	if r.d.State != Confirmed || r.d.CloseReason != ReasonNone || string(r.d.ToTag()) != "other" || tb.Len() != 1 || tb.Lingering() != 0 {
		t.Fatalf("fork: state %v reason %v", r.d.State, r.d.CloseReason)
	}
	for range 40 {
		r.advance(time.Second)
	}
	if tb.Get(r.d.Ref) != r.d {
		t.Fatal("the reopened dialog left with the linger")
	}
	r.send("BYE sip:alice@example.org SIP/2.0", "BYE", "other")
	r.send("SIP/2.0 200 OK", "BYE", "other")
	if len(r.closed) != 2 || r.d.CloseReason != ReasonBye {
		t.Fatalf("closed %d reason %v", len(r.closed), r.d.CloseReason)
	}
	r.send("SIP/2.0 200 OK", "INVITE", "other")
	if r.d.State != Closed {
		t.Error("a late 200 opened a call that ended with BYE")
	}

	c := newCall(t, tb, clk, "cancel")
	c.send("CANCEL sip:bob@example.com SIP/2.0", "CANCEL", "")
	c.send("SIP/2.0 200 OK", "CANCEL", "")
	c.send("SIP/2.0 200 OK", "INVITE", "b2")
	if c.d.State != Confirmed {
		t.Errorf("2xx after the 200 for the CANCEL: %v", c.d.State)
	}
}

// Dialogs that a timeout closed do not linger, and shutdown leaves none.
// Requirements: 001/FR-032
func TestLingerOnlyAfterSIPEnds(t *testing.T) {
	tb, clk := newTable(10)
	c := newCall(t, tb, clk, "timeout")
	tb.Close(c.d, clk.Now().UnixNano(), ReasonTimeoutUnanswered, c.onClose)
	if tb.Lingering() != 0 || tb.Lookup([]byte("timeout")) != nil {
		t.Error("a timeout lingers")
	}
	a, b := newCall(t, tb, clk, "a"), newCall(t, tb, clk, "b")
	rejected(t, tb, a)
	tb.CloseAll(clk.Now().UnixNano(), ReasonShutdown, b.onClose)
	if tb.Lingering() != 0 || tb.Len() != 0 || len(b.closed) != 1 || len(a.closed) != 1 {
		t.Errorf("lingering %d len %d", tb.Lingering(), tb.Len())
	}
}

// Lingering dialogs give their place to new ones: the table neither
// refuses nor evicts for them.
// Requirements: 001/FR-032, 001/FR-010
func TestLingerGivesWay(t *testing.T) {
	tb, clk := newTable(3)
	a, b := newCall(t, tb, clk, "a"), newCall(t, tb, clk, "b")
	active := newCall(t, tb, clk, "active")
	rejected(t, tb, a)
	rejected(t, tb, b)
	newCall(t, tb, clk, "c")
	if tb.Lookup([]byte("a")) != nil || tb.Lookup([]byte("b")) != b.d {
		t.Error("the one that closed first did not give way")
	}
	newCall(t, tb, clk, "d")
	if tb.Len() != 3 || tb.Lingering() != 0 || tb.Refused != 0 || tb.Evicted != 0 || tb.Get(active.d.Ref) != active.d {
		t.Errorf("len %d refused %d evicted %d", tb.Len(), tb.Refused, tb.Evicted)
	}
}

// The number of lingering dialogs and their list are bounded, whether they
// expire, give way or are released for another INVITE.
// Requirements: 001/FR-032
func TestLingerBounds(t *testing.T) {
	tb, clk := newTable(5000)
	first := newCall(t, tb, clk, "first")
	rejected(t, tb, first)
	for i := range 3 * MaxLingering {
		c := newCall(t, tb, clk, fmt.Sprintf("n-%d", i))
		rejected(t, tb, c)
		if i%2 == 0 {
			tb.Release(c.d)
		}
		if tb.Lingering() > MaxLingering || len(tb.fifo) > 2*MaxLingering {
			t.Fatalf("lingering %d list %d", tb.Lingering(), len(tb.fifo))
		}
	}
	if tb.Lingering() != MaxLingering || tb.Lookup([]byte("first")) != nil {
		t.Errorf("lingering %d", tb.Lingering())
	}
	for i := range 5 * MaxLingering { // each expires before the next closes
		c := newCall(t, tb, clk, fmt.Sprintf("e-%d", i))
		rejected(t, tb, c)
		for range 7 {
			c.advance(time.Second)
		}
	}
	if tb.Lingering() != 0 || len(tb.fifo) > 2*MaxLingering || tb.n > MaxLingering+2 {
		t.Errorf("lingering %d list %d slots %d", tb.Lingering(), len(tb.fifo), tb.n)
	}
}

// Steady call turnover reuses slots and the list: no allocation per call,
// and little memory with every lingering slot in use.
// Requirements: 001/FR-032
func TestLingerDoesNotAllocate(t *testing.T) {
	tb, clk := newTable(5000)
	c := newCall(t, tb, clk, "0000")
	invite := c.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", "", "")
	busy := c.msg("SIP/2.0 486 Busy Here", "INVITE", "b2", "")
	id := []byte("0000")
	invite.CallID, busy.CallID = id, id
	n := 0
	one := func() {
		n++
		for i, v := 3, n; i >= 0; i, v = i-1, v/10 {
			id[i] = byte('0' + v%10)
		}
		now := clk.Now().UnixNano()
		if d := tb.Lookup(id); d != nil {
			tb.Release(d)
		}
		d, err := tb.Create(now, invite, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.OnMessage(d, now, busy, nil)
	}
	for range 10000 {
		one()
	}
	if a := testing.AllocsPerRun(5000, one); a != 0 {
		t.Errorf("%.2f allocations per call", a)
	}
	size := tb.n*int(unsafe.Sizeof(Dialog{})) + cap(tb.fifo)*int(unsafe.Sizeof(linger{}))
	t.Logf("%d slots, %d KiB", tb.n, size>>10)
	if size > 1<<20 {
		t.Errorf("%d bytes", size)
	}
}
