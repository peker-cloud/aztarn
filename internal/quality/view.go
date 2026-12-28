// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// What a view can be divided by.
const (
	ByTrunk       = "trunk"
	ByNode        = "node"
	ByDestination = "destination"
)

const (
	// MaxSteps and MaxGroups bound an answer.
	MaxSteps  = 1500
	MaxGroups = 100
	// MaxCells bounds the memory of a view: with many steps a page has fewer
	// groups.
	MaxCells = 20_000
	// maxDrops is how often a read begins again because a day was dropped.
	maxDrops = 3
)

// Steps are the lengths of time that a view can have. That of a day is a day
// of the calendar.
var Steps = []time.Duration{time.Minute, Quarter, 2 * Quarter, time.Hour, query.Day}

// How much of a time was observed.
const (
	ObservedFull = "full"
	ObservedPart = "part"
	ObservedNone = "none"
)

// ViewOptions are what the views need.
type ViewOptions struct {
	Storage storage.QualityReader
	// Pending is Collector.Pending.
	Pending func(quarters bool, from, to time.Time, fn func(at time.Time, k Key, v *Values))
	// Read is Collector.Read. It can be nil when nothing is pending.
	Read        func() *Reading
	Definitions func() *definitions.Set
	// Limited runs a read as the searches of who asks: search.Searcher.
	Limited      func(ctx context.Context, who *access.Identity, fn func(ctx context.Context) (partial bool, err error)) error
	DefaultRange func() time.Duration
	// Minutes is how long the statistics by minute are kept.
	Minutes func() time.Duration
	Clock   clock.Clock
}

// Views read the statistics.
type Views struct{ o ViewOptions }

// NewViews returns the views.
func NewViews(o ViewOptions) *Views { return &Views{o} }

// Request asks for a view. Its identity was already allowed to read it.
type Request struct {
	Identity *access.Identity
	Range    query.RangeText
	Step     time.Duration // 0: by the length of the range
	ByMinute time.Duration // without a step, by minute up to this length and by quarter up to six hours; 0: neither
	Whole    bool          // one step with exactly the range, in whole minutes
	By       string        // ByTrunk and the others; empty: one group with all
	Metrics  []int         // positions in definitions.ViewMetrics
	// Filters: any of the names; all when empty.
	Nodes, Trunks, Destinations []string
	Weeks                       int    // to compare with
	After                       string // the last group of the previous page

	// Cells bounds them in a page instead of MaxCells, when it is not 0.
	Cells int

	keep *Values // gets everything of the only cell
}

// Group is a part of a view: a trunk, node or destination, or all with an
// empty name.
type Group struct{ Name, Label string }

// View has a cell for each group and step.
type View struct {
	Range        query.Range // in whole steps
	Asked        query.Range // as it was asked for
	DefaultRange bool
	Step         time.Duration
	Whole        bool
	By           string
	Metrics      []int
	Groups       []Group
	Bounds       []time.Time // where the steps begin, and the last one ends
	Cells        [][]Cell    // by group and step
	// Exceeds: a call can count in several groups, so their sum can be
	// higher than the total.
	Exceeds bool
	Next    string // the last group, when there are more
	// Partial: the comparison did not end in time.
	Partial bool
	Weeks   int
	// CallsFrom is the end of the newest day whose calls expired; zero when
	// none did. Of the calls before it only statistics remain, except for the
	// days that were brought back from the archive.
	CallsFrom time.Time
	back      map[storage.Date]bool
}

// Expired says that the calls of a moment are not stored any more.
func (v *View) Expired(at time.Time) bool {
	return at.Before(v.CallsFrom) && !v.back[storage.DateOf(at)]
}

// Cell is what one group has in one step.
type Cell struct {
	Calls    int64
	Observed string
	Values   []Value // in the order of View.Metrics; nil when nothing was observed
}

// Value is one metric. It is unknown when Of is 0.
type Value struct {
	Value float64
	Of    int64 // calls that it is a share of, or that it was measured in
	Few   bool  // under the fewest calls: it is not compared with a threshold
	// Crossed is the highest threshold that it crosses; nil without one.
	Crossed *Crossed
	Base    *Base // nil unless it was asked for
}

// Crossed is a threshold that a value crosses.
type Crossed struct {
	Critical bool
	Value    float64
	Origin   definitions.Origin
}

// Base is the same local time of the weeks before.
type Base struct {
	Value float64
	Of    int64
	Weeks int // how many had data
}

func invalid(format string, args ...any) error {
	return errcode.New(errcode.APIRequestInvalid, fmt.Sprintf(format, args...))
}

