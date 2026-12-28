// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/synth"
)

// labeled is the set of SC-003 as it was known when each leg answered and
// ended, and the true pairs.
func labeled(seed uint64) (news []Leg, pairs map[[2]ID]bool, legs int) {
	set := synth.NewLegSet(seed, 2000, t0, 100*time.Millisecond)
	ns := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.UnixNano()
	}
	id := func(i int) (out ID) {
		binary.BigEndian.PutUint32(out[12:], uint32(i+1))
		return out
	}
	for i := range set.Legs {
		s := &set.Legs[i]
		l := Leg{ID: id(i), CallID: fmt.Sprintf("s-%d", i), Day: 100, Caller: s.Caller, Callee: s.Callee, Src: s.Src, Dst: s.Dst, Start: ns(s.Start), Ringing: ns(s.Ringing), Answer: ns(s.Answer)}
		if s.MediaSrc.IsValid() {
			f := Flow{Src: s.MediaSrc, Dst: s.MediaDst}
			for _, p := range s.Pauses {
				f.Silences = append(f.Silences, Pause{Start: ns(p), Length: int64(time.Second)})
			}
			l.Flows = []Flow{f}
		}
		if l.Answer != 0 {
			news = append(news, l)
		}
		l.End, l.Closed = ns(s.End), true
		news = append(news, l)
	}
	at := func(l *Leg) int64 { return cmp.Or(l.End, l.Answer) }
	slices.SortStableFunc(news, func(a, b Leg) int { return cmp.Compare(at(&a), at(&b)) })
	pairs = map[[2]ID]bool{}
	for _, p := range set.Pairs {
		pairs[[2]ID{id(p[0]), id(p[1])}] = true
	}
	return news, pairs, len(set.Legs)
}

func similar(o *Options) { o.Settings.Off = nil }

// measure replays the set and counts the links at the end.
func measure(t *testing.T, seed uint64, s Similarity) (links, wrong, pairs int) {
	news, real, _ := labeled(seed)
	r := newRig(t, similar, func(o *Options) { o.Settings.Similarity = s })
	last := map[[2]ID]State{}
	for i := range news {
		l := news[i]
		now := time.Unix(0, cmp.Or(l.End, l.Answer))
		r.Handle(&l, now)
		r.Tick(now)
		for _, c := range r.Take() {
			if c.Kind == Found || c.Kind == Gone {
				last[[2]ID{c.Link.A.ID, c.Link.B.ID}] = c.Link.State
			}
		}
	}
	for k, state := range last {
		if state.Joins() {
			links++
			if !real[k] && !real[[2]ID{k[1], k[0]}] {
				wrong++
			}
		}
	}
	return links, wrong, len(real)
}

// Requirements: 007/FR-003
func TestSimilarityOverLabeledSet(t *testing.T) {
	// The five sets of R-10 are one with 10,000 pairs, in parts that fit.
	links, wrong, pairs := 0, 0, 0
	for seed := range uint64(5) {
		l, w, p := measure(t, seed+1, Defaults().Similarity)
		links, wrong, pairs = links+l, wrong+w, pairs+p
	}
	t.Logf("links %d, false %d (%.2f %%), found %.1f %% of %d pairs", links, wrong, 100*float64(wrong)/float64(links), 100*float64(links-wrong)/float64(pairs), pairs)
	if wrong*100 >= links {
		t.Errorf("%d of %d links join two calls", wrong, links)
	}
	if (links-wrong)*100 < 80*pairs {
		t.Errorf("only %d of %d pairs found", links-wrong, pairs)
	}
}

var nan = math.NaN()

// sides are the two legs of a call through a server, as they end.
func sides() (in, out *Leg) {
	in = &Leg{
		ID: leg(1), CallID: "in", Day: 100, Caller: "5550100001", Callee: "5550100002", Src: netip.MustParseAddrPort("198.51.100.1:5060"), Dst: addr(pbx, 5060),
		Start: sec(0), Ringing: sec(1.1), Answer: sec(5.1), End: sec(60),
	}
	out = &Leg{
		ID: leg(2), CallID: "out", Day: 100, Caller: "5550100001", Callee: "5550100002", Src: addr(pbx, 5060), Dst: netip.MustParseAddrPort("203.0.113.1:5060"),
		Start: sec(0.2), Ringing: sec(1), Answer: sec(5), End: sec(60.1),
	}
	return in, out
}

