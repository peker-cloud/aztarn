// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
)

// MaxObjects is how many objects a rule has; the rest is under quality.Other.
const MaxObjects = 1000

// Numbers of a slot: how many calls there are, in how many the value was
// measured, those behind each threshold, and those that the value needs.
const (
	numCalls = iota
	numKnown
	numWarning
	numCritical
	numValues
)

// need is what a metric takes of the statistics of a call.
type need struct {
	counts []int
	dist   func(*quality.Values) quality.Distribution
	scale  *quality.Scale
}

var needs = map[string]need{
	"asr":         {counts: []int{quality.Attempts, quality.Answered}},
	"ner":         {counts: []int{quality.Attempts, quality.Effective}},
	"ser":         {counts: []int{quality.Attempts, quality.Answered, quality.Redirected}},
	"seer":        {counts: []int{quality.Attempts, quality.UserDecided, quality.Redirected}},
	"ineffective": {counts: []int{quality.Attempts, quality.Ineffective}},
	"acd":         {counts: []int{quality.Answered, quality.DurationMS}},
	"one_way":     {counts: []int{quality.MediaKnown, quality.MediaOneWay}},
	"no_media":    {counts: []int{quality.MediaKnown, quality.MediaNone}},
	"loss":        {counts: []int{quality.PacketsExpected, quality.PacketsLost}, dist: func(v *quality.Values) quality.Distribution { return v.Loss }},
	"srd":         {dist: func(v *quality.Values) quality.Distribution { return v.Setup }, scale: quality.SetupScale},
	"jitter":      {dist: func(v *quality.Values) quality.Distribution { return v.Jitter }, scale: quality.JitterScale},
	"mos_p50":     {dist: func(v *quality.Values) quality.Distribution { return v.MOS }, scale: quality.MOSScale},
}

// series are the numbers that a rule needs, for each of its objects. Rules
// that need the same ones share it.
type series struct {
	key    string
	name   string // of definitions.AlertValue
	basis  definitions.Basis
	by     string
	limits [4]map[string]bool // tenants, trunks, nodes, destinations; nil: all
	query  *query.Query       // instead of limits
	plain  *query.Query       // the same, without other forms of its numbers
	behind [2]*query.Query    // for warning and critical; nil: none
	need   need
	shape  shape
	window time.Duration

	began   time.Duration // since when it counts
	rings   map[string]*ring
	now     map[string]int64 // calls in progress of each object
	scratch []int64
	memory  bool // it does not fit
	wanted  int  // rings that it had then, and the next one
}

// newSeries returns what a rule about calls needs, without its objects.
func newSeries(r *definitions.AlertRule, interval time.Duration) *series {
	m, ok := r.Measured()
	if !ok {
		return nil
	}
	s := &series{name: m.Name, basis: m.Basis, by: r.Division(), need: needs[m.Name], window: r.WindowTime()}
	for i, names := range [][]string{r.Limits.Tenants, r.Limits.Trunks, r.Limits.Nodes, r.Limits.Destinations} {
		if len(names) > 0 {
			s.limits[i] = map[string]bool{}
			for _, n := range names {
				s.limits[i][n] = true
			}
		}
	}
	if r.Limits.Query != "" {
		s.plain, _ = query.Parse(r.Limits.Query, query.Calls) // it was validated
		s.query = s.plain
	}
	var texts [2]string
	for i, x := range []*float64{r.Warning, r.Critical} {
		if x == nil {
			continue
		}
		if text, counts := behind(r, x); counts && text != "" {
			texts[i] = text
			s.behind[i], _ = query.Parse(text, query.Calls)
		}
	}
	before := r.Type == definitions.AlertChangeBefore
	s.shape = shapeOf(s.window, interval, before, numValues+len(s.need.counts), s.need.scale)
	if s.basis == definitions.BasisNow {
		s.now, s.shape, s.window = map[string]int64{}, shape{}, 0
	} else {
		s.rings = map[string]*ring{}
	}
	s.scratch = make([]int64, s.shape.counts)
	b, _ := json.Marshal([]any{s.name, s.by, r.Limits, texts, s.window, before, interval})
	s.key = string(b)
	return s
}

// place says where a call counts, as quality.Presence does while it is in
// progress.
func placeOf(r *writeq.CallRecord) quality.Presence {
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	p := quality.Presence{Node: text(r.CountNode), TrunkIn: text(r.Trunk), TrunkOut: text(r.TrunkOut), Tenant: text(r.Tenant), TenantOut: text(r.TenantOut), Destination: text(r.Destination)}
	if p.Node == "" && len(r.Nodes) > 0 {
		p.Node = r.Nodes[0]
	}
	return p
}

func orNone(s string) string {
	if s == "" {
		return quality.None
	}
	return s
}

