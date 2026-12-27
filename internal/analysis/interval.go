// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/sdp"
)

// span is a time between two moments on the clock of the collector.
type span struct{ from, to int64 }

func (s span) length() time.Duration { return time.Duration(max(s.to-s.from, 0)) }

// spans are in order and do not overlap.
type spans []span

func union(list spans) spans {
	list = slices.DeleteFunc(list, func(s span) bool { return s.to <= s.from })
	slices.SortFunc(list, func(a, b span) int { return int(min(max(a.from-b.from, -1), 1)) })
	out := list[:0]
	for _, s := range list {
		if n := len(out) - 1; n >= 0 && s.from <= out[n].to {
			out[n].to = max(out[n].to, s.to)
			continue
		}
		out = append(out, s)
	}
	return out
}

// within returns the parts of a that are in b.
func (a spans) within(b spans) (out spans) {
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if s := (span{max(a[i].from, b[j].from), min(a[i].to, b[j].to)}); s.from < s.to {
			out = append(out, s)
		}
		if a[i].to < b[j].to {
			i++
		} else {
			j++
		}
	}
	return out
}

// without returns the parts of a that are not in b.
func (a spans) without(b spans) spans {
	gaps, last := make(spans, 0, len(b)+1), int64(math.MinInt64)
	for _, s := range b {
		gaps = append(gaps, span{last, s.from})
		last = s.to
	}
	return a.within(append(gaps, span{last, math.MaxInt64}))
}

func (a spans) longest() (out span) {
	for _, s := range a {
		if s.length() > out.length() {
			out = s
		}
	}
	return out
}

// active is when a stream had packets. A pause that the agent told, or a
// step of the series without packets, is not part of it.
func (c *Call) active(s *Stream) spans {
	f := c.Detail.GetFlows()[s.Index]
	st, ser := f.GetSnapshot().GetStats(), f.GetSeries()
	var quiet spans
	for _, p := range st.GetSilenceRecent() {
		at := c.corrected(s.Node, p.GetStartNs())
		quiet = append(quiet, span{at, at + p.GetLengthNs()})
	}
	step := int64(ser.GetStepMs()) * int64(time.Millisecond)
	for i, n := range ser.GetPackets() {
		if n == 0 {
			at := c.corrected(s.Node, ser.GetStartNs()+int64(i)*step)
			quiet = append(quiet, span{at, at + step})
		}
	}
	return spans{{s.Total.From.UnixNano(), s.Total.To.UnixNano()}}.without(union(quiet))
}

// Interval is the longest time in which something that a rule looks for was
// observed, or why it could not be.
type Interval struct {
	Found      bool
	Evaluated  bool // false: Reasons say why not
	Reasons    []string
	From, To   time.Time
	Least      time.Duration // the minimum that applied
	Suppressed bool          // silence suppression was agreed on
	Node       string
	Direction  string // of the media that is missing; empty: of both
	Basis      callv1.CoverageBasis
	Streams    []int // flows of the detail that show it
}

// Length of the interval.
func (x *Interval) Length() time.Duration { return x.To.Sub(x.From) }

// Confidence of a finding about absent media, by how it is known that the
// node could have seen it (R-04).
func (x *Interval) Confidence() float64 {
	if x.Basis == callv1.CoverageBasis_COVERAGE_BASIS_RTP {
		return 0.9
	}
	return 0.7
}

// Minimum durations of the rules about absent media, by node.
type Minimum func(node string) (enabled bool, least, suppressed time.Duration)

// readable tells why the media after the answer cannot be evaluated at all.
func (c *Call) readable() string {
	switch {
	case c.Answer == 0 && c.Rec.Partial:
		return ReasonPartial
	case c.Answer == 0:
		return ReasonNotAnswered
	case c.Detail.GetCoverageCut() || c.Detail.GetFlowsCut() || len(c.Rec.Overflow) > 0:
		return ReasonOverflow
	}
	return ""
}

