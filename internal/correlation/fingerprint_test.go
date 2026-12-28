// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"
)

const (
	pbx   = "192.0.2.50"
	alice = "192.0.2.10"
	bob   = "198.51.100.20"
	carol = "198.51.100.30"
)

// audio are the hashes of a recording from a payload on.
func audio(recording, from, n int) (out []uint64) {
	for i := range n {
		out = append(out, uint64(recording)<<32|uint64(from+i))
	}
	return out
}

func addr(host string, port int) netip.AddrPort {
	return netip.AddrPortFrom(netip.MustParseAddr(host), uint16(port))
}

// talk is leg n between two hosts, with a stream in each direction.
func talk(n int, start float64, a, b string) *Leg {
	l := call(n, start)
	x, y := addr(a, 10000+2*n), addr(b, 20000+2*n)
	l.Nodes, l.Flows = []string{"node-a"}, []Flow{{Node: "node-a", Src: x, Dst: y, Codec: "PCMU"}, {Node: "node-a", Src: y, Dst: x, Codec: "PCMU"}}
	return l
}

// hears adds the fingerprint of the stream from the caller, or to it.
func (l *Leg) hears(back bool, second float64, hashes []uint64, change ...func(*Print)) *Leg {
	f := l.Flows[0]
	if back {
		f = l.Flows[1]
	}
	p := Print{Node: f.Node, Src: f.Src, Dst: f.Dst, Hashes: hashes, First: sec(second)}
	for _, c := range change {
		c(&p)
	}
	l.Prints = append(l.Prints, p)
	return l
}

func (r *rig) why(n int) string {
	for _, o := range r.Outcomes(leg(n)) {
		if o.Method == ByFingerprint {
			return o.Result + " " + string(o.Reason)
		}
	}
	return "?"
}

// Requirements: 007/FR-005, 007/FR-015
func TestFingerprintLinks(t *testing.T) {
	apart := func(h []uint64, lost ...int) (out []uint64) {
		for i, x := range h {
			if !slices.Contains(lost, i) {
				out = append(out, x)
			}
		}
		return out
	}
	shuffled := audio(1, 0, 20)
	shuffled[4], shuffled[5] = shuffled[5], shuffled[4]
	doubled := slices.Concat(audio(1, 0, 3), audio(1, 2, 3), audio(1, 4, 14))
	for _, x := range []struct {
		name    string
		in, out []uint64
		later   float64 // of the second leg
		want    string  // empty: no link
		counts  string
	}{
		{"equal", audio(1, 0, 20), audio(1, 0, 20), 0.03, "1-2 media_fingerprint 99%", "20/20 30ms"},
		{"shifted", audio(1, 0, 20), audio(1, 5, 20), 0, "1-2 media_fingerprint 99%", "15/15"},
		{"shifted back", audio(1, 6, 20), audio(1, 0, 20), 0, "1-2 media_fingerprint 99%", "14/14"},
		{"loss", audio(1, 0, 20), apart(audio(1, 0, 24), 3, 9, 10, 15), 0, "1-2 media_fingerprint 80%", "16/20 0ms"},
		{"a jitter buffer changed the order", audio(1, 0, 20), shuffled, 0, "1-2 media_fingerprint 95%", "19/20 0ms"},
		{"repeated payloads", audio(1, 0, 20), doubled, 0, "1-2 media_fingerprint 99%", "18/18 0ms"},
		{"eight", audio(1, 0, 8), audio(1, 0, 20), 0, "1-2 media_fingerprint 99%", "8/8 0ms"},
		{"seven", audio(1, 0, 7), audio(1, 0, 20), 0, "", ""},
		{"60 %", audio(1, 0, 20), slices.Concat(audio(1, 0, 6), audio(2, 0, 8), audio(1, 14, 6)), 0, "1-2 media_fingerprint 60%", "12/20 0ms"},
		{"less than 60 %", audio(1, 0, 20), slices.Concat(audio(1, 0, 6), audio(2, 0, 9), audio(1, 15, 5)), 0, "", ""},
		{"within 5 s", audio(1, 0, 20), audio(1, 0, 20), 5, "1-2 media_fingerprint 99%", "20/20 5000ms"},
		{"later", audio(1, 0, 20), audio(1, 0, 20), 5.001, "", ""},
		{"other audio", audio(1, 0, 20), audio(2, 0, 20), 0, "", ""},
	} {
		for _, reversed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, reversed %t", x.name, reversed), func(t *testing.T) {
				r := newRig(t)
				one, two := talk(1, 0, alice, pbx).hears(false, 1, x.in), talk(2, 0.1, pbx, bob).hears(false, 1+x.later, x.out)
				if reversed {
					one, two = two, one
				}
				r.tell(one)
				r.tell(two)
				var want []string
				if x.want != "" {
					want = []string{x.want}
				}
				r.want("links", r.joined(1, 2), want...)
				links, _ := r.Links([]Ref{{ID: leg(1)}})
				if x.counts == "" || len(links) != 1 {
					return
				}
				e := links[0].Evidence[0]
				got := fmt.Sprintf("%d/%d", e.Equal, e.Compared)
				if e.DelayMS != nil {
					got += fmt.Sprintf(" %dms", *e.DelayMS)
				}
				if got != x.counts || e.Host != pbx || !slices.Equal(e.Nodes, []string{"node-a", "node-a"}) || e.InProgress {
					t.Errorf("%s: %+v", got, e)
				}
			})
		}
	}
}

