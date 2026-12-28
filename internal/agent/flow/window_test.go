// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/rtp"
)

// desk is a table with a window, and a clock.
type desk struct {
	t      *testing.T
	table  *Table
	w      *Window
	now    int64
	seq    uint16
	places int
	held   map[Ref]Key
	sent   []string
}

func newDesk(t *testing.T) *desk {
	d := &desk{t: t, table: NewTable(1000, 10), places: 1000, held: map[Ref]Key{}, now: int64(time.Hour)}
	d.w = NewWindow(d.table)
	d.w.Max = 64
	d.w.Look = func(k Key, r Ref, until int64) bool {
		if until <= d.now {
			t.Errorf("a place that is over: %d", until)
		}
		if _, ok := d.held[r]; !ok && len(d.held) >= d.places {
			return false
		}
		d.held[r] = k
		return true
	}
	d.w.Stop = func(k Key, r Ref) {
		if d.held[r] != k {
			t.Errorf("gives back %v, which has %v", k, d.held[r])
		}
		delete(d.held, r)
	}
	d.w.Send = func(f *Flow, hashes []uint64, first int64) {
		d.sent = append(d.sent, fmt.Sprintf("%s %d at %d", f.Key.Dst, len(hashes), (d.now-first)/int64(time.Millisecond)))
	}
	return d
}

// call adds the two directions of a leg between a phone and the server.
func (d *desk) call(n int, phone, server string) (in, out *Flow) {
	d.t.Helper()
	a, b := ap(phone), ap(server)
	d.table.Expect(newDialog(uint32(n), a, b, false), d.now, nil)
	in, err := d.table.Match(Key{Src: a, Dst: b}, d.now)
	if err != nil {
		d.t.Fatal(err)
	}
	if out, err = d.table.Match(Key{Src: b, Dst: a}, d.now); err != nil {
		d.t.Fatal(err)
	}
	return in, out
}

// speech is a payload that no other source or moment has.
func speech(source, i int) []byte {
	return binary.BigEndian.AppendUint64(nil, uint64(source)<<32|uint64(i))
}

// packet gives a stream a payload, as the pipeline does.
func (d *desk) packet(f *Flow, payload []byte) {
	d.seq++
	isNew := f.Stats.Packets == 0
	h := &rtp.Header{Seq: d.seq}
	f.Stats.Update(d.now, h, 172, 8000)
	d.w.Hear(f, payload, d.now)
	if isNew {
		d.w.Open(f, d.now)
	}
	f.Fingerprint.Add(h, payload, d.now)
}

// play goes on for so many packets of 20 ms. audio gives each stream its
// source.
func (d *desk) play(n int, from int, audio map[*Flow]int) {
	list := make([]*Flow, 0, len(audio))
	for f := range audio {
		list = append(list, f)
	}
	slices.SortFunc(list, func(a, b *Flow) int { return int(a.index) - int(b.index) })
	for i := range n {
		for _, f := range list {
			p := speech(audio[f], from+i)
			if audio[f] == 0 {
				p = speech(0, 0) // silence
			}
			d.packet(f, p)
		}
		d.now += int64(20 * time.Millisecond)
		d.w.Tick(d.now)
	}
	d.table.Each(func(f *Flow) {
		if f.Fingerprint.Active() && time.Duration(d.now-f.Stats.FirstAt) >= 3*time.Second {
			f.Fingerprint.Reported = true
		}
	})
}

func (d *desk) want(what string, sent ...string) {
	d.t.Helper()
	if !slices.Equal(d.sent, sent) {
		d.t.Errorf("%s: sent %q, want %q", what, d.sent, sent)
	}
	d.sent = nil
}

