// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import (
	"cmp"
	"net/netip"
	"slices"
	"time"
)

// Limits of the window of a new stream (007 R-05).
const (
	// MaxInProgress is the largest number of streams that are looked at.
	MaxInProgress = 96

	windowLength = time.Second
	windowMax    = 3 * time.Second // while the new stream has no complete fingerprint
	// scanEvery joins the streams that start together, as the changes of the
	// kernel filter are joined.
	scanEvery = 50 * time.Millisecond
	// scanFlow makes them wait more in a large table: 150 ms with 20,000
	// streams, so that looking for candidates stays a small part of the work.
	scanFlow = 5 * time.Microsecond
	// headStart is how much earlier a stream has to have begun for its own
	// fingerprint not to be enough.
	headStart   = 100 * time.Millisecond
	idleStream  = 2 * time.Second
	ringSize    = 192 // payloads: 3.8 s of 20 ms
	sendAtLeast = 4   // equal payloads for a list to be sent
	sameAtLeast = 8   // and for two streams to be taken for the same audio
	freshFor    = 5 * time.Second
)

// Window looks at streams in progress while a new one starts, because the
// audio of a caller who waited can go on in the new one (007 FR-011). It
// belongs to the goroutine of the table.
type Window struct {
	Max int                     // streams at a time; 0 turns it off
	Own map[netip.Addr]struct{} // the addresses of this node: one host

	// Look asks for the whole packets of a stream until a moment, and tells
	// whether there is a place. Stop gives the place back.
	Look func(k Key, r Ref, until int64) bool
	Stop func(k Key, r Ref)
	// Send receives the payloads of a stream in progress that look like
	// those of a new one, and when the first one was seen.
	Send func(f *Flow, hashes []uint64, first int64)

	// Streams that were compared with a new one, or could not be.
	Sent, NoMatch, NotLookedAt uint64

	t       *Table
	slots   []*slot
	used    int
	news    []arrival
	scanned int64
	waiting bool // for a scan
	turn    uint64
	cands   []candidate
	out     [MaxFingerprint]uint64

	// The payloads of the last new streams, to know which ones are already
	// two halves of the same audio.
	fresh, old map[uint64]mark
	rotated    int64
}

// slot is a stream in progress that is looked at.
type slot struct {
	flow   *Flow
	ref    Ref
	key    Key
	users  int
	hashes [ringSize]uint64
	at     [ringSize]int64
	n      int // payloads so far
}

// arrival is a new stream.
type arrival struct {
	ref     Ref
	at      int64
	scanned bool
	n       int
	looks   [MaxInProgress]uint8 // slots
}

type candidate struct {
	flow   *Flow
	paired bool // its audio is known to go on in a stream that is alive
	other  bool // through a host that is not this node
}

type mark struct {
	ref  Ref
	many bool // several streams had this payload
}

// NewWindow returns the window of a table, turned off.
func NewWindow(t *Table) *Window {
	return &Window{t: t, fresh: map[uint64]mark{}, old: map[uint64]mark{}}
}

// Looking returns how many streams in progress are looked at.
func (w *Window) Looking() int { return w.used }

// Open starts the window of a stream whose first packet arrived.
func (w *Window) Open(f *Flow, at int64) {
	if w.Max <= 0 || f.Encrypted {
		return
	}
	w.news = append(w.news, arrival{ref: f.Ref(), at: at})
	w.waiting = true
	w.Tick(at)
}

// Tick does what is due. It costs nothing without new streams.
func (w *Window) Tick(now int64) {
	if len(w.news) == 0 {
		return
	}
	if w.waiting && time.Duration(now-w.scanned) >= scanEvery+time.Duration(w.t.Len())*scanFlow {
		w.scanned, w.waiting = now, false
		w.scan(now)
	}
	keep := w.news[:0]
	for i := range w.news {
		a := &w.news[i]
		f := w.t.Get(a.ref)
		open := time.Duration(now - a.at)
		if f != nil && (open < windowLength || f.Fingerprint.Active() && open < windowMax) {
			keep = append(keep, *a)
			continue
		}
		w.close(a, f, now)
	}
	clear(w.news[len(keep):])
	w.news = keep
}