// covered returns how a node is known to see both directions between two
// addresses.
func (c *Call) covered(node string, a, b netip.Addr) callv1.CoverageBasis {
	best := callv1.CoverageBasis_COVERAGE_BASIS_UNSPECIFIED
	for _, k := range c.Detail.GetCoverage() {
		if k.GetNodeId() != node {
			continue
		}
		x, _ := netip.AddrFromSlice(k.GetAddress())
		y, _ := netip.AddrFromSlice(k.GetPeer())
		if x, y = x.Unmap(), y.Unmap(); x == a && y == b || x == b && y == a {
			if k.GetBasis() == callv1.CoverageBasis_COVERAGE_BASIS_RTP {
				return k.GetBasis()
			}
			best = k.GetBasis()
		}
	}
	return best
}

func (c *Call) drops(node string) (out spans) {
	for _, d := range c.Detail.GetNodeDrops() {
		if d.GetNodeId() == node {
			out = append(out, span{d.GetFromNs(), max(d.GetToNs(), d.GetFromNs()+1)})
		}
	}
	return union(out)
}

// terms of the voice between two addresses over the conversation, from the
// descriptions that announced one of them: when somebody was on hold or there
// was no voice, and whether silence suppression could be in use.
type terms struct {
	hold, fax  spans
	suppressed bool
}

func (c *Call) terms(a, b netip.Addr) (t terms) {
	add := func(all bool) (found bool) {
		for _, l := range c.Links {
			for i := range l.Agreements {
				g := &l.Agreements[i]
				if !all && !g.names(a) && !g.names(b) {
					continue
				}
				found = true
				when := span{g.At, math.MaxInt64}
				if i+1 < len(l.Agreements) {
					when.to = l.Agreements[i+1].At
				}
				voice, held, vad := g.voice()
				switch {
				case !voice:
					t.fax = append(t.fax, when)
				case held:
					t.hold = append(t.hold, when)
				}
				t.suppressed = t.suppressed || vad && when.to > c.Answer
			}
		}
		return found
	}
	if !add(false) { // behind a NAT, no description has the observed address
		add(true)
	}
	t.hold, t.fax = union(t.hold), union(t.fax)
	return t
}

// names tells whether one side receives media at an address.
func (g *Agreement) names(a netip.Addr) bool {
	for _, side := range g.Media {
		if slices.ContainsFunc(side, func(s Section) bool { return s.Addr.Addr() == a }) {
			return true
		}
	}
	return false
}

// voice tells whether there is a section with voice, whether it is on hold,
// and whether silence suppression can be in use. A section that was closed
// is on hold, unless another kind of media took its place.
func (g *Agreement) voice() (voice, held, vad bool) {
	held = true
	other := false
	for i := range min(len(g.Media[Caller]), len(g.Media[Callee])) {
		a, b := &g.Media[Caller][i], &g.Media[Callee][i]
		open := a.Addr.Port() != 0 && b.Addr.Port() != 0
		if a.Kind != KindAudio || b.Kind != KindAudio {
			other = other || open
			continue
		}
		voice = true
		if open && a.Dir == sdp.SendRecv && b.Dir == sdp.SendRecv && !a.Addr.Addr().IsUnspecified() && !b.Addr.Addr().IsUnspecified() {
			held = false
		}
		other = other && !open
		vad = vad || a.vad || b.vad
	}
	if held && other {
		voice = false
	}
	return voice, voice && held, vad
}

// conclude says what the look at several streams or agreements gave when no
// interval was found. That one of them could not be seen at all does not
// matter when another one was evaluated or says more.
//
// A call whose end was not seen is not short: it is not known how long it was.
func (c *Call) conclude(evaluated bool, reasons []string) Interval {
	if !c.Ended {
		for i, r := range reasons {
			if r == ReasonShort {
				reasons[i] = ReasonPartial
			}
		}
	}
	weak := func(r string) bool {
		return r == ReasonNotVoice || r == ReasonOneDirection || r == ReasonNotCovered || r == ReasonShort || r == ReasonDisabled
	}
	if evaluated || slices.ContainsFunc(reasons, func(r string) bool { return !weak(r) }) {
		reasons = slices.DeleteFunc(reasons, weak)
	}
	return Interval{Evaluated: evaluated && len(reasons) == 0, Reasons: unique(reasons)}
}

// narrow takes away from what was observed the times that explain it or in
// which it could not be told, and says which one made it too short.
func narrow(seen spans, least time.Duration, t *terms, drops spans) (span, string) {
	for _, x := range []struct {
		out    spans
		reason string
	}{{t.fax, ReasonNotVoice}, {t.hold, ReasonOnHold}, {drops, ReasonNodeDropped}} {
		seen = seen.without(x.out)
		if seen.longest().length() < least {
			return span{}, x.reason
		}
	}
	return seen.longest(), ""
}

