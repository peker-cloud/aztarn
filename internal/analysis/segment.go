// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"cmp"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Metrics of a segment.
const (
	MetricLoss   = "loss"
	MetricJitter = "jitter"
)

// ReasonOrder: the order of the points along the path is not known.
const ReasonOrder = "order_unknown"

// clockError is how well the clocks of two nodes that measure their offset
// can be compared.
const clockError = 5 * time.Millisecond

// Segment is where along its path the degradation of a stream was first
// observed: after one point and before the next one.
type Segment struct {
	Direction  string
	MediaIndex uint32
	Metric     string // empty with a Reason
	After      string // node; empty: from the sender
	Before     string // node; empty: up to the receiver, which reported it
	AfterFlow  int    // index in the flows of the detail; -1 without
	BeforeFlow int
	Previous   *float64 // measured after; absent from the sender
	Measured   float64  // measured before the end of the segment
	Unit       string
	Threshold  float64
	Origin     definitions.Origin
	Reason     string // why no segment is indicated
}

// points gathers the measurements of the same media at the same time, each
// group in the order of the path.
func (c *Call) points(streams []Stream) (groups []group) {
	left := make([]*Stream, 0, len(streams))
	for i := range streams {
		if streams[i].Direction != "" {
			left = append(left, &streams[i])
		}
	}
	slices.SortStableFunc(left, func(a, b *Stream) int { return cmp.Compare(b.Total.Packets, a.Total.Packets) })
	for len(left) > 0 {
		ref := left[0]
		g := group{streams: []*Stream{ref}}
		rest := left[:0:0]
		for _, s := range left[1:] {
			if s.Direction == ref.Direction && s.MediaIndex == ref.MediaIndex && s.Kind == ref.Kind && together(ref, s) {
				g.streams = append(g.streams, s)
			} else {
				rest = append(rest, s)
			}
		}
		left = rest
		g.streams, g.ordered = c.path(g.streams)
		groups = append(groups, g)
	}
	slices.SortStableFunc(groups, func(a, b group) int {
		x, y := a.streams[0], b.streams[0]
		return cmp.Or(cmp.Compare(y.Direction, x.Direction), cmp.Compare(x.MediaIndex, y.MediaIndex), x.Total.From.Compare(y.Total.From))
	})
	return groups
}

type group struct {
	streams []*Stream
	ordered bool
}

// receiver is the point nearest to the end that receives the stream. Without
// an order it is the one that lost most, since what was lost before a point
// is missing there too.
func (g *group) receiver() *Stream {
	last := g.streams[len(g.streams)-1]
	if !g.ordered {
		last = slices.MaxFunc(g.streams, func(a, b *Stream) int {
			return cmp.Compare(value(a.Main().LossPct), value(b.Main().LossPct))
		})
	}
	return last
}

func value(v *float64) float64 {
	if v == nil {
		return -1
	}
	return *v
}

// together tells whether two streams overlap in more than half of the
// shorter one. Those that follow each other are of a media that moved.
func together(a, b *Stream) bool {
	from, to := a.Total.From, a.Total.To
	if b.Total.From.After(from) {
		from = b.Total.From
	}
	if b.Total.To.Before(to) {
		to = b.Total.To
	}
	return 2*to.Sub(from) >= min(a.Total.To.Sub(a.Total.From), b.Total.To.Sub(b.Total.From))
}

// path orders the points of a group: again and again, the only one that no
// other comes before. It is false when there are several, or none.
func (c *Call) path(list []*Stream) ([]*Stream, bool) {
	left, out := slices.Clone(list), make([]*Stream, 0, len(list))
	for len(left) > 0 {
		first := -1
		for i, a := range left {
			if slices.ContainsFunc(left, func(b *Stream) bool { return b != a && c.before(b, a) }) {
				continue
			}
			if first >= 0 {
				return list, false
			}
			first = i
		}
		if first < 0 {
			return list, false
		}
		out = append(out, left[first])
		left = slices.Delete(left, first, first+1)
	}
	return out, true
}