// objects lists what a call counts for: at most one of each of its trunks or
// tenants, and nothing outside the limits.
func (s *series) objects(p *quality.Presence, out []string) []string {
	in := func(i int, name string) bool { return s.limits[i] == nil || s.limits[i][name] }
	if !in(2, p.Node) || !in(3, orNone(p.Destination)) {
		return out
	}
	// Both sides of the call, each one with its trunk and tenant.
	sides := [2][2]string{{p.TrunkIn, p.Tenant}, {p.TrunkOut, p.Tenant}}
	if p.TenantOut != "" {
		sides[1][1] = p.TenantOut
	}
	switch s.by {
	case definitions.ByTrunk, definitions.ByTenant:
		begin := len(out)
		for i, x := range sides {
			if s.by == definitions.ByTrunk && x[0] == "" {
				if i == 1 || sides[1][0] != "" {
					continue // it has another trunk, or none at all
				}
				x[0] = quality.None
			}
			name := x[0]
			if s.by == definitions.ByTenant {
				if name = x[1]; name == "" {
					continue
				}
			}
			if in(1, x[0]) && in(0, x[1]) && !slices.Contains(out[begin:], name) {
				out = append(out, name)
			}
		}
		return out
	}
	if s.limits[0] != nil && !s.limits[0][p.Tenant] && !s.limits[0][p.TenantOut] || s.limits[1] != nil && !s.limits[1][p.TrunkIn] && !s.limits[1][p.TrunkOut] {
		return out
	}
	switch s.by {
	case definitions.ByNode:
		return append(out, p.Node)
	case definitions.ByDestination:
		return append(out, orNone(p.Destination))
	}
	return append(out, "")
}

// slot is the number of the one that has a moment.
func (s *series) slot(at time.Duration) int64 { return int64(at / s.shape.width) }

// budget is the memory that all series can still take.
type budget struct{ left int64 }

func (b *budget) take(n int64) bool {
	if b.left < n {
		return false
	}
	b.left -= n
	return true
}

// ring returns that of an object, or of Other when there are too many. It is
// nil when there is no memory.
func (s *series) ring(name string, at int64, b *budget) *ring {
	r := s.rings[name]
	if r == nil && len(s.rings) >= MaxObjects && s.rings[name] == nil {
		name = quality.Other
		r = s.rings[name]
	}
	if r == nil {
		if !b.take(s.shape.bytes()) {
			s.wanted = len(s.rings) + 1
			s.release(b)
			s.memory = true
			return nil
		}
		r = newRing(&s.shape, at)
		s.rings[name] = r
	}
	return r
}

// ended counts a call that ended. value is only called when a search needs it.
func (s *series) ended(rec *writeq.CallRecord, p *quality.Presence, v *quality.Values, value func() *query.Values, at time.Duration, now time.Time, b *budget) {
	if s.basis != definitions.BasisEnded || s.memory {
		return
	}
	var names [2]string
	list := s.objects(p, names[:0])
	if len(list) == 0 || s.query != nil && !s.query.Match(value()) {
		return
	}
	n := s.scratch
	clear(n)
	n[numCalls] = 1
	for i, q := range s.behind {
		if q != nil && q.Match(value()) {
			n[numWarning+i] = 1
		}
	}
	bin := -1
	if s.need.dist != nil {
		if d := s.need.dist(v); len(d) > 0 {
			bin, n[numKnown] = d[0].At, 1
		}
	}
	for i, c := range s.need.counts {
		n[numValues+i] = v.Counts[c]
	}
	end := at - max(now.Sub(rec.LastAt), 0)
	if end < 0 {
		end = -s.shape.width // before it began to count
	}
	slot := s.slot(at)
	for _, name := range list {
		if r := s.ring(name, slot, b); r != nil {
			r.advance(&s.shape, slot)
			r.add(&s.shape, s.slot(end), n, bin, rec.FirstAt.UnixNano(), rec.LastAt.UnixNano())
		}
	}
}

// stored counts what the statistics have of an object, in a slot that ended.
// codes are those of the rule.
func (s *series) stored(name string, slot int64, v *quality.Values, codes map[int]bool, p *definitions.AlertParameters, b *budget) {
	if s.memory {
		return
	}
	n := s.scratch
	clear(n)
	if n[numCalls] = v.Counts[quality.Calls]; s.basis == definitions.BasisStarted {
		n[numCalls] = v.Counts[quality.Attempts]
	}
	switch s.name {
	case definitions.AlertCodes:
		for _, c := range v.Codes {
			if codes[c.Status] {
				n[numWarning] += c.N
			}
		}
	case definitions.AlertFindings:
		least, _ := writeq.ParseSeverity(p.FindingSeverity())
		for _, f := range v.Findings {
			if !f.Suppressed && f.Severity >= least && (p.Finding == "" || p.Finding == f.Rule) {
				n[numWarning] += f.N
			}
		}
		n[numWarning] = min(n[numWarning], n[numCalls]) // a call can have several
	}
	var dist quality.Distribution
	if s.need.dist != nil {
		dist = s.need.dist(v)
	}
	for _, d := range dist {
		n[numKnown] += d.N
	}
	for i, c := range s.need.counts {
		n[numValues+i] = v.Counts[c]
	}
	r := s.ring(name, slot, b)
	if r == nil {
		return
	}
	r.advance(&s.shape, slot)
	r.add(&s.shape, slot, n, -1, math.MaxInt64, 0)
	if _, bins, _ := r.slot(&s.shape, slot); len(bins) > 0 {
		for _, d := range dist {
			bins[d.At] += int32(d.N)
			r.sums[0].bins[d.At] += int32(d.N)
		}
	}
}

