// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"math"
	"net/netip"
	"slices"
	"time"
)

const (
	// maxCandidates bounds the legs that one is compared with (R-10).
	maxCandidates = 1024
	// near is how far apart two legs can answer or end and be compared.
	near = 3 * time.Second
	// enough is the part of the weight that must have been observed.
	enough = 60
	// waited: beyond it the start says nothing when the first leg was
	// answered before, such as in a queue.
	waited = 5 * time.Second
	// maxPauses is how far apart one pause can begin in two legs.
	maxPauses = 500 * time.Millisecond
	// maxMedia bounds the streams of a leg whose ports are compared.
	maxMedia = 8
)

// The sides of a host: a leg enters it, or leaves it.
const (
	enters = iota
	leaves
)

// moment is where and when, to the second, a leg was answered or ended.
type moment struct {
	at   netip.Addr
	side uint8 // enters: the leg goes to the address; leaves: it comes from it
	end  bool
	sec  int64
}

// moments is the index of the legs by moment.
type moments map[moment][]*member

func (l *Leg) moments(fn func(moment)) {
	for side, at := range [2]netip.Addr{l.Dst.Addr(), l.Src.Addr()} {
		if !at.IsValid() {
			continue
		}
		if l.Answer != 0 {
			fn(moment{at, uint8(side), false, l.Answer / int64(time.Second)})
		}
		if l.End != 0 {
			fn(moment{at, uint8(side), true, l.End / int64(time.Second)})
		}
	}
}

func (s moments) place(x *member) {
	x.moments(func(m moment) { s[m] = append(s[m], x) })
}

func (s moments) remove(x *member) {
	x.moments(func(m moment) {
		if l := slices.DeleteFunc(s[m], func(o *member) bool { return o == x }); len(l) == 0 {
			delete(s, m)
		} else {
			s[m] = l
		}
	})
}

// candidates are the legs on the other side of the host of one, that were
// answered or ended at nearly the same moment, and those that it is linked
// with. ok is false when there are too many: the best one of a part of them
// would mean nothing.
func (e *Engine) candidates(x *member, side int) (out []*member, ok bool) {
	e.mark++
	x.mark = e.mark
	add := func(y *member) bool {
		if y.mark == e.mark || y.CallID == x.CallID {
			return true
		}
		y.mark = e.mark
		if k := x.link(y.ID); k != nil && k.State == Rejected {
			return true // a person said that they are two calls
		}
		out = append(out, y)
		return len(out) <= maxCandidates
	}
	for _, at := range e.hosts.all([2]netip.Addr{x.Dst.Addr(), x.Src.Addr()}[side]) {
		for i, when := range [2]int64{x.Answer, x.End} {
			if when == 0 {
				continue
			}
			for sec := (when - int64(near)) / int64(time.Second); sec <= (when+int64(near))/int64(time.Second); sec++ {
				for _, y := range e.moments[moment{at, uint8(1 - side), i == 1, sec}] {
					if apart(when, [2]int64{y.Answer, y.End}[i]) <= near && !add(y) {
						return nil, false
					}
				}
			}
		}
	}
	for _, k := range x.links {
		if y := e.legs[k.Other(x.ID).ID]; y != nil && e.through(x, y, side) && !add(y) {
			return nil, false
		}
	}
	return out, true
}

// through tells whether two legs meet in one host, with x on a side of it.
func (e *Engine) through(x, y *member, side int) bool {
	if side == leaves {
		x, y = y, x
	}
	return x.Dst.IsValid() && e.hosts.same(x.Dst.Addr(), y.Src.Addr())
}

func apart(a, b int64) time.Duration { return time.Duration(a - b).Abs() }

// Score is how much two legs look like the two sides of one call.
type Score struct {
	Percent int
	Signals [SignalCount]float64 // 0 to 1, or NaN when it was not observed
	Enough  bool                 // of the weight was observed
}

// Score is the weighted mean of the signals that were observed (R-10).
func (w *Weights) Score(signals [SignalCount]float64) Score {
	out := Score{Signals: signals}
	var sum float64
	all, seen := 0, 0
	for i, v := range signals {
		all += w[i]
		if !math.IsNaN(v) {
			seen += w[i]
			sum += float64(w[i]) * v
		}
	}
	if out.Enough = seen > 0 && seen*100 >= enough*all; out.Enough {
		out.Percent = min(int(sum*100/float64(seen)+1e-9), 99)
	}
	return out
}