// least is the minimum that applies.
func (t *terms) least(least, suppressed time.Duration) time.Duration {
	if t.suppressed {
		return max(least, suppressed)
	}
	return least
}

// better tells whether an interval says more than another: a longer one, or
// one that is better known.
func (x *Interval) better(than *Interval) bool {
	return !than.Found || x.Confidence() > than.Confidence() || x.Confidence() == than.Confidence() && x.Length() > than.Length()
}

// OneWay looks for the longest time after the answer in which media went
// between two addresses in one direction only, on a node that would have
// seen the other one. It gives at most one for each direction, or one that
// says why there is none.
func (c *Call) OneWay(minimum Minimum) []Interval {
	if why := c.readable(); why != "" {
		return []Interval{{Reasons: []string{why}}}
	}
	window := spans{{c.Answer, c.End}}
	var best [2]Interval
	var reasons []string
	evaluated, enabled := false, false
	for i := range c.Streams {
		s := &c.Streams[i]
		if s.Kind != KindAudio {
			reasons = append(reasons, ReasonNotVoice)
			continue
		}
		on, short, long := minimum(s.Node)
		if !on {
			continue
		}
		enabled = true
		there, back := s.Src.Addr(), s.Dst.Addr()
		seen, missing := spans{}, spans{}
		flows := []int{s.Index}
		for j := range c.Streams {
			x := &c.Streams[j]
			switch {
			case x.Node == s.Node && x.Src.Addr() == there && x.Dst.Addr() == back:
				seen = append(seen, c.active(x)...)
			case x.Dst.Addr() == there && x.Src.Addr() != there, x.Node == s.Node && x.Src.Addr() == back && x.Direction != s.Direction:
				// Media that arrives where this one comes from, wherever it was
				// seen, or that the other end sends to another address.
				missing = append(missing, c.active(x)...)
				if x.Node == s.Node {
					flows = append(flows, x.Index)
				}
			}
		}
		only := window.within(union(seen)).without(union(missing))
		t := c.terms(there, back)
		least := t.least(short, long)
		if only.longest().length() < least {
			if window.longest().length() < least {
				reasons = append(reasons, ReasonShort)
			} else {
				evaluated = true
			}
			continue
		}
		basis := c.covered(s.Node, there, back)
		if basis == callv1.CoverageBasis_COVERAGE_BASIS_UNSPECIFIED {
			reasons = append(reasons, ReasonOneDirection)
			continue
		}
		at, why := narrow(only, least, &t, c.drops(s.Node))
		if why != "" {
			reasons = append(reasons, why)
			continue
		}
		x := Interval{
			Found: true, Evaluated: true, From: when(at.from), To: when(at.to), Least: least, Suppressed: t.suppressed,
			Node: s.Node, Direction: opposite(s.Direction), Basis: basis, Streams: flows,
		}
		side := 0
		if s.Direction == writeq.FromCallee {
			side = 1
		}
		if x.better(&best[side]) {
			best[side] = x
		}
	}
	var out []Interval
	for _, x := range best {
		if x.Found {
			out = append(out, x)
		}
	}
	switch {
	case len(out) > 0:
		return out
	case len(reasons) == 0 && !evaluated && len(c.Streams) > 0 && !enabled:
		reasons = append(reasons, ReasonDisabled)
	case len(reasons) == 0 && !evaluated:
		reasons = append(reasons, ReasonNoMediaPoint)
	}
	return []Interval{c.conclude(evaluated, reasons)}
}