// started counts an attempt, for the objects that the call did not have
// before.
func (s *series) started(before, after *quality.Presence, at time.Duration, now time.Time, b *budget) {
	if s.basis != definitions.BasisStarted || s.memory || after == nil || after.Partial {
		return
	}
	var names, had [2]string
	list := s.objects(after, names[:0])
	if len(list) == 0 {
		return
	}
	var old []string
	if before != nil && !before.Partial {
		old = s.objects(before, had[:0])
	}
	n, slot := s.scratch, s.slot(at)
	clear(n)
	n[numCalls] = 1
	for _, name := range list {
		// The name of a trunk or group can come after the first message.
		if len(old) > 0 && (slices.Contains(old, name) || name == quality.None) {
			continue
		}
		if r := s.ring(name, slot, b); r != nil {
			r.advance(&s.shape, slot)
			r.add(&s.shape, slot, n, -1, now.UnixNano(), now.UnixNano())
		}
	}
}

// moved keeps the calls in progress.
func (s *series) moved(p *quality.Presence, n int64) {
	if s.basis != definitions.BasisNow || p == nil || s.name == definitions.AlertMediaInProgress && !p.Finding {
		return
	}
	var names [2]string
	for _, name := range s.objects(p, names[:0]) {
		if _, ok := s.now[name]; !ok && len(s.now) >= MaxObjects {
			name = quality.Other
		}
		if s.now[name] += n; s.now[name] <= 0 {
			delete(s.now, name)
		}
	}
}

// advance moves the time on, and forgets the objects without calls.
func (s *series) advance(at time.Duration, b *budget) {
	if s.basis == definitions.BasisNow {
		return
	}
	slot := s.slot(at)
	for name, r := range s.rings {
		if r.advance(&s.shape, slot); slot-r.last > s.shape.kept() {
			delete(s.rings, name)
			b.left += s.shape.bytes()
		}
	}
	if s.memory && b.left > s.shape.bytes()*int64(s.wanted)*5/4 {
		s.memory, s.began = false, at // it counts again, from now on
	}
}

// release gives the memory back.
func (s *series) release(b *budget) {
	b.left += s.shape.bytes() * int64(len(s.rings))
	s.rings = map[string]*ring{}
}

// measured is the value of one object.
type measured struct {
	value    float64
	calls    int64 // in which it was measured
	matching [2]int64
}

// of reads a sum. percent is a percentile, or how a count is a share.
func (s *series) of(p *part, percent int, share bool) measured {
	n := p.counts
	m := measured{matching: [2]int64{n[numWarning], n[numCritical]}}
	switch s.name {
	case definitions.AlertAttempts:
		m.value, m.calls = float64(n[numCalls]), n[numCalls]
		return m
	case definitions.AlertCodes, definitions.AlertFindings:
		m.calls = n[numCalls]
		count := max(n[numWarning], n[numCritical]) // both thresholds have the same search
		if m.value = float64(count); share {
			if m.value = 0; m.calls > 0 {
				m.value = 100 * float64(count) / float64(m.calls)
			}
		}
		return m
	case "srd", "jitter", "mos_p50":
		if s.name == "mos_p50" {
			percent = 50
		}
		m.value, m.calls = p.percentile(s.shape.scale, percent)
		if s.name == "srd" {
			m.value /= 1000
		}
		return m
	}
	v := &quality.Values{}
	for i, c := range s.need.counts {
		v.Counts[c] = n[numValues+i]
	}
	if s.need.dist != nil && n[numKnown] > 0 {
		v.Loss = quality.Distribution{{At: 0, N: n[numKnown]}}
	}
	m.value, m.calls = v.Metric(s.name)
	return m
}

// zero is an object without a ring.
var zero = [2]part{{counts: make([]int64, numValues+3)}, {counts: make([]int64, numValues+3)}}

// sums returns those of an object: its window, and the one before.
func (s *series) sums(name string) *[2]part {
	if r := s.rings[name]; r != nil {
		return &r.sums
	}
	return &zero
}

// times returns those of the calls of an object.
func (s *series) times(name string, at time.Duration, now time.Time) times {
	// The first slot of the window begins there.
	t := times{now: now, since: now.Add(-at + time.Duration(s.slot(at)-s.shape.slots)*s.shape.width)}
	if r := s.rings[name]; r != nil {
		if from, to, ok := r.span(&s.shape); ok && to < math.MaxInt64 {
			t.first, t.last = time.Unix(0, from), time.Unix(0, to)
		}
	}
	return t
}