// The audio of a caller who waited goes on in a new leg.
//
// Requirements: 007/FR-011
func TestWindow(t *testing.T) {
	d := newDesk(t)
	waitsIn, waitsOut := d.call(1, "192.0.2.10:4000", "203.0.113.10:5000")
	otherIn, otherOut := d.call(2, "192.0.2.11:4000", "203.0.113.10:5010")
	audio := map[*Flow]int{waitsIn: 1, waitsOut: 2, otherIn: 3, otherOut: 4}
	d.play(200, 0, audio)
	if d.w.Looking() != 0 || len(d.held) != 0 {
		t.Fatalf("%d streams are looked at without a new one", d.w.Looking())
	}
	d.w.Sent, d.w.NoMatch = 0, 0

	agentIn, agentOut := d.call(3, "198.51.100.20:4000", "203.0.113.10:5020")
	audio[agentOut], audio[agentIn], audio[waitsOut] = 1, 5, 5
	d.play(25, 200, audio)
	if d.w.Looking() != 4 || len(d.held) != 4 {
		t.Errorf("%d streams looked at, %d places", d.w.Looking(), len(d.held))
	}
	d.want("before the window ends")
	d.play(30, 225, audio)
	// Each stream of the agent leg finds the other side of its audio. The
	// first packet of a stream is what opens its window, and the second one
	// waits 50 ms for the next look at the table.
	d.want("a window", "192.0.2.10:4000 49 at 980", "203.0.113.10:5000 47 at 940")
	if d.w.Looking() != 0 || len(d.held) != 0 || d.w.Sent != 2 || d.w.NoMatch != 2 || d.w.NotLookedAt != 0 {
		t.Errorf("%d looked at, %d places, sent %d, no match %d, not looked at %d", d.w.Looking(), len(d.held), d.w.Sent, d.w.NoMatch, d.w.NotLookedAt)
	}
	// The halves know each other: when both live, others go first.
	if d.table.Get(waitsIn.partner) != agentOut || d.table.Get(agentIn.partner) != waitsOut || otherIn.partner != (Ref{}) {
		t.Error("the halves are not known")
	}
	d.w.Max = 2
	_, lateOut := d.call(4, "198.51.100.21:4000", "203.0.113.10:5030")
	audio[lateOut] = 3
	d.play(60, 260, audio)
	d.want("with few places", "203.0.113.10:5010 49 at 980")
	if lateOut.Fingerprint.NotLookedAt != 0 {
		t.Errorf("%d not looked at", lateOut.Fingerprint.NotLookedAt)
	}
	// After a transfer the other half is gone and the stream is looked at
	// again as any other.
	d.table.CloseDialog(agentIn.Dialog, func(f *Flow) { d.w.End(f, d.now) })
	delete(audio, agentIn)
	delete(audio, agentOut)
	_, moved := d.call(5, "198.51.100.22:4000", "203.0.113.10:5040")
	audio[moved] = 1
	d.w.Max = 1
	d.play(60, 320, audio)
	d.want("after a transfer", "203.0.113.10:5000 49 at 980")
}

// Requirements: 007/FR-011, 007/FR-016
func TestWindowTakesTurns(t *testing.T) {
	d := newDesk(t)
	d.w.Max = 3
	audio := map[*Flow]int{}
	for i := range 7 {
		in, _ := d.call(10+i, fmt.Sprintf("192.0.2.%d:4000", 10+i), fmt.Sprintf("203.0.113.10:%d", 5000+2*i))
		audio[in] = 1 + i
	}
	d.play(200, 0, audio)
	seen := map[string]int{}
	for i := range 7 {
		_, out := d.call(30+i, fmt.Sprintf("198.51.100.%d:4000", 10+i), fmt.Sprintf("203.0.113.10:%d", 6000+2*i))
		audio[out] = 100 + i
		d.play(10, 200, audio)
		if len(d.held) != 3 || out.Fingerprint.NotLookedAt != 4 {
			t.Fatalf("%d places, %d left out", len(d.held), out.Fingerprint.NotLookedAt)
		}
		for _, k := range d.held {
			seen[k.Src.Addr().String()]++
		}
		d.play(100, 210, audio)
		delete(audio, out)
	}
	for a, n := range seen {
		if n != 3 {
			t.Errorf("%s was looked at %d times", a, n)
		}
	}
	if len(seen) != 7 {
		t.Errorf("only %d were looked at", len(seen))
	}
	if d.w.NotLookedAt != 28 {
		t.Errorf("%d counted", d.w.NotLookedAt)
	}
	// Capture and live listening left no place: nothing breaks.
	d.places = 0
	_, out := d.call(50, "198.51.100.50:4000", "203.0.113.10:7000")
	audio[out] = 3
	d.play(60, 400, audio)
	d.want("without places")
	if out.Fingerprint.NotLookedAt != 7 {
		t.Errorf("%d left out", out.Fingerprint.NotLookedAt)
	}
}