// NoMedia looks for the longest time after the answer without media in any
// direction between the addresses that both sides agreed on, on a node that
// counted media between them before.
func (c *Call) NoMedia(minimum Minimum) Interval {
	if why := c.readable(); why != "" {
		return Interval{Reasons: []string{why}}
	}
	var best Interval
	var reasons []string
	evaluated := false
	for _, l := range c.Links {
		for i := range l.Agreements {
			g := &l.Agreements[i]
			if i > 0 && g.pair() == l.Agreements[i-1].pair() {
				continue // it goes on: seen with the one before
			}
			when := span{max(g.At, c.Answer), c.End}
			for _, next := range l.Agreements[i+1:] {
				if next.pair() != g.pair() {
					when.to = min(when.to, next.At)
					break
				}
			}
			if when.length() == 0 {
				if !c.Ended {
					reasons = append(reasons, ReasonPartial)
				}
				continue
			}
			voice, held, _ := g.voice()
			pair := g.pair()
			switch {
			case !voice:
				reasons = append(reasons, ReasonNotVoice)
				continue
			case !pair[0].IsValid():
				if held {
					reasons = append(reasons, ReasonOnHold)
				}
				continue
			}
			x, why := c.silent(when, pair[0], pair[1], minimum)
			switch {
			case x.Found:
				if x.better(&best) {
					best = x
				}
			case why != "":
				reasons = append(reasons, why)
			default:
				evaluated = true
			}
		}
	}
	switch {
	case best.Found:
		return best
	case evaluated || len(reasons) > 0:
	case len(c.offers) == 0:
		reasons = append(reasons, ReasonNoSDP)
	default:
		reasons = append(reasons, ReasonNotCovered)
	}
	return c.conclude(evaluated, reasons)
}

// pair returns the two addresses of the first voice of an agreement, or none
// if it has no place to send to.
func (g *Agreement) pair() (out [2]netip.Addr) {
	for i := range min(len(g.Media[Caller]), len(g.Media[Callee])) {
		a, b := &g.Media[Caller][i], &g.Media[Callee][i]
		if a.Kind == KindAudio && b.Kind == KindAudio && a.Addr.Port() != 0 && b.Addr.Port() != 0 &&
			!a.Addr.Addr().IsUnspecified() && !b.Addr.Addr().IsUnspecified() && a.Addr.Addr() != b.Addr.Addr() {
			return [2]netip.Addr{a.Addr.Addr(), b.Addr.Addr()}
		}
	}
	return out
}

// silent looks between two addresses. With the reason empty and nothing
// found, the condition was not met.
func (c *Call) silent(window span, a, b netip.Addr, minimum Minimum) (best Interval, reason string) {
	var active spans
	for i := range c.Streams {
		if s := &c.Streams[i]; s.Src.Addr() == a || s.Dst.Addr() == a || s.Src.Addr() == b || s.Dst.Addr() == b {
			active = append(active, c.active(s)...)
		}
	}
	none := spans{window}.without(union(active))
	t := c.terms(a, b)
	enabled := false
	for _, node := range c.nodes() {
		on, short, long := minimum(node)
		if !on {
			continue
		}
		enabled = true
		least := t.least(short, long)
		switch {
		case none.longest().length() >= least:
		case window.length() < least:
			reason = ReasonShort
			continue
		default:
			return Interval{}, "" // there was media
		}
		if c.covered(node, a, b) != callv1.CoverageBasis_COVERAGE_BASIS_RTP {
			if reason == "" {
				reason = ReasonNotCovered
			}
			continue
		}
		at, why := narrow(none, least, &t, c.drops(node))
		if why != "" {
			reason = why
			continue
		}
		x := Interval{
			Found: true, Evaluated: true, From: when(at.from), To: when(at.to), Least: least, Suppressed: t.suppressed,
			Node: node, Basis: callv1.CoverageBasis_COVERAGE_BASIS_RTP,
		}
		if x.better(&best) {
			best = x
		}
	}
	switch {
	case best.Found:
		return best, ""
	case !enabled:
		return best, ReasonDisabled
	}
	return best, reason
}