// Each signal is 1 up to its first limit and 0 from the second one, and
// absent when one of the legs does not have it.
//
// Requirements: 007/FR-003
func TestSignals(t *testing.T) {
	stream := func(from, to netip.AddrPort, pauses ...float64) Flow {
		f := Flow{Src: from, Dst: to}
		for _, p := range pauses {
			f.Silences = append(f.Silences, Pause{Start: sec(p), Length: 1e9})
		}
		return f
	}
	a, b := netip.MustParseAddrPort("198.51.100.1:4000"), netip.MustParseAddrPort("203.0.113.1:4000")
	media := func(p, q int, x, y []float64) func(in, out *Leg) {
		return func(in, out *Leg) {
			in.Flows, out.Flows = []Flow{stream(a, addr(pbx, p), x...)}, []Flow{stream(addr(pbx, q), b, y...)}
		}
	}
	for _, x := range []struct {
		name   string
		signal int
		change func(in, out *Leg)
		want   float64
	}{
		{"both numbers", SignalNumbers, func(_, _ *Leg) {}, 1},
		{"one of them", SignalNumbers, func(_, out *Leg) { out.Caller = "1" }, 0.5},
		{"no number", SignalNumbers, func(_, out *Leg) { out.Caller, out.Callee = "1", "2" }, 0},
		{"only one known", SignalNumbers, func(in, _ *Leg) { in.Caller = "" }, 1},
		{"none known", SignalNumbers, func(in, _ *Leg) { in.Caller, in.Callee = "", "" }, nan},
		{"half a second", SignalStart, func(_, out *Leg) { out.Start = sec(0.5) }, 1},
		{"in the middle", SignalStart, func(_, out *Leg) { out.Start = sec(2.75) }, 0.5},
		{"five seconds", SignalStart, func(_, out *Leg) { out.Start = sec(5) }, 0},
		{"a menu of two seconds", SignalStart, func(in, out *Leg) { in.Answer, out.Start = sec(0.1), sec(2.75) }, 0.5},
		{"a queue", SignalStart, func(in, out *Leg) { in.Answer, out.Start = sec(0.1), sec(6) }, nan},
		{"a queue, ringing", SignalRinging, func(in, out *Leg) { in.Answer, out.Start = sec(0.1), sec(6) }, nan},
		{"a queue, answer", SignalAnswer, func(in, out *Leg) { in.Answer, out.Start = sec(0.1), sec(6) }, nan},
		{"ringing", SignalRinging, func(_, out *Leg) { out.Ringing = sec(0.8) }, 1},
		{"ringing late", SignalRinging, func(_, out *Leg) { out.Ringing = sec(4.1) }, 0},
		{"ringing not seen", SignalRinging, func(_, out *Leg) { out.Ringing = 0 }, nan},
		{"answer", SignalAnswer, func(_, _ *Leg) {}, 1},
		{"answer late", SignalAnswer, func(_, out *Leg) { out.Answer = sec(8.1) }, 0},
		{"answer not seen", SignalAnswer, func(in, _ *Leg) { in.Answer = 0 }, nan},
		{"end", SignalEnd, func(_, out *Leg) { out.End = sec(60.3) }, 1},
		{"end apart", SignalEnd, func(_, out *Leg) { out.End = sec(63) }, 0},
		{"one goes on", SignalEnd, func(_, out *Leg) { out.End = 0 }, nan},
		{"ports close", SignalPorts, media(10000, 10010, nil, nil), 1},
		{"ports in the middle", SignalPorts, media(10505, 10000, nil, nil), 0.5},
		{"ports far", SignalPorts, media(10000, 11000, nil, nil), 0},
		{"no media", SignalPorts, func(_, _ *Leg) {}, nan},
		{"media of another host", SignalPorts, func(in, out *Leg) {
			media(10000, 10002, nil, nil)(in, out)
			out.Flows[0].Src = netip.MustParseAddrPort("203.0.113.99:10002")
		}, nan},
		{"the same pauses", SignalSilences, media(1, 2, []float64{10, 20}, []float64{10.1, 20.5}), 1},
		{"one of three", SignalSilences, media(1, 2, []float64{10, 20}, []float64{10.1, 30}), 1. / 3},
		{"none equal", SignalSilences, media(1, 2, []float64{10, 20}, []float64{12, 30}), 0},
		{"before the other list", SignalSilences, media(1, 2, []float64{2, 4, 10}, []float64{10}), 1},
		{"without pauses on one side", SignalSilences, media(1, 2, []float64{10, 20}, nil), nan},
	} {
		in, out := sides()
		x.change(in, out)
		r := newRig(t)
		all := r.signals(in, out)
		all[SignalPorts], all[SignalSilences] = r.media(in, out)
		got := all[x.signal]
		if math.IsNaN(got) != math.IsNaN(x.want) || math.Abs(got-x.want) > 0.001 {
			t.Errorf("%s: %v, want %v", x.name, got, x.want)
		}
	}
}