// Requirements: 007/FR-015
func TestFingerprintHosts(t *testing.T) {
	inner := "203.0.113.50"
	pair := func() (*Leg, *Leg) {
		return talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)), talk(2, 0, inner, bob).hears(false, 1, audio(1, 0, 20))
	}
	r := newRig(t)
	one, two := pair()
	r.tell(one)
	r.tell(two)
	r.want("two hosts", r.joined(1, 2))

	r = newRig(t)
	r.SetNode("node-b", []netip.Addr{netip.MustParseAddr(pbx), netip.MustParseAddr(inner)})
	one, two = pair()
	r.tell(one)
	r.tell(two)
	r.want("two addresses of a node", r.joined(1, 2), "1-2 media_fingerprint 99%")
	if l, _ := r.Links([]Ref{{ID: leg(1)}}); l[0].Evidence[0].Host != "node-b" {
		t.Errorf("host %q", l[0].Evidence[0].Host)
	}
	r.SetNode("node-b", nil)

	r = newRig(t, func(o *Options) {
		o.Settings.Hosts = []Host{{Name: "pbx", Addresses: []netip.Addr{netip.MustParseAddr(pbx), netip.MustParseAddr(inner)}}}
	})
	one, two = pair()
	r.tell(one)
	r.tell(two)
	r.want("a defined host", r.joined(1, 2), "1-2 media_fingerprint 99%")
	if l, _ := r.Links([]Ref{{ID: leg(1)}}); l[0].Evidence[0].Host != "pbx" {
		t.Errorf("host %q", l[0].Evidence[0].Host)
	}

	// Both receive the same audio: nothing goes from one to the other.
	r = newRig(t)
	r.tell(talk(1, 0, alice, pbx).hears(true, 1, audio(1, 0, 20)))
	r.tell(talk(2, 0, bob, pbx).hears(true, 1, audio(1, 0, 20)))
	r.want("the same music", r.joined(1, 2))

	// The same Call-ID is one call.
	r = newRig(t)
	one, two = talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)), talk(2, 0, pbx, bob).hears(false, 1, audio(1, 0, 20))
	two.CallID = one.CallID
	r.tell(one)
	r.tell(two)
	r.want("one Call-ID", r.joined(1, 2))
}