// score compares two legs. Their media, which takes the longest, is left out
// when it could not make a difference.
func (e *Engine) score(in, out *Leg) Score {
	s := &e.o.Settings.Similarity
	signals := e.signals(in, out)
	most := signals
	most[SignalPorts], most[SignalSilences] = 1, 1
	if x := s.Weights.Score(most); x.Enough && x.Percent < s.Threshold-s.Margin {
		return s.Weights.Score(signals)
	}
	signals[SignalPorts], signals[SignalSilences] = e.media(in, out)
	return s.Weights.Score(signals)
}

// signals compares two legs but for their media: in goes into a host, and out leaves it.
func (e *Engine) signals(in, out *Leg) (s [SignalCount]float64) {
	for i := range s {
		s[i] = math.NaN()
	}
	s[SignalNumbers] = sameNumbers(in, out)
	// Who waits in a queue or listens to a menu was answered before the other
	// leg existed.
	before := in.Answer != 0 && in.Answer < out.Start
	if start := apart(in.Start, out.Start); !before || start <= waited {
		s[SignalStart] = closeness(start, 500*time.Millisecond, 5*time.Second)
	}
	const same, far = 300 * time.Millisecond, 3 * time.Second
	if !before {
		if in.Ringing != 0 && out.Ringing != 0 {
			s[SignalRinging] = closeness(apart(in.Ringing, out.Ringing), same, far)
		}
		if in.Answer != 0 && out.Answer != 0 {
			s[SignalAnswer] = closeness(apart(in.Answer, out.Answer), same, far)
		}
	}
	if in.End != 0 && out.End != 0 {
		s[SignalEnd] = closeness(apart(in.End, out.End), same, far)
	}
	return s
}

// closeness is 1 up to full, 0 from none on, and falls between them.
func closeness[T ~int64 | ~int](v, full, none T) float64 {
	return min(max(float64(none-v)/float64(none-full), 0), 1)
}

// sameNumbers is the part of the numbers known in both legs that is equal.
func sameNumbers(in, out *Leg) float64 {
	known, equal := 0., 0.
	for _, n := range [2][2]string{{in.Caller, out.Caller}, {in.Callee, out.Callee}} {
		if n[0] != "" && n[1] != "" {
			if known++; n[0] == n[1] {
				equal++
			}
		}
	}
	return equal / known // NaN when none is known
}

// media compares the ports of the host where both legs have their media, and
// the pauses of the audio that goes through it.
func (e *Engine) media(in, out *Leg) (ports, silences float64) {
	ports, silences = math.NaN(), math.NaN()
	least, matched, pauses := -1, 0, 0
	for i := range in.Flows[:min(len(in.Flows), maxMedia)] {
		f := &in.Flows[i]
		for j := range out.Flows[:min(len(out.Flows), maxMedia)] {
			g := &out.Flows[j]
			for _, x := range [2][2]*Flow{{f, g}, {g, f}} { // the audio goes from x[0] to x[1]
				a, b := x[0].Dst, x[1].Src
				if !e.hosts.same(a.Addr(), b.Addr()) {
					continue
				}
				if d := int(a.Port()) - int(b.Port()); least < 0 || max(d, -d) < least {
					least = max(d, -d)
				}
				m, n := pausesOf(x[0].Silences, x[1].Silences)
				matched, pauses = matched+m, pauses+n
			}
		}
	}
	if least >= 0 {
		ports = closeness(least, 10, 1000)
	}
	if pauses > 0 {
		silences = float64(matched) / float64(pauses)
	}
	return ports, silences
}

// pausesOf counts the pauses that begin at the same moment in two streams,
// and all of them, in the time that both lists cover. A stream without any
// can be of a system that fills them, and says nothing.
func pausesOf(a, b []Pause) (matched, all int) {
	if len(a) == 0 || len(b) == 0 {
		return 0, 0
	}
	from := max(a[0].Start, b[0].Start) - int64(maxPauses)
	for _, x := range a {
		if x.Start < from {
			continue
		}
		all++
		if slices.ContainsFunc(b, func(y Pause) bool { return apart(x.Start, y.Start) <= maxPauses }) {
			matched++
		}
	}
	for _, y := range b {
		if y.Start >= from && !slices.ContainsFunc(a, func(x Pause) bool { return apart(x.Start, y.Start) <= maxPauses }) {
			all++
		}
	}
	return matched, all
}

// likeness is a candidate with its score.
type likeness struct {
	of *member
	Score
}

// alikes are the candidates of a leg that are not far below the threshold,
// the best one first.
type alikes struct {
	list    []likeness
	next    *int // the best score of the others
	unknown bool // too little was observed of every candidate
}