// StepText writes a step as requests name it.
func StepText(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return query.Days(d)
}

// ParseStep reads a step.
func ParseStep(s string) (time.Duration, error) {
	for _, d := range Steps {
		if StepText(d) == s {
			return d, nil
		}
	}
	return 0, invalid("step is not 1m, 15m, 30m, 1h or 1d")
}

// chooseStep returns the step of a range (R-17).
func chooseStep(length, step, byMinute time.Duration, minutes bool) (time.Duration, error) {
	fits := func(d time.Duration) bool { return length/d+2 <= MaxSteps && (minutes || d >= Quarter) }
	shortest := slices.IndexFunc(Steps, fits)
	if shortest < 0 {
		return 0, errcode.New(errcode.SearchRangeTooLong, query.Days((MaxSteps-2)*query.Day))
	}
	if step == 0 {
		switch {
		case minutes && length <= byMinute:
			step = time.Minute
		case byMinute > 0 && length <= 6*time.Hour:
			step = Quarter
		case length <= 2*query.Day:
			step = 2 * Quarter
		case length <= 14*query.Day:
			step = time.Hour
		default:
			step = query.Day
		}
		return max(step, Steps[shortest]), nil
	}
	if !fits(step) {
		return 0, invalid("the shortest step for this range is %s", StepText(Steps[shortest]))
	}
	return step, nil
}

// plan is a request that was understood.
type plan struct {
	r        *Request
	loc      *time.Location
	now      time.Time
	quarters bool
	scope    string
	set      *definitions.Set
	reading  *Reading
}

// scopeOf returns the scope that has what a request asks for.
func scopeOf(r *Request) (string, error) {
	trunk := r.By == ByTrunk || len(r.Trunks) > 0
	destination := r.By == ByDestination || len(r.Destinations) > 0
	node := r.By == ByNode || len(r.Nodes) > 0 || !r.Identity.Scope.All()
	switch {
	case trunk && destination:
		return "", errcode.New(errcode.APIRequestInvalid, "statistics are not kept for a trunk with a destination; the search finds those calls")
	case trunk && node:
		return writeq.ScopeNodeTrunk, nil
	case trunk:
		return writeq.ScopeTrunk, nil
	case destination && node:
		return writeq.ScopeNodeDestination, nil
	case destination:
		return writeq.ScopeDestination, nil
	case node:
		return writeq.ScopeNode, nil
	}
	return writeq.ScopeTotal, nil
}

// View reads the statistics that a request asks for.
func (x *Views) View(ctx context.Context, r Request) (*View, error) { return x.run(ctx, r, x.read) }