// nodes are those of the call and those that cover its media.
func (c *Call) nodes() []string {
	out := slices.Clone(c.Rec.Nodes)
	add := func(n string) {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	add(c.FirstNode())
	for _, f := range c.Detail.GetFlows() {
		add(f.GetNodeId())
	}
	for _, k := range c.Detail.GetCoverage() {
		add(k.GetNodeId())
	}
	return out
}

// Look is a call in progress whose messages were read.
type Look struct{ c *Call }

// NewLook reads the messages of a call. rec needs what the signaling tells:
// the answer, the caller, the nodes and the trunks.
func NewLook(rec *writeq.CallRecord, d *callv1.CallDetail, set *definitions.Set) *Look {
	c := read(rec, d, set)
	c.Messages, d.Hops = nil, nil // what was read of them is enough
	return &Look{c}
}

// SoFar is a finding of a call in progress.
type SoFar struct {
	writeq.Finding
	Open bool // it goes on
}

// At evaluates some rules on the state at a moment, as they are evaluated at
// the close. now has the flows, the coverage and the drops of nodes; end is
// up to when they are known.
func (l *Look) At(now *callv1.CallDetail, end int64, set *definitions.Set, o *Options) []SoFar {
	c := *l.c
	c.Detail, c.set = now, set
	c.offset = make(map[string]*callv1.ClockCorrection, len(now.GetCorrections()))
	for _, k := range now.GetCorrections() {
		c.offset[k.GetNodeId()] = k
	}
	c.Streams = c.streams()
	last := int64(0)
	for i := range c.Streams {
		last = max(last, c.Streams[i].Total.To.UnixNano())
	}
	if !c.Ended {
		c.End = max(end, last)
	}
	_, list := c.evaluate(o)
	out := make([]SoFar, 0, len(list))
	for _, f := range list {
		x := SoFar{Finding: f}
		if to := f.To.UnixNano(); !c.Ended && f.Direction != "" {
			x.Open = to >= last // nothing came after it
		} else if !c.Ended {
			x.Open = to >= c.End
		}
		out = append(out, x)
	}
	return out
}

// Early looks for media of the callee between a 18x that announced it and the
// answer. Without it, the interval is found.
func (c *Call) Early(minimum Minimum) Interval {
	if c.Rec.Partial {
		return Interval{Reasons: []string{ReasonPartial}}
	}
	reason := ReasonNoSDP
	for i := range c.Messages {
		m := &c.Messages[i]
		if m.Repeated || !m.SDP || !m.Response("INVITE") || m.Status < 180 || m.Status > 199 {
			continue
		}
		end := c.Answer
		if end == 0 {
			end = c.Rec.LastAt.UnixNano()
		}
		window := span{m.At, end}
		for j := range c.Streams {
			if s := &c.Streams[j]; s.Direction != writeq.FromCaller && s.Total.From.UnixNano() < end {
				return Interval{Evaluated: true}
			}
		}
		g := c.link(m).inForce(m.At)
		if g == nil || len(g.Media[Caller]) == 0 || len(g.Media[Callee]) == 0 {
			continue
		}
		a, b := g.Media[Caller][0].Addr.Addr(), g.Media[Callee][0].Addr.Addr()
		for _, node := range c.nodes() {
			_, least, _ := minimum(node)
			basis := c.covered(node, a, b)
			switch {
			case window.length() < least:
				reason = ReasonShort
			case basis == callv1.CoverageBasis_COVERAGE_BASIS_UNSPECIFIED:
				if reason != ReasonShort {
					reason = ReasonNotCovered
				}
			case len((spans{window}).within(c.drops(node))) > 0:
				reason = ReasonNodeDropped
			default:
				return Interval{Found: true, Evaluated: true, From: when(window.from), To: when(window.to), Least: least, Node: node, Direction: writeq.FromCallee, Basis: basis}
			}
		}
	}
	return Interval{Reasons: []string{reason}}
}

func unique(list []string) (out []string) {
	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// mediaClass says in how many directions there was media. It uses the
// default values of the product, so that nobody's settings change the
// statistics.
func (c *Call) mediaClass() string {
	usual := func(rule string) Minimum {
		p := definitions.Rules[definitions.RuleIndex(rule)].Params
		return func(string) (bool, time.Duration, time.Duration) {
			return true, Seconds(p[0].Default[0]), Seconds(p[1].Default[0])
		}
	}
	if x := c.OneWay(usual("media.one-way")); x[0].Found {
		return writeq.MediaOneWay
	}
	if c.Answer == 0 {
		return ""
	}
	var seen [2]bool
	for i := range c.Streams {
		if s := &c.Streams[i]; s.Kind == KindAudio && s.Answered != nil && s.Direction != "" {
			seen[btoi(s.Direction == writeq.FromCallee)] = true
		}
	}
	switch {
	case seen[0] && seen[1]:
		return writeq.MediaBoth
	case !seen[0] && !seen[1] && c.NoMedia(usual("media.none")).Found:
		return writeq.MediaNone
	}
	return ""
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Seconds turns the value of a parameter into a duration.
func Seconds(v float64) time.Duration { return time.Duration(v * float64(time.Second)) }