// Requirements: 007/FR-005, 007/FR-016
func TestSharedRecording(t *testing.T) {
	// Two calls bring the same announcement to the PBX, which sends each on.
	legs := func() []*Leg {
		return []*Leg{
			talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)), talk(2, 0, pbx, bob).hears(false, 1.02, audio(1, 0, 20)),
			talk(3, 0, carol, pbx).hears(false, 1.5, audio(1, 0, 20)), talk(4, 0, pbx, bob).hears(false, 1.52, audio(1, 0, 20)),
		}
	}
	for _, order := range [][]int{{0, 1, 2, 3}, {3, 2, 1, 0}, {0, 2, 1, 3}} {
		r := newRig(t)
		list := legs()
		for _, i := range order {
			r.tell(list[i])
		}
		r.want("shared", r.joined(1, 2, 3, 4))
		for n := 1; n <= 4; n++ {
			if got := r.why(n); got != "not_evaluated ambiguous" {
				t.Errorf("order %v, leg %d: %s", order, n, got)
			}
		}
	}

	// Another method that knows which legs go together settles it.
	r := newRig(t)
	list := legs()
	for i, l := range list {
		l.Invites[0].Raw = invite(l.CallID, fmt.Sprintf("X-CID: %d", i/2))
		r.tell(l)
	}
	r.want("with an identifier", r.joined(1, 2, 3, 4), "1-2 header media_fingerprint", "3-4 header")

	// The candidate that is clearly better is linked.
	r = newRig(t)
	r.tell(talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)))
	r.tell(talk(2, 0, pbx, bob).hears(false, 1, audio(1, 0, 20)))
	r.tell(talk(3, 0, pbx, carol).hears(false, 1, slices.Concat(audio(1, 0, 14), audio(2, 0, 6))))
	r.want("a clear best one", r.joined(1, 2, 3), "1-2 media_fingerprint 99%")

	// A stream that goes on to two legs of one call belongs to both.
	r = newRig(t)
	two, three := talk(2, 0, pbx, bob).hears(false, 1, audio(1, 0, 20)), talk(3, 0, pbx, carol).hears(false, 1, audio(1, 0, 20))
	two.Invites[0].Raw, three.Invites[0].Raw = invite(two.CallID, "X-CID: 7"), invite(three.CallID, "X-CID: 7")
	r.tell(two)
	r.tell(three)
	r.tell(talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)))
	r.want("two legs of one call", r.joined(1, 2, 3), "1-2 media_fingerprint 99%", "1-3 media_fingerprint 99%", "2-3 header")
}

// Requirements: 007/FR-011, 007/FR-016
func TestFingerprintInProgress(t *testing.T) {
	r := newRig(t)
	waiting := talk(1, 0, alice, pbx)
	r.tell(waiting)
	r.clk.Advance(10 * time.Minute)
	late := func(p *Print) { p.InProgress = true }
	waiting.hears(true, 600, audio(1, 30, 40), late)
	r.tell(waiting)
	r.tell(talk(2, 600, pbx, bob).hears(true, 600.1, audio(1, 40, 20)))
	r.want("a call that waited", r.joined(1, 2), "1-2 media_fingerprint 99%")
	if l, _ := r.Links([]Ref{{ID: leg(1)}}); !l[0].Evidence[0].InProgress || l[0].Evidence[0].DelayMS != nil {
		t.Errorf("%+v", l[0].Evidence[0])
	}
	// Two streams that had started are not news of each other.
	r = newRig(t)
	r.tell(talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20), late))
	r.tell(talk(2, 0, pbx, bob).hears(false, 1, audio(1, 0, 20), late))
	r.want("both in progress", r.joined(1, 2))
}

// Requirements: 007/FR-016
func TestFingerprintReasons(t *testing.T) {
	silent := make([]uint64, 20)
	with := func(l *Leg, f func(*Flow)) *Leg {
		for i := range l.Flows {
			f(&l.Flows[i])
		}
		return l
	}
	for name, x := range map[string]struct {
		legs []*Leg
		want string
	}{
		"no media":     {[]*Leg{call(1, 0)}, "not_evaluated no_media"},
		"encrypted":    {[]*Leg{with(talk(1, 0, alice, pbx), func(f *Flow) { f.Encrypted = true }).hears(false, 1, audio(1, 0, 20))}, "not_evaluated encrypted"},
		"silence":      {[]*Leg{talk(1, 0, alice, pbx).hears(false, 1, silent).hears(true, 1, silent)}, "not_evaluated silence"},
		"alone":        {[]*Leg{talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20))}, "not_evaluated no_common_node"},
		"no hashes":    {[]*Leg{talk(1, 0, alice, pbx), talk(2, 0, pbx, bob)}, "not_evaluated no_common_node"},
		"left out":     {[]*Leg{talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20), func(p *Print) { p.NotLookedAt = 3 })}, "not_evaluated limit"},
		"other codec":  {[]*Leg{talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)), with(talk(2, 0, pbx, bob), func(f *Flow) { f.Codec = "OPUS" })}, "not_evaluated transcoded"},
		"other side":   {[]*Leg{talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)), with(talk(2, 0, pbx, bob), func(f *Flow) { f.Encrypted = true })}, "not_evaluated encrypted"},
		"compared":     {[]*Leg{talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)), talk(2, 0, pbx, bob).hears(false, 1, audio(2, 0, 20))}, "none "},
		"at that time": {[]*Leg{talk(1, 100, alice, pbx).hears(false, 101, audio(1, 0, 20)), {ID: leg(2), CallID: "b", Start: sec(0), End: sec(50), Flows: talk(2, 0, pbx, bob).Flows}}, "not_evaluated no_common_node"},
		"a clock": {[]*Leg{
			talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)),
			talk(2, 0, pbx, bob).hears(false, 60, audio(1, 0, 20), func(p *Print) { p.Node, p.Uncorrected = "node-b", true }),
		}, "not_evaluated clock"},
	} {
		r := newRig(t)
		for _, l := range slices.Backward(x.legs) {
			c := *l
			r.Handle(&c, t0.Add(2*time.Second))
		}
		if got := r.why(1); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
		r.want(name, r.joined(1, 2))
	}
	r := newRig(t, func(o *Options) { o.Settings.Off[ByFingerprint] = true })
	r.tell(talk(1, 0, alice, pbx).hears(false, 1, audio(1, 0, 20)))
	r.tell(talk(2, 0, pbx, bob).hears(false, 1, audio(1, 0, 20)))
	r.want("off", r.joined(1, 2))
	if got := r.why(1); got != "not_evaluated disabled" {
		t.Error(got)
	}
}