// What was not observed counts for nothing, and less than 60 % of the weight
// is not enough to say anything.
//
// Requirements: 007/FR-003
func TestScore(t *testing.T) {
	w := Defaults().Similarity.Weights
	for _, x := range []struct {
		signals [SignalCount]float64
		percent int
		enough  bool
	}{
		{[SignalCount]float64{1, 1, 1, 1, 1, 1, 1}, 99, true}, // a score is never a certainty
		{[SignalCount]float64{0.5, 1, 1, 1, 1, 1, 1}, 87, true},
		{[SignalCount]float64{1, 1, nan, nan, 1, nan, nan}, 99, true}, // 60 exactly
		{[SignalCount]float64{0.5, 1, nan, nan, 1, nan, nan}, 79, true},
		{[SignalCount]float64{1, 1, nan, 1, nan, nan, nan}, 0, false}, // 55
		{[SignalCount]float64{nan, nan, nan, nan, nan, nan, nan}, 0, false},
		{[SignalCount]float64{0, 0, 0, 0, 0, 0, 0}, 0, true},
	} {
		if s := w.Score(x.signals); s.Percent != x.percent || s.Enough != x.enough {
			t.Errorf("%v: %d %v, want %d %v", x.signals, s.Percent, s.Enough, x.percent, x.enough)
		}
	}
	if s := (&Weights{}).Score([SignalCount]float64{1, 1, 1, 1, 1, 1, 1}); s.Enough {
		t.Error("a score without weights")
	}
}

// Requirements: 007/FR-003, 007/FR-012, 007/FR-016
func TestSimilarity(t *testing.T) {
	in, out := sides()
	r := newRig(t)
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("off by default", r.joined(1, 2))
	if s := r.outcome(1, BySimilarity); s != "not_evaluated disabled" {
		t.Error(s)
	}

	in, out = sides()
	r = newRig(t, similar, func(o *Options) { o.Settings.Version = 7 })
	in.End, out.End = 0, 0
	r.tell(in)
	r.tell(out)
	r.want("when they answer", r.news(Found, Gone), "1-2 similarity 99%")
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("when they end", r.news(Found, Gone, Row), "automatic of A, days 100 100", "automatic of A, days 100 100", "automatic of B, days 100 100")
	links, _ := r.Links([]Ref{{ID: leg(1)}})
	ev := links[0].Evidence[0]
	if ev.Score != 99 || ev.NextBest != nil || ev.Version != 7 || len(ev.Signals) != SignalCount || ev.Signals[SignalEnd].Value == nil || ev.Signals[SignalPorts].Value != nil {
		t.Errorf("evidence %+v", ev)
	}
	if s := r.outcome(1, BySimilarity) + r.outcome(2, BySimilarity); s != "linkedlinked" {
		t.Error(s)
	}

	// Not enough is known of one of them.
	in, out = sides()
	r = newRig(t, similar)
	in.Ringing, in.Answer, in.Caller, in.Callee = 0, 0, "", ""
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("not enough", r.joined(1, 2))
	if s := r.outcome(2, BySimilarity); s != "not_evaluated not_enough_signals" {
		t.Error(s)
	}

	// Below the threshold there is nothing to say but that there is no link.
	in, out = sides()
	r = newRig(t, similar)
	out.Caller, out.Callee, out.Start = "1", "2", sec(4)
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("under the threshold", r.joined(1, 2))
	if s := r.outcome(2, BySimilarity); s != None {
		t.Error(s)
	}

	// Two legs that go into the server are not the two sides of a call.
	in, out = sides()
	r = newRig(t, similar)
	out.Src, out.Dst = netip.MustParseAddrPort("198.51.100.9:5060"), in.Dst
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("no continuity", r.joined(1, 2))
}

// Who waited in a queue is linked by the numbers, the end and the media.
//
// Requirements: 007/FR-003
func TestSimilarityAfterQueue(t *testing.T) {
	in, out := sides()
	r := newRig(t, similar)
	in.Answer, in.Ringing = sec(0.2), 0
	out.Start, out.Ringing, out.Answer = sec(45), sec(46), sec(50)
	pauses := []Pause{{Start: sec(52)}, {Start: sec(55)}}
	in.Flows = []Flow{{Src: netip.MustParseAddrPort("198.51.100.1:4000"), Dst: addr(pbx, 10000), Silences: pauses}}
	out.Flows = []Flow{{Src: addr(pbx, 10002), Dst: netip.MustParseAddrPort("203.0.113.1:4000"), Silences: pauses}}
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("after a queue", r.joined(1, 2), "1-2 similarity 99%")
}