// run plans a request, and reads it as the searches of who asks.
func (x *Views) run(ctx context.Context, r Request, read func(context.Context, *plan, *View) error) (*View, error) {
	p := &plan{r: &r, loc: time.UTC, now: x.o.Clock.Now(), set: x.o.Definitions()}
	rng, err := r.Range.Parse(p.now, x.o.DefaultRange())
	if err != nil {
		return nil, err
	}
	if l, err := time.LoadLocation(r.Range.Zone); err == nil && r.Range.Zone != "" { // the range was read with it
		p.loc = l
	}
	if !slices.Contains([]string{"", ByTrunk, ByNode, ByDestination}, r.By) {
		return nil, invalid("by is not trunk, node or destination")
	}
	if r.Weeks < 0 || r.Weeks > MaxWeeks {
		return nil, invalid("weeks is not 0–%d", MaxWeeks)
	}
	if p.scope, err = scopeOf(&r); err != nil {
		return nil, err
	}
	out := &View{Asked: rng, DefaultRange: r.Range == query.RangeText{Zone: r.Range.Zone}, Whole: r.Whole, By: r.By, Metrics: r.Metrics, Weeks: r.Weeks}
	out.Exceeds = r.By == ByTrunk || len(r.Trunks) > 1
	minutes := !rng.From.Before(p.now.Add(-x.o.Minutes()))
	if r.Whole {
		p.quarters = !minutes
		unit := time.Minute
		if p.quarters {
			unit = Quarter
		}
		from, to := rng.From.Truncate(unit), rng.To.Truncate(unit)
		if to.Before(rng.To) {
			to = to.Add(unit)
		}
		out.Bounds = []time.Time{from, to}
		p.quarters = p.quarters || from.Equal(from.Truncate(Quarter)) && to.Equal(to.Truncate(Quarter))
		out.Step = to.Sub(from)
	} else {
		if out.Step, err = chooseStep(rng.To.Sub(rng.From), r.Step, r.ByMinute, minutes); err != nil {
			return nil, err
		}
		p.quarters = out.Step >= Quarter
		out.Bounds = query.Steps(rng, out.Step, p.loc)
	}
	out.Range = query.Range{From: out.Bounds[0], To: out.Bounds[len(out.Bounds)-1]}
	err = x.o.Limited(ctx, r.Identity, func(ctx context.Context) (bool, error) {
		for n := 1; ; n++ {
			err := x.reading(ctx, p, out, read)
			if errors.Is(err, storage.ErrDayDropped) && ctx.Err() == nil && n < maxDrops {
				continue
			}
			return out.Partial, err
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (x *Views) read(ctx context.Context, p *plan, out *View) error {
	if err := x.groups(ctx, p, out); err != nil {
		return err
	}
	if err := x.expired(ctx, out); err != nil {
		return err
	}
	now := out.windows()
	sums, observed, err := x.sums(ctx, p, out, now)
	if err != nil {
		return err
	}
	if p.r.keep != nil {
		*p.r.keep = sums[0][0]
	}
	out.Cells = make([][]Cell, len(out.Groups))
	for g := range out.Cells {
		out.Cells[g] = make([]Cell, len(now))
		for i := range now {
			out.Cells[g][i] = p.cell(out, g, &sums[g][i], observedAs(now[i], observed[i], sums[g][i].Counts[Calls], p.now))
		}
	}
	return x.compare(ctx, p, out)
}

// expired finds the days whose calls are not stored any more.
func (x *Views) expired(ctx context.Context, out *View) error {
	days, err := x.o.Storage.Days(ctx)
	if err != nil {
		return err
	}
	out.back, out.CallsFrom = map[storage.Date]bool{}, time.Time{}
	for _, d := range days {
		if d.Type != storage.TypeCall {
			continue
		}
		if out.back[d.Day] = d.State != storage.DayDropped; !out.back[d.Day] && d.Day.Add(1).Time().After(out.CallsFrom) {
			out.CallsFrom = d.Day.Add(1).Time()
		}
	}
	return nil
}

// windows are the steps themselves.
func (v *View) windows() (out []window) {
	for i := range len(v.Bounds) - 1 {
		out = append(out, window{v.Bounds[i], v.Bounds[i+1], i})
	}
	return out
}

// observedAs says how much of a step was observed. A second less, such as
// that of a restart, does not count.
func observedAs(w window, ms, calls int64, now time.Time) string {
	end := w.to
	if end.After(now) {
		end = now
	}
	switch {
	case ms >= end.Sub(w.from).Milliseconds()-1000 && ms > 0:
		return ObservedFull
	case ms == 0 && calls <= 0:
		return ObservedNone
	}
	return ObservedPart
}

// trunk returns the one whose thresholds a group has.
func (p *plan) trunk(g *Group) string {
	switch {
	case p.r.By == ByTrunk:
		return g.Name
	case len(p.r.Trunks) == 1:
		return p.r.Trunks[0]
	}
	return ""
}

func (p *plan) cell(out *View, g int, v *Values, observed string) Cell {
	c := Cell{Calls: max(v.Counts[Calls], 0), Observed: observed}
	if observed == ObservedNone {
		return c
	}
	c.Values = make([]Value, len(p.r.Metrics))
	for i, m := range p.r.Metrics {
		c.Values[i] = Evaluate(p.set, m, p.trunk(&out.Groups[g]), v)
	}
	return c
}

// Evaluate computes a metric and compares it with the thresholds in use for a
// trunk, or for all with an empty name.
func Evaluate(set *definitions.Set, metric int, trunk string, v *Values) (out Value) {
	m := &definitions.ViewMetrics[metric]
	t := set.Metric(metric, trunk)
	out.Value, out.Of = v.Metric(m.Name)
	// A count of attempts is not a share that few calls would make vague.
	if out.Few = m.Name != "attempts" && out.Of < int64(t.MinimumCalls); out.Few || out.Of == 0 {
		return out
	}
	for i, x := range []definitions.Threshold{t.Critical, t.Warning} {
		if x.Value != nil && (m.Under && out.Value < *x.Value || !m.Under && out.Value > *x.Value) {
			out.Crossed = &Crossed{Critical: i == 0, Value: *x.Value, Origin: x.Origin}
			break
		}
	}
	return out
}

// quality is the part of the storage that has some time.
func (p *plan) quality(scope string, from, to time.Time) storage.QualityRange {
	return storage.QualityRange{
		Quarters: p.quarters, From: from, To: to, Scope: scope, Nodes: p.r.Nodes, Trunks: p.r.Trunks, Destinations: p.r.Destinations, Access: p.r.Identity.Scope,
	}
}

// name is what tells the groups of a request apart.
func (p *plan) name(k *Key) string {
	switch p.r.By {
	case ByTrunk:
		return k.Trunk
	case ByNode:
		return k.Node
	case ByDestination:
		return k.Destination
	}
	return ""
}

// has tells whether a combination that was not written yet is asked for.
func (p *plan) has(k *Key) bool {
	any := func(l []string, v string) bool { return len(l) == 0 || slices.Contains(l, v) }
	return k.Scope == p.scope && any(p.r.Nodes, k.Node) && any(p.r.Trunks, k.Trunk) && any(p.r.Destinations, k.Destination) &&
		(p.r.Identity.Scope.All() || p.r.Identity.Scope.AllowsNode(k.Node))
}

// groups lists the groups of the page: those that are defined, and those
// that have statistics. None and Other go last.
func (x *Views) groups(ctx context.Context, p *plan, out *View) error {
	out.Groups, out.Next = nil, ""
	if p.r.By == "" {
		out.Groups = []Group{{}}
		return nil
	}
	labels := map[string]string{}
	add := func(name, label string) { labels[name] = cmp.Or(label, labels[name]) }
	doc := p.set.Document()
	var filter []string
	q := p.quality(p.scope, out.Range.From, out.Range.To)
	if p.r.By == ByNode {
		q.Scope, q.Trunks, q.Destinations = writeq.ScopeNode, nil, nil
		filter = p.r.Nodes
	}
	names, err := x.o.Storage.QualityNames(ctx, q)
	if err != nil {
		return err
	}
	for _, n := range names {
		add(n, "")
	}
	x.o.Pending(p.quarters, out.Range.From, out.Range.To, func(_ time.Time, k Key, _ *Values) {
		if p.has(&k) {
			add(p.name(&k), "")
		}
	})
	switch p.r.By {
	case ByTrunk:
		filter = p.r.Trunks
		for i := range doc.Trunks {
			t := &doc.Trunks[i]
			if _, counted := labels[t.Name]; counted || t.Enabled == nil || *t.Enabled {
				add(t.Name, t.Label)
			}
		}
	case ByDestination:
		filter = p.r.Destinations
		for i := range doc.Destinations {
			add(doc.Destinations[i].Name, "")
		}
	}
	for name, label := range labels {
		if len(filter) == 0 || slices.Contains(filter, name) {
			out.Groups = append(out.Groups, Group{name, label})
		}
	}
	slices.SortFunc(out.Groups, func(a, b Group) int { return compareNames(a.Name, b.Name) })
	if p.r.After != "" {
		out.Groups = slices.DeleteFunc(out.Groups, func(g Group) bool { return compareNames(g.Name, p.r.After) <= 0 })
	}
	if most := min(max(cmp.Or(p.r.Cells, MaxCells)/(len(out.Bounds)-1), 1), MaxGroups); len(out.Groups) > most {
		out.Groups = out.Groups[:most]
		out.Next = out.Groups[most-1].Name
	}
	return nil
}

func compareNames(a, b string) int {
	last := func(s string) int { return slices.Index([]string{None, Other}, s) }
	return cmp.Or(cmp.Compare(last(a), last(b)), strings.Compare(a, b))
}

// sums adds the rows by group and window, and how long each window was
// observed.
func (x *Views) sums(ctx context.Context, p *plan, out *View, list []window) (sums [][]Values, observed []int64, err error) {
	steps := len(out.Bounds) - 1
	sums, observed = make([][]Values, len(out.Groups)), make([]int64, steps)
	index := map[string]int{}
	for i := range out.Groups {
		sums[i] = make([]Values, steps)
		index[out.Groups[i].Name] = i
	}
	if len(list) == 0 {
		return sums, observed, nil
	}
	from, to := list[0].from, list[0].to
	for _, w := range list {
		if w.to.After(to) {
			to = w.to
		}
	}
	each := func(at time.Time, k *Key, v *Values) {
		g, ok := index[p.name(k)]
		if !ok {
			return
		}
		add := *v // Pending keeps v
		if p.r.keep == nil {
			add.Codes, add.Findings = nil, nil // no metric needs them
		}
		within(list, at, func(step int) { sums[g][step].Add(&add) })
	}
	seen := func(at time.Time, v *Values) { within(list, at, func(step int) { observed[step] += v.Observed }) }
	q := p.page(out, from, to)
	if len(out.Groups) > 0 {
		if err := x.rows(ctx, p, q, func(r *writeq.QualityRow, v *Values) { each(r.At, &r.QualityKey, v) }); err != nil {
			return nil, nil, err
		}
	}
	// Whether the collector was running is no secret of a node: only that is
	// taken from the total.
	if err := x.rows(ctx, p, p.running(from, to), func(r *writeq.QualityRow, v *Values) { seen(r.At, v) }); err != nil {
		return nil, nil, err
	}
	x.o.Pending(p.quarters, from, to, func(at time.Time, k Key, v *Values) {
		if p.has(&k) {
			each(at, &k, v)
		}
		if k == total {
			seen(at, v)
		}
	})
	return sums, observed, nil
}

// page is the part of the storage that has the groups of a page.
func (p *plan) page(out *View, from, to time.Time) storage.QualityRange {
	q := p.quality(p.scope, from, to)
	switch p.r.By { // only the page
	case ByTrunk:
		q.Trunks = names(out.Groups)
	case ByDestination:
		q.Destinations = names(out.Groups)
	case ByNode:
		q.Nodes = names(out.Groups)
	}
	return q
}

// running is the part of the storage that tells when the collector was
// running.
func (p *plan) running(from, to time.Time) storage.QualityRange {
	return storage.QualityRange{Quarters: p.quarters, From: from, To: to, Scope: writeq.ScopeTotal, Access: access.Everything()}
}

// reading runs a read of the storage and of what is pending.
func (x *Views) reading(ctx context.Context, p *plan, out *View, read func(context.Context, *plan, *View) error) error {
	if x.o.Read != nil {
		p.reading = x.o.Read()
		defer p.reading.Done()
	}
	return read(ctx, p, out)
}

// rows reads a long range in parts, so that storage.read_timeout is for each
// part; search.timeout is for all of them.
func (x *Views) rows(ctx context.Context, p *plan, q storage.QualityRange, fn func(*writeq.QualityRow, *Values)) error {
	const most = 7 * query.Day
	for end := q.To; q.From.Before(end); q.From = q.To {
		if q.To = q.From.Add(most); q.To.After(end) {
			q.To = end
		}
		err := x.o.Storage.ReadQuality(ctx, q, func(r *writeq.QualityRow) error {
			if p.reading != nil && p.reading.Has(r) {
				return nil
			}
			v, err := Decode(r.Values)
			if err == nil {
				fn(r, v)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func names(groups []Group) []string {
	out := make([]string, len(groups))
	for i := range groups {
		out[i] = groups[i].Name
	}
	return out
}

// compare adds the weeks before. When that does not end in time, the view is
// partial.
func (x *Views) compare(ctx context.Context, p *plan, out *View) error {
	if p.r.Weeks == 0 {
		return nil
	}
	steps := len(out.Bounds) - 1
	base := make([][]Values, len(out.Groups))
	for g := range base {
		base[g] = make([]Values, steps)
	}
	had := make([]int, steps)
	for w := 1; w <= p.r.Weeks; w++ {
		list := windows(out.Bounds, w, p.loc)
		if out.Whole {
			from, ok := weeksBefore(out.Bounds[0], w, p.loc)
			if list = nil; ok {
				list = []window{{from, from.Add(out.Step), 0}}
			}
		}
		sums, observed, err := x.sums(ctx, p, out, list)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, storage.ErrTimeout) {
				out.Partial = true
				return nil
			}
			return err
		}
		for i := range steps {
			with := observed[i] > 0
			for g := range base {
				with = with || sums[g][i].Counts[Calls] > 0
				base[g][i].Add(&sums[g][i])
			}
			if with {
				had[i]++
			}
		}
	}
	for g := range out.Cells {
		for i := range out.Cells[g] {
			for j := range out.Cells[g][i].Values {
				b := &Base{Weeks: had[i]}
				b.Value, b.Of = base[g][i].Metric(definitions.ViewMetrics[p.r.Metrics[j]].Name)
				if name := definitions.ViewMetrics[p.r.Metrics[j]].Name; name == "attempts" && had[i] > 0 {
					b.Value /= float64(had[i]) // the others are shares and percentiles
				}
				out.Cells[g][i].Values[j].Base = b
			}
		}
	}
	return nil
}

// Breakdown reads the whole range of a request as one, and returns everything
// that is counted in it.
func (x *Views) Breakdown(ctx context.Context, r Request) (*View, *Values, error) {
	all := &Values{}
	r.Whole, r.By, r.Weeks, r.Metrics, r.keep = true, "", 0, nil, all
	out, err := x.View(ctx, r)
	return out, all, err
}