// Hashes wait 10 seconds, and leave with their leg or for lack of memory.
//
// Requirements: 007/FR-030
func TestFingerprintMemory(t *testing.T) {
	r := newRig(t)
	r.tell(talk(1, 0, alice, pbx).hears(false, 0, audio(1, 0, 20)))
	if len(r.prints.byHash) != 20 || r.prints.bytes == 0 {
		t.Fatalf("%d hashes, %d bytes", len(r.prints.byHash), r.prints.bytes)
	}
	r.clk.Advance(hashLife)
	r.Tick(r.clk.Now())
	if len(r.prints.byHash) != 0 || r.prints.bytes != 0 || len(r.prints.queue) != 0 {
		t.Errorf("after 10 s: %d hashes, %d bytes", len(r.prints.byHash), r.prints.bytes)
	}
	l := talk(2, 20, alice, pbx).hears(false, 20, audio(1, 0, 20))
	r.tell(l)
	l.Prints, l.Closed, l.Discarded = nil, true, true
	r.tell(l)
	if len(r.prints.byHash) != 0 || r.prints.bytes != 0 || len(r.hosts.legs) != 2 {
		t.Errorf("a discarded leg leaves %d hashes, %d bytes, %d addresses", len(r.prints.byHash), r.prints.bytes, len(r.hosts.legs))
	}

	r = newRig(t, func(o *Options) { o.MaxBytes = 20_000 })
	for n := range 40 {
		r.tell(talk(n+1, float64(n)/100, alice, pbx).hears(false, 1, audio(n+1, 0, 20)))
	}
	if r.counts["collector_correlation_dropped_total hashes"] == 0 || len(r.legs) != 40 {
		t.Errorf("%v, %d legs", r.counts, len(r.legs))
	}
	if !slices.ContainsFunc(r.said, func(c Change) bool { return c.Kind == Memory }) {
		t.Error("nobody is told")
	}

	// A payload that every call has does not grow without end.
	r = newRig(t)
	for n := range 200 {
		r.tell(talk(n+1, float64(n)/1000, alice, pbx).hears(false, 1, audio(1, 0, 20)))
	}
	if n := len(r.prints.byHash[audio(1, 0, 1)[0]]); n != maxSame {
		t.Errorf("%d fingerprints for one payload", n)
	}
}

func BenchmarkFingerprint(b *testing.B) {
	e := NewEngine(Options{Settings: Defaults(), Window: 5 * time.Minute, MaxBytes: 64 << 20})
	now := t0
	for i := 0; b.Loop(); i++ {
		now = now.Add(10 * time.Millisecond)
		n := i % 60000
		one, two := talk(n, 0, alice, pbx).hears(false, 0, audio(i, 0, 20)), talk(n+1, 0, pbx, bob).hears(false, 0, audio(i, 3, 20))
		one.Invites, two.Invites = nil, nil
		one.Prints[0].First, two.Prints[0].First = now.UnixNano(), now.UnixNano()
		e.Handle(one, now)
		e.Handle(two, now)
		e.Take()
	}
}