// End closes the window of a stream that ends, and forgets the stream.
func (w *Window) End(f *Flow, now int64) {
	for i := range w.news {
		if a := &w.news[i]; a.ref == f.Ref() {
			w.close(a, f, now)
			w.news = slices.Delete(w.news, i, i+1)
			break
		}
	}
	if s := f.look; s != nil {
		f.look, s.flow = nil, nil
		w.Stop(s.key, s.ref)
	}
}

// Hear takes a payload of a stream that is looked at.
func (w *Window) Hear(f *Flow, payload []byte, at int64) {
	s := f.look
	if s == nil || len(payload) == 0 {
		return
	}
	h := FNV1a64(payload)
	if s.n > 0 && s.hashes[(s.n-1)%ringSize] == h {
		return // silence, or as good as it
	}
	s.hashes[s.n%ringSize], s.at[s.n%ringSize] = h, at
	s.n++
}

func (w *Window) one(a, b netip.Addr) (same, own bool) {
	_, x := w.Own[a]
	if a == b {
		return true, x
	}
	if !x {
		return false, false
	}
	_, y := w.Own[b]
	return y, y
}

// through tells whether what one stream brings to a host can be what the
// other takes from it.
func (w *Window) through(a, b *Flow) (same, own bool) {
	s1, o1 := w.one(a.Key.Dst.Addr(), b.Key.Src.Addr())
	s2, o2 := w.one(a.Key.Src.Addr(), b.Key.Dst.Addr())
	return s1 || s2, o1 || o2
}