// alike compares a leg with its candidates. ok is false when there are too
// many.
func (e *Engine) alike(x *member, side int) (out alikes, ok bool) {
	list, ok := e.candidates(x, side)
	least := e.o.Settings.Similarity.Threshold - e.o.Settings.Similarity.Margin
	seen, best := false, -1
	for _, y := range list {
		in, to := x, y
		if side == leaves {
			in, to = y, x
		}
		s := e.score(&in.Leg, &to.Leg)
		switch {
		case !s.Enough:
			continue
		case s.Percent >= least:
			out.list = append(out.list, likeness{y, s})
		default:
			best = max(best, s.Percent)
		}
		seen = true
	}
	if out.unknown = !seen && len(list) > 0; best >= 0 {
		out.next = new(best)
	}
	slices.SortStableFunc(out.list, func(a, b likeness) int { return b.Percent - a.Percent })
	return out, ok
}

// clear tells whether the first one of a list is over the threshold, and by
// more than the margin over the next one that is not of the same call.
func (e *Engine) clear(a *alikes) (next *int, over, sure bool) {
	s, list := &e.o.Settings.Similarity, a.list
	if len(list) == 0 || list[0].Percent < s.Threshold {
		return nil, false, false
	}
	first := &list[0]
	for i := range list[1:] {
		o := &list[1+i]
		if l := o.of.link(first.of.ID); l != nil && l.State.Joins() && l.Confidence == 0 {
			continue
		}
		return new(o.Percent), true, o.Percent < first.Percent-s.Margin
	}
	return a.next, true, true
}

// resemble looks for the other side of a leg by its behavior, at both of its
// ends, and takes back what it makes doubtful.
func (e *Engine) resemble(x *member, now time.Time) {
	delete(x.reasons, BySimilarity)
	say := func(m *member, why Reason) { m.reasons[BySimilarity] = why }
	for side := range 2 {
		mine, ok := e.alike(x, side)
		if !ok {
			say(x, Limit)
			continue
		}
		list := mine.list
		if mine.unknown {
			say(x, NotEnough)
		}
		next, over, sure := e.clear(&mine)
		var with *member
		if over && !sure {
			say(x, Ambiguous)
		}
		if sure {
			y := list[0].of
			back, ok := e.alike(y, 1-side)
			switch other, _, clear := e.clear(&back); {
			case !ok:
				say(x, Limit)
			case !clear || back.list[0].of != x:
				say(x, Ambiguous)
			default:
				with = y
				if other != nil && (next == nil || *other > *next) {
					next = other
				}
			}
		}
		why := Ambiguous // another leg resembles as much or more
		switch {
		case mine.unknown:
			why = NotEnough
		case !over:
			why = LowerScore
		}
		for _, k := range slices.Clone(x.links) {
			if y := e.legs[k.Other(x.ID).ID]; y != nil && y != with && k.estimated() && e.through(x, y, side) {
				e.withdraw(k, why)
			}
		}
		for i := range list { // links of others for which x is as good
			y := list[i].of
			for _, k := range slices.Clone(y.links) {
				z := e.legs[k.Other(y.ID).ID]
				if z == nil || z == x || !k.estimated() || !e.through(y, z, 1-side) || list[i].Percent < k.Confidence-e.o.Settings.Similarity.Margin {
					continue
				}
				if l := x.link(z.ID); l != nil && l.State.Joins() && l.Confidence == 0 {
					continue
				}
				e.withdraw(k, Ambiguous)
				say(z, Ambiguous)
				if y != with {
					say(y, Ambiguous)
				}
			}
		}
		if with == nil {
			continue
		}
		delete(with.reasons, BySimilarity)
		ev := Evidence{Method: BySimilarity, Score: list[0].Percent, NextBest: next, Signals: list[0].signals(), Version: e.o.Settings.Version}
		if k := x.link(with.ID); k == nil || !k.revise(&ev) {
			e.join(x, with.ref(), ev, ev.Score, false, now)
		} else {
			e.rows(k)
		}
	}
}

func (s *Score) signals() []Signal {
	out := make([]Signal, SignalCount)
	for i, v := range s.Signals {
		out[i].Name = SignalNames[i]
		if !math.IsNaN(v) {
			out[i].Value = new(math.Round(v*100) / 100)
		}
	}
	return out
}

// estimated tells a link that only similarity found and nobody reviewed.
func (k *link) estimated() bool {
	return k.State == Automatic && len(k.Evidence) == 1 && k.Method() == BySimilarity
}

// revise changes what similarity said of a link, now that more is known.
func (k *link) revise(ev *Evidence) bool {
	i := slices.IndexFunc(k.Evidence, func(o Evidence) bool { return o.Method == BySimilarity })
	if i < 0 || k.State != Automatic {
		return false
	}
	k.Evidence = slices.Clone(k.Evidence) // whoever was told of the link has the other one
	k.Evidence[i] = *ev
	if i == 0 {
		k.Confidence = ev.Score
	}
	return true
}