// Requirements: 007/FR-011
func TestWindowsAreShared(t *testing.T) {
	d := newDesk(t)
	in, _ := d.call(1, "192.0.2.10:4000", "203.0.113.10:5000")
	audio := map[*Flow]int{in: 1}
	d.play(200, 0, audio)
	_, one := d.call(2, "198.51.100.20:4000", "203.0.113.10:5010")
	audio[one] = 7
	d.play(30, 200, audio) // 600 ms
	_, two := d.call(3, "198.51.100.21:4000", "203.0.113.10:5020")
	audio[two] = 1
	d.play(30, 230, audio) // the first one is over, not the second one
	d.want("the first one")
	if len(d.held) != 1 {
		t.Errorf("%d places", len(d.held))
	}
	d.play(30, 260, audio)
	d.want("the second one", "203.0.113.10:5000 50 at 1000")
	// Who answers in silence is waited for, 3 seconds at most.
	_, quiet := d.call(4, "198.51.100.22:4000", "203.0.113.10:5030")
	audio[quiet] = 0
	d.play(100, 300, audio)
	if len(d.held) != 1 {
		t.Errorf("%d places in silence", len(d.held))
	}
	audio[quiet] = 1
	d.play(15, 400, audio)
	d.play(40, 415, audio)
	if len(d.sent) != 1 {
		t.Errorf("after silence: %q", d.sent)
	}
	d.sent = nil
	_, mute := d.call(5, "198.51.100.23:4000", "203.0.113.10:5040")
	audio[mute] = 0
	d.play(149, 500, audio)
	if len(d.held) != 1 {
		t.Errorf("%d places before 3 s", len(d.held))
	}
	d.play(2, 649, audio)
	if len(d.held) != 0 {
		t.Errorf("%d places after 3 s", len(d.held))
	}
	d.want("silence")
}

// Requirements: 007/FR-011
func TestWindowLeavesOut(t *testing.T) {
	d := newDesk(t)
	in, _ := d.call(1, "192.0.2.10:4000", "203.0.113.10:5000")
	audio := map[*Flow]int{in: 1}
	d.play(200, 0, audio)
	try := func(name string, want int, phone, server string, change func(f *Flow)) {
		t.Helper()
		_, f := d.call(int(d.now/int64(time.Millisecond)), phone, server)
		own := f.Dialog
		change(f)
		audio[f] = 1
		d.play(10, 200, audio)
		if len(d.held) != want {
			t.Errorf("%s: %d places, want %d", name, len(d.held), want)
		}
		d.play(100, 210, audio)
		d.sent = nil
		f.Dialog = own
		d.table.CloseDialog(own, func(f *Flow) { d.w.End(f, d.now) })
		delete(audio, f)
	}
	none := func(*Flow) {}
	try("through the host", 1, "198.51.100.20:4000", "203.0.113.10:6000", none)
	try("another host", 0, "198.51.100.20:4000", "203.0.113.11:6000", none)
	d.w.Own = map[netip.Addr]struct{}{netip.MustParseAddr("203.0.113.10"): {}, netip.MustParseAddr("203.0.113.11"): {}}
	try("another address of the node", 1, "198.51.100.20:4000", "203.0.113.11:6000", none)
	try("the same call", 0, "198.51.100.20:4000", "203.0.113.10:6000", func(f *Flow) { f.Dialog = in.Dialog })
	try("encrypted", 0, "198.51.100.20:4000", "203.0.113.10:6000", func(f *Flow) { f.Encrypted = true })
	in.Encrypted = true
	try("the other one encrypted", 0, "198.51.100.20:4000", "203.0.113.10:6000", none)
	in.Encrypted = false
	delete(audio, in)
	d.play(101, 0, audio)
	try("without packets", 0, "198.51.100.20:4000", "203.0.113.10:6000", none)
	audio[in] = 1
	d.w.Max = 0
	try("off", 0, "198.51.100.20:4000", "203.0.113.10:6000", none)
	d.w.Max = 64

	// A stream that ends while it is looked at gives its place back, and one
	// that ends early is compared with what it had.
	_, f := d.call(900, "198.51.100.30:4000", "203.0.113.10:6100")
	audio[f] = 1
	d.play(20, 0, audio)
	d.table.CloseDialog(f.Dialog, func(f *Flow) { d.w.End(f, d.now) })
	if len(d.sent) != 1 || len(d.held) != 0 || d.w.Looking() != 0 {
		t.Errorf("an early end: %q, %d places", d.sent, len(d.held))
	}
	delete(audio, f)
	d.sent = nil
	_, f = d.call(901, "198.51.100.31:4000", "203.0.113.10:6200")
	audio[f] = 1
	d.play(20, 20, audio)
	d.table.CloseDialog(in.Dialog, func(f *Flow) { d.w.End(f, d.now) })
	delete(audio, in)
	if len(d.held) != 0 {
		t.Errorf("%d places of a stream that ended", len(d.held))
	}
	d.play(60, 40, audio)
	d.want("the other one ended")
	if d.w.Looking() != 0 {
		t.Errorf("%d looked at", d.w.Looking())
	}
}