// scan gives the new streams those in progress that can carry their audio.
func (w *Window) scan(now int64) {
	for i := range w.news {
		a := &w.news[i]
		if a.scanned {
			continue
		}
		a.scanned = true
		n := w.t.Get(a.ref)
		if n == nil {
			continue
		}
		free, single := min(w.Max, MaxInProgress)-w.used, 0
		w.cands = w.cands[:0]
		w.t.Each(func(g *Flow) {
			if g.Dialog == n.Dialog || g.Encrypted || time.Duration(now-g.Stats.LastAt) > idleStream {
				return
			}
			fp := &g.Fingerprint
			if fp.n == 0 && fp.Active() || fp.n > 0 && time.Duration(a.at-fp.FirstAt) < headStart {
				return // both start together: their fingerprints are enough
			}
			same, own := w.through(n, g)
			if !same {
				return
			}
			if g.look != nil {
				w.take(a, g, now)
				return
			}
			c := candidate{g, w.t.Get(g.partner) != nil, !own}
			if !c.paired {
				single++
			}
			w.keep(c, free)
		})
		left := single
		for _, c := range w.cands {
			if w.take(a, c.flow, now) && !c.paired {
				left--
			}
		}
		n.Fingerprint.NotLookedAt = uint32(left)
		w.NotLookedAt += uint64(left)
	}
	clear(w.cands)
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// before is the order in which streams get a place. They take turns: the one
// not looked at for longest goes first.
func (c candidate) before(o candidate) int {
	return cmp.Or(compareBool(c.paired, o.paired), compareBool(c.other, o.other), cmp.Compare(c.flow.turn, o.flow.turn))
}

// keep puts a candidate among the first ones, as many as there are places.
func (w *Window) keep(c candidate, places int) {
	n := len(w.cands)
	if n >= places && (n == 0 || c.before(w.cands[n-1]) >= 0) {
		return
	}
	i, _ := slices.BinarySearchFunc(w.cands, c, func(x, y candidate) int {
		if x.before(y) <= 0 {
			return -1 // equal ones stay in the order of the table
		}
		return 1
	})
	if n >= places {
		w.cands = w.cands[:n-1]
	}
	w.cands = slices.Insert(w.cands, i, c)
}

// take looks at a stream for a new one, or goes on doing it, and tells
// whether there was a place.
func (w *Window) take(a *arrival, f *Flow, now int64) bool {
	if a.n == len(a.looks) || !w.Look(f.Key, f.Ref(), now+int64(windowMax)) {
		return false
	}
	i := slices.IndexFunc(w.slots, func(s *slot) bool { return s == f.look })
	if f.look == nil {
		if i = slices.IndexFunc(w.slots, func(s *slot) bool { return s.users == 0 }); i < 0 {
			i = len(w.slots)
			w.slots = append(w.slots, &slot{})
		}
		s := w.slots[i]
		s.flow, s.ref, s.key, s.n = f, f.Ref(), f.Key, 0
		w.turn++
		f.look, f.turn = s, w.turn
		w.used++
	}
	w.slots[i].users++
	a.looks[a.n] = uint8(i)
	a.n++
	return true
}

func (w *Window) leave(s *slot) {
	if s.users--; s.users > 0 {
		return
	}
	w.used--
	if f := w.t.Get(s.ref); f != nil && f.look == s {
		f.look = nil
	}
	if s.flow != nil {
		s.flow = nil
		w.Stop(s.key, s.ref)
	}
}

// close compares a new stream, unless it is gone, with those that were looked
// at for it.
func (w *Window) close(a *arrival, f *Flow, now int64) {
	var seen [16]uint64 // which payloads the new stream can have
	if f != nil {
		for _, h := range f.Fingerprint.Hashes() {
			seen[h>>6&15] |= 1 << (h & 63)
		}
	}
	var half *Flow
	halves := 0
	for _, k := range a.looks[:a.n] {
		s := w.slots[k]
		if f != nil && s.flow != nil && w.t.Get(s.ref) == s.flow {
			equal, from := s.compare(f.Fingerprint.Hashes(), &seen)
			if equal >= sendAtLeast {
				w.Sent++
				w.send(s, from)
			} else {
				w.NoMatch++
			}
			if equal >= sameAtLeast {
				half = s.flow
				halves++
			}
		}
		w.leave(s)
	}
	if f == nil {
		return
	}
	if g, n := w.together(f, now); n > 0 {
		half, halves = g, halves+n
	}
	if halves == 1 { // several are a recording, and tell nothing
		half.partner, f.partner = f.Ref(), half.Ref()
	}
}

// compare counts the payloads of a new stream that a slot has, and says where
// the stretch that both share begins.
func (s *slot) compare(hashes []uint64, seen *[16]uint64) (equal, from int) {
	first := max(s.n-ringSize, 0)
	from = -1
	for i := first; i < s.n; i++ {
		h := s.hashes[i%ringSize]
		if seen[h>>6&15]&(1<<(h&63)) == 0 {
			continue
		}
		if j := slices.Index(hashes, h); j >= 0 {
			if equal++; from < 0 {
				from = max(i-j, first)
			}
		}
	}
	return equal, from
}

func (w *Window) send(s *slot, from int) {
	n := 0
	for i := from; i < s.n && n < len(w.out); i++ {
		w.out[n] = s.hashes[i%ringSize]
		n++
	}
	w.Send(s.flow, w.out[:n], s.at[from%ringSize])
}

// together returns the stream that started with f and has its audio, and how
// many there are.
func (w *Window) together(f *Flow, now int64) (*Flow, int) {
	if time.Duration(now-w.rotated) >= freshFor {
		w.old, w.fresh = w.fresh, w.old
		clear(w.fresh)
		w.rotated = now
	}
	var refs [4]Ref
	var equal [4]int
	n := 0
	for _, h := range f.Fingerprint.Hashes() {
		for _, m := range [2]map[uint64]mark{w.fresh, w.old} {
			k, ok := m[h]
			if !ok || k.many || k.ref == f.Ref() {
				continue
			}
			i := slices.Index(refs[:n], k.ref)
			if i < 0 {
				if n == len(refs) {
					continue
				}
				refs[n], i = k.ref, n
				n++
			}
			equal[i]++
		}
		k, ok := w.fresh[h]
		w.fresh[h] = mark{f.Ref(), ok && (k.many || k.ref != f.Ref())}
	}
	var half *Flow
	halves := 0
	for i := range n {
		g := w.t.Get(refs[i])
		if g == nil || equal[i] < sameAtLeast || g.Dialog == f.Dialog {
			continue
		}
		if same, _ := w.through(f, g); same {
			half = g
			halves++
		}
	}
	return half, halves
}