// withdrawnFor is the reason of the last link that was taken back, of what
// news did not return yet.
func withdrawnFor(r *rig) Reason {
	for _, c := range slices.Backward(r.said) {
		if c.Kind == Gone {
			return c.Link.Evidence[0].Withdrawn
		}
	}
	return "not withdrawn"
}

// A link that was found while both legs went on does not hold when one of
// them ends long before the other, and the ports of their media are far apart.
//
// Requirements: 007/FR-003, 007/FR-016
func TestSimilarityThatDecreases(t *testing.T) {
	in, out := sides()
	r := newRig(t, similar)
	in.End, out.End = 0, 0
	r.tell(in)
	r.tell(out)
	r.want("while they go on", r.news(Found), "1-2 similarity 99%")
	in.Flows = []Flow{{Src: netip.MustParseAddrPort("198.51.100.1:4000"), Dst: addr(pbx, 10000)}}
	out.Flows = []Flow{{Src: addr(pbx, 40000), Dst: netip.MustParseAddrPort("203.0.113.1:4000")}}
	r.finish(in, 60)
	r.finish(out, 600)
	if s := withdrawnFor(r); s != LowerScore {
		t.Errorf("withdrawn for %q", s)
	}
	r.want("at the end", r.news(Gone), "1-2 similarity 99%")
}

// Requirements: 007/FR-005, 007/FR-016
func TestSimilarityMargin(t *testing.T) {
	third := func() *Leg { // as good as the one of the pair
		_, l := sides()
		l.ID, l.CallID, l.Dst = leg(3), "other", netip.MustParseAddrPort("203.0.113.9:5060")
		return l
	}
	in, out := sides()
	r := newRig(t, similar)
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("alone", r.news(Found), "1-2 similarity 99%")
	r.finish(third(), 60.2)
	if s := withdrawnFor(r); s != Ambiguous {
		t.Errorf("withdrawn for %q", s)
	}
	r.want("another one takes it back", r.news(Found, Gone), "1-2 similarity 99%")
	for n := 1; n <= 3; n++ {
		if s := r.outcome(n, BySimilarity); s != "not_evaluated ambiguous" {
			t.Errorf("leg %d: %s", n, s)
		}
	}

	// It is clearly further, and the evidence says how much.
	in, out = sides()
	r = newRig(t, similar)
	l := third()
	l.Caller, l.Start = "5550100009", sec(2)
	r.finish(l, 59.9)
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.want("beyond the margin", r.joined(1, 2, 3), "1-2 similarity 99%")
	l1, _ := r.Reviewed(leg(1), leg(2))
	if nb := l1.Evidence[0].NextBest; nb == nil || *nb < 75 || *nb > 88 {
		t.Errorf("next best %v", nb)
	}

	// A pair that a person rejected is not a candidate any more.
	in, out = sides()
	r = newRig(t, similar)
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.Review(leg(1), leg(2), Rejected, &Review{ByName: "one", At: t0})
	r.finish(third(), 60.2)
	r.want("the rejected one does not count", r.joined(1, 2, 3), "1-3 similarity 99%")
}

// Requirements: 007/FR-003, 007/FR-016
func TestSimilarityCandidates(t *testing.T) {
	for _, n := range []int{maxCandidates - 1, maxCandidates} {
		r := newRig(t, similar)
		for i := range n {
			_, l := sides()
			l.ID, l.CallID, l.Caller, l.Callee, l.Ringing, l.Start = leg(10+i), fmt.Sprint("n", i), "1", "2", 0, sec(-10)
			r.finish(l, 60)
		}
		in, out := sides()
		r.finish(out, 60.1)
		r.finish(in, 60)
		if n < maxCandidates {
			r.want("within the limit", r.joined(1, 2), "1-2 similarity 99%")
		} else if s := r.outcome(1, BySimilarity); s != "not_evaluated limit" {
			t.Errorf("with %d candidates: %s", n+1, s)
		}
	}
	r := newRig(t, similar)
	in, out := sides()
	r.finish(in, 60)
	r.finish(out, 60.1)
	r.clk.Advance(time.Hour)
	r.Tick(r.clk.Now())
	if len(r.moments) != 0 {
		t.Errorf("%d moments are left", len(r.moments))
	}
}