// Two streams that start together are compared by their fingerprints, and
// what several streams have is nobody's other half.
//
// Requirements: 007/FR-011
func TestHalvesThatStartTogether(t *testing.T) {
	d := newDesk(t)
	in, _ := d.call(1, "192.0.2.10:4000", "203.0.113.10:5000")
	_, out := d.call(2, "198.51.100.20:4000", "203.0.113.10:5010")
	audio := map[*Flow]int{in: 1, out: 1}
	d.play(60, 0, audio)
	if d.table.Get(in.partner) != out || d.table.Get(out.partner) != in {
		t.Error("the halves are not known")
	}
	var many []*Flow
	for i := range 4 {
		_, f := d.call(10+i, fmt.Sprintf("192.0.2.%d:4000", 20+i), fmt.Sprintf("203.0.113.10:%d", 5100+2*i))
		many = append(many, f)
		audio[f] = 9
	}
	hears, _ := d.call(20, "198.51.100.30:4000", "203.0.113.10:5200")
	audio[hears] = 9
	d.play(60, 60, audio)
	for _, f := range many[2:] {
		if d.table.Get(f.partner) != nil {
			t.Error("a recording has another half")
		}
	}
}

// Requirements: 007/FR-029
func TestWindowDoesNotAllocateByPacket(t *testing.T) {
	d := newDesk(t)
	in, _ := d.call(1, "192.0.2.10:4000", "203.0.113.10:5000")
	audio := map[*Flow]int{in: 1}
	d.play(200, 0, audio)
	_, out := d.call(2, "198.51.100.20:4000", "203.0.113.10:5010")
	d.packet(out, speech(1, 1))
	if d.w.Looking() != 1 {
		t.Fatal("not looked at")
	}
	b := speech(5, 5)
	if n := testing.AllocsPerRun(1000, func() {
		b[0]++
		d.w.Hear(in, b, d.now)
		d.w.Tick(d.now)
	}); n != 0 {
		t.Errorf("%v allocations by packet", n)
	}
}

// BenchmarkWindow is one new stream among many in progress, from its first
// packet to the comparison.
func BenchmarkWindow(b *testing.B) {
	for _, n := range []int{400, 20000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			table := NewTable(n+10, 10)
			w := NewWindow(table)
			w.Max = 64
			w.Look = func(Key, Ref, int64) bool { return true }
			w.Stop = func(Key, Ref) {}
			w.Send = func(*Flow, []uint64, int64) {}
			now := int64(time.Hour)
			add := func(i int, phone netip.AddrPort) *Flow {
				server := netip.AddrPortFrom(netip.MustParseAddr("203.0.113.10"), uint16(i))
				table.Expect(newDialog(uint32(i), phone, server, true), now, nil)
				f, err := table.Match(Key{Src: phone, Dst: server}, now)
				if err != nil {
					b.Fatal(err)
				}
				return f
			}
			flows := make([]*Flow, n)
			for i := range flows {
				flows[i] = add(i+1, netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(i)}), uint16(i+1)))
				flows[i].Fingerprint.Reported = true
			}
			phone := ap("198.51.100.20:4000")
			payload := make([]byte, 160)
			for b.Loop() {
				server := ap("203.0.113.10:65000")
				table.Expect(newDialog(65000, phone, server, true), now, nil)
				f, err := table.Match(Key{Src: server, Dst: phone}, now)
				if err != nil {
					b.Fatal(err)
				}
				for _, g := range flows {
					g.Stats.LastAt = now
				}
				w.Open(f, now)
				for i := range 50 {
					binary.BigEndian.PutUint64(payload, uint64(i))
					for _, s := range w.slots {
						if s.flow != nil {
							w.Hear(s.flow, payload, now)
						}
					}
					f.Fingerprint.Add(&rtp.Header{}, payload, now)
				}
				now += int64(2 * time.Second)
				w.Tick(now)
				table.CloseDialog(f.Dialog, func(f *Flow) { w.End(f, now) })
			}
		})
	}
}