// before tells whether the packets pass a and then b (R-06): b sends from
// where a received or, between the same addresses, it saw the first packet
// later by more than the clocks can be apart.
func (c *Call) before(a, b *Stream) bool {
	if a.Src != b.Src || a.Dst != b.Dst {
		return a.Dst.Addr() == b.Src.Addr() && b.Dst.Addr() != a.Src.Addr()
	}
	return a.Node != b.Node && c.measured(a.Node) && c.measured(b.Node) && c.sameStart(a) &&
		b.Total.From.Sub(a.Total.From) > clockError
}

func (c *Call) measured(node string) bool {
	return c.offset[node].GetSource() == callv1.CorrectionSource_CORRECTION_SOURCE_MEASURED
}

// sameStart tells whether every node that saw a stream between two addresses
// began with the same packet. The fingerprints do not say of which node they
// are, so there must be at least as many as nodes.
func (c *Call) sameStart(s *Stream) bool {
	points, prints := 0, 0
	for _, f := range c.Detail.GetFlows() {
		if k := f.GetSnapshot().GetKey(); endpoint(k.GetSrc()) == s.Src && endpoint(k.GetDst()) == s.Dst {
			points++
		}
	}
	var first *agentv1.Fingerprint
	for _, f := range c.Detail.GetFingerprints() {
		if endpoint(f.GetKey().GetSrc()) != s.Src || endpoint(f.GetKey().GetDst()) != s.Dst {
			continue
		}
		if first == nil {
			first = f
		}
		if f.GetFirstSeq() != first.GetFirstSeq() || f.GetFirstTimestamp() != first.GetFirstTimestamp() {
			return false
		}
		prints++
	}
	return prints >= points
}

// segments looks for the first point of each path where a value crosses its
// threshold and is larger than at the point before by half of the threshold.
func (c *Call) segments(groups []group, reports []Report) (out []Segment) {
	for i := range groups {
		g := &groups[i]
		at := g.streams[0]
		if !g.ordered {
			out = append(out, Segment{Direction: at.Direction, MediaIndex: at.MediaIndex, AfterFlow: -1, BeforeFlow: -1, Reason: ReasonOrder})
			continue
		}
		for _, m := range []struct {
			name, rule string
			unit       string
			network    func(*Phase) *float64
			endpoint   func(*Report) *float64
		}{
			{MetricLoss, "media.loss", definitions.UnitPercent, func(p *Phase) *float64 { return p.LossPct }, func(r *Report) *float64 { return r.LossPct }},
			{MetricJitter, "media.jitter", definitions.UnitMilliseconds, func(p *Phase) *float64 { return p.JitterMeanMS }, func(r *Report) *float64 { return r.JitterMeanMS }},
		} {
			rule := definitions.RuleIndex(m.rule)
			x := Segment{Direction: at.Direction, MediaIndex: at.MediaIndex, Metric: m.name, Unit: m.unit, AfterFlow: -1, BeforeFlow: -1}
			var previous *float64
			found := false
			for _, s := range g.streams {
				limit := c.Settings(rule, s.Node).Params[0]
				v := m.network(s.Main())
				if v == nil || s.Main().Packets < minSegment {
					continue
				}
				if *v > limit.Value && *v-max(value(previous), 0) >= limit.Value/2 {
					x.Before, x.BeforeFlow, x.Measured, x.Threshold, x.Origin, found = s.Node, s.Index, *v, limit.Value, limit.Origin, true
					break
				}
				x.After, x.AfterFlow, previous = s.Node, s.Index, v
			}
			if !found {
				if r := reported(reports, g.streams[len(g.streams)-1]); r != nil && x.AfterFlow >= 0 {
					limit := c.Settings(rule, x.After).Params[0]
					if v := m.endpoint(r); v != nil && *v > limit.Value && *v-*previous >= limit.Value/2 {
						x.Measured, x.Threshold, x.Origin, found = *v, limit.Value, limit.Origin, true
					}
				}
			}
			if found {
				x.Previous = previous
				out = append(out, x)
			}
		}
	}
	return out
}

// minSegment is how many packets a point needs to be compared.
const minSegment = 50

// reported finds what the receiver of a stream said about it.
func reported(reports []Report, s *Stream) *Report {
	for i := range reports {
		if slices.Contains(s.sources, reports[i].SSRC) && reports[i].Blocks > 0 {
			return &reports[i]
		}
	}
	return nil
}
