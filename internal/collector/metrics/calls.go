// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// NoTrunk is the name of the calls without a trunk.
const NoTrunk = "none"

// Directions of a trunk.
const (
	In  = "in"
	Out = "out"
)

// CallGroup is what the metrics of calls are divided by.
type CallGroup struct {
	Prefix string
	Labels []string
	Names  bool // its labels are only for whoever may see the names
}

// CallGroups are the divisions, which are never combined: their product would
// be too many series (009 research.md R-13).
var CallGroups = [...]CallGroup{
	{"aztarn_calls_", nil, false},
	{"aztarn_trunk_", []string{"trunk", "tenant", "direction"}, true},
	{"aztarn_node_", []string{"node"}, false},
	{"aztarn_tenant_", []string{"tenant"}, true},
}

const (
	byTotal = iota
	byTrunk
	byNode
	byTenant
)

// CallResults are the values of the label result.
var CallResults = [...]string{"answered", "3xx", "4xx", "5xx", "6xx", NoTrunk}

var (
	srdBuckets      = [8]float64{0.5, 1, 2, 3, 5, 8, 12, 20}
	durationBuckets = [8]float64{5, 15, 30, 60, 180, 600, 1800, 3600}
)

// KindSummary is only of metrics of calls: a sum and a count.
const KindSummary Kind = "summary"

// callSuffixes are the metrics of each group.
var callSuffixes = []Family{
	{Name: "attempts_total", Kind: KindCounter},
	{Name: "ended_total", Kind: KindCounter, Labels: []string{"result"}},
	{Name: "effective_total", Kind: KindCounter},
	{Name: "in_progress", Kind: KindGauge},
	{Name: "media_known_total", Kind: KindCounter},
	{Name: "one_way_total", Kind: KindCounter},
	{Name: "no_media_total", Kind: KindCounter},
	{Name: "srd_seconds", Kind: KindHistogram, Buckets: srdBuckets[:]},
	{Name: "duration_seconds", Kind: KindHistogram, Buckets: durationBuckets[:]},
	{Name: "packets_expected_total", Kind: KindCounter},
	{Name: "packets_lost_total", Kind: KindCounter},
	{Name: "jitter_seconds", Kind: KindSummary},
	{Name: "mos", Kind: KindSummary},
}

// CallFamilies is the complete list of the metrics of calls. Their
// description is the same in each group: HelpKey is of the suffix.
func CallFamilies() (out []CallFamily) {
	for _, g := range CallGroups {
		for _, f := range callSuffixes {
			x := CallFamily{f, "metric.calls." + f.Name}
			x.Name, x.Labels = g.Prefix+f.Name, append(slices.Clone(g.Labels), f.Labels...)
			out = append(out, x)
		}
	}
	return out
}

// CallFamily is a metric of calls.
type CallFamily struct {
	Family
	Help string // key of the catalog
}

// seriesOfCalls is how many series a trunk in one direction, a node or a
// tenant has.
const seriesOfCalls = 40

// CallPlace is where a call counts.
type CallPlace struct {
	Node              string
	TrunkIn, TrunkOut string
	Tenant, TenantOut string // the second one only when it is another one
}

// CallEnd is what a call that ended adds. What is not known is negative.
type CallEnd struct {
	Result                       int // position in CallResults
	Attempt, Effective           bool
	MediaKnown, OneWay, NoMedia  bool
	SRD, Duration, Jitter, MOS   float64 // seconds; MOS from 1 to 5
	PacketsExpected, PacketsLost uint64
}

type cellKey struct {
	group     uint8
	name      string
	direction string
}

type buckets struct {
	n   [9]uint64
	sum float64
}

func (b *buckets) observe(bounds *[8]float64, v float64) {
	i, _ := slices.BinarySearch(bounds[:], v)
	b.n[i]++
	b.sum += v
}

type mean struct {
	sum float64
	n   uint64
}

func (m *mean) observe(v float64) {
	if v >= 0 {
		m.sum += v
		m.n++
	}
}

type cell struct {
	attempts, effective         uint64
	ended                       [len(CallResults)]uint64
	mediaKnown, oneWay, noMedia uint64
	expected, lost              uint64
	srd, duration               buckets
	jitter, mos                 mean
	progress                    int
}

// Calls counts calls by trunk, node and tenant for tools that collect metrics.
// A name over the limit counts under OtherNode for as long as the collector
// runs.
type Calls struct {
	limit  atomic.Int64
	others atomic.Int64 // series that are not of calls
	folded *Counter
	fold   func(limit int) // told outside of the lock; can be nil

	mu    sync.Mutex
	cells map[cellKey]*cell
	over  map[cellKey]struct{}
}

// NewCalls returns the metrics of calls. fold is told when something new
// counts under other.
func NewCalls(r *Registry, limit int, fold func(limit int)) *Calls {
	c := &Calls{folded: r.Counter("collector_metrics_folded_total"), fold: fold, cells: map[cellKey]*cell{{}: {}}, over: map[cellKey]struct{}{}}
	c.limit.Store(int64(limit))
	return c
}

// SetLimit changes observe.max_series.
func (c *Calls) SetLimit(n int) { c.limit.Store(int64(n)) }

// maxFolded bounds the names that are remembered to be over the limit.
const maxFolded = 10_000

func (c *Calls) cell(k cellKey) (out *cell, folded bool) {
	if out = c.cells[k]; out != nil {
		return out, false
	}
	if k.name != OtherNode && c.others.Load()+int64(len(c.cells)+1)*seriesOfCalls > c.limit.Load() {
		if _, known := c.over[k]; !known && len(c.over) < maxFolded {
			c.over[k], folded = struct{}{}, true
			c.folded.Inc()
		}
		k.name = OtherNode
		if out = c.cells[k]; out != nil {
			return out, folded
		}
	}
	out = &cell{}
	c.cells[k] = out
	return out, folded
}

// keys are the places of a call, without one of them twice.
func (p *CallPlace) keys(out []cellKey) []cellKey {
	out = append(out, cellKey{}, cellKey{group: byNode, name: p.Node})
	switch {
	case p.TrunkIn == "" && p.TrunkOut == "":
		out = append(out, cellKey{byTrunk, NoTrunk, In})
	default:
		if p.TrunkIn != "" {
			out = append(out, cellKey{byTrunk, p.TrunkIn, In})
		}
		if p.TrunkOut != "" && p.TrunkOut != p.TrunkIn {
			out = append(out, cellKey{byTrunk, p.TrunkOut, Out})
		}
	}
	for _, t := range [...]string{p.Tenant, p.TenantOut} {
		if t != "" {
			out = append(out, cellKey{group: byTenant, name: t})
		}
	}
	return out
}

// Started counts an attempt. before is where it counted already, when it is
// now known that it belongs somewhere else too. Whether a call has no trunk is
// only known at its end.
func (c *Calls) Started(before, after *CallPlace) {
	var a, b [8]cellKey
	had := a[:0]
	if before != nil {
		had = before.keys(had)
	}
	folded := false
	c.mu.Lock()
	for _, k := range after.keys(b[:0]) {
		if k.name == NoTrunk && k.group == byTrunk || slices.Contains(had, k) {
			continue
		}
		x, f := c.cell(k)
		x.attempts++
		folded = folded || f
	}
	c.mu.Unlock()
	c.tell(folded)
}

func (c *Calls) tell(folded bool) {
	if folded && c.fold != nil {
		c.fold(int(c.limit.Load()))
	}
}

// Ended counts a call that ended.
func (c *Calls) Ended(p *CallPlace, e *CallEnd) {
	var a [8]cellKey
	folded := false
	c.mu.Lock()
	for _, k := range p.keys(a[:0]) {
		x, f := c.cell(k)
		folded = folded || f
		if e.Attempt {
			if k.name == NoTrunk && k.group == byTrunk {
				x.attempts++
			}
			x.ended[e.Result]++
		}
		for _, n := range [...]struct {
			to *uint64
			is bool
		}{{&x.effective, e.Effective}, {&x.mediaKnown, e.MediaKnown}, {&x.oneWay, e.OneWay}, {&x.noMedia, e.NoMedia}} {
			if n.is {
				*n.to++
			}
		}
		if e.SRD >= 0 {
			x.srd.observe(&srdBuckets, e.SRD)
		}
		if e.Duration >= 0 {
			x.duration.observe(&durationBuckets, e.Duration)
		}
		x.expected += e.PacketsExpected
		x.lost += e.PacketsLost
		x.jitter.observe(e.Jitter)
		x.mos.observe(e.MOS)
	}
	c.mu.Unlock()
	c.tell(folded)
}

// Progress replaces the calls in progress.
func (c *Calls) Progress(each func(yield func(p CallPlace, n int))) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.cells {
		x.progress = 0
	}
	var a [8]cellKey
	each(func(p CallPlace, n int) {
		for _, k := range p.keys(a[:0]) {
			x, _ := c.cell(k)
			x.progress += n
		}
	})
}

// Keep forgets the trunks and tenants that do not exist any more, and which
// ones were over the limit. tenant says whose a trunk is.
func (c *Calls) Keep(trunk, tenant func(name string) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.over)
	for k := range c.cells {
		switch {
		case k.name == OtherNode:
		case k.group == byTrunk && k.name != NoTrunk && !trunk(k.name), k.group == byTenant && !tenant(k.name):
			delete(c.cells, k)
		}
	}
}

// TrunkCount has the counts of a trunk since the start, in both directions.
type TrunkCount struct {
	Attempts, Ended, Answered, Effective, MediaKnown, OneWay uint64
	InProgress                                               int
}

// Trunks returns the counts by trunk.
func (c *Calls) Trunks() map[string]TrunkCount {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]TrunkCount{}
	for k, x := range c.cells {
		if k.group != byTrunk {
			continue
		}
		t := out[k.name]
		for _, n := range x.ended {
			t.Ended += n
		}
		t.Attempts += x.attempts
		t.Answered += x.ended[0]
		t.Effective += x.effective
		t.MediaKnown += x.mediaKnown
		t.OneWay += x.oneWay
		t.InProgress += x.progress
		out[k.name] = t
	}
	return out
}

// Series is how many there are.
func (c *Calls) Series() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.cells) * seriesOfCalls
}

// write writes the metrics. tenant gives that of a trunk.
func (c *Calls) write(w *bufio.Writer, names bool, tenant func(trunk string) string) {
	type row struct {
		cellKey
		cell
		labels string // without the end
	}
	c.mu.Lock()
	rows := make([]row, 0, len(c.cells))
	for k, x := range c.cells {
		if names || !CallGroups[k.group].Names {
			rows = append(rows, row{k, *x, ""})
		}
	}
	c.mu.Unlock()
	slices.SortFunc(rows, func(a, b row) int {
		if a.group != b.group {
			return int(a.group) - int(b.group)
		}
		return strings.Compare(a.name+"\x00"+a.direction, b.name+"\x00"+b.direction)
	})
	for i := range rows {
		r := &rows[i]
		values := []string{r.name}
		if r.group == byTrunk {
			t := ""
			if tenant != nil && r.name != OtherNode && r.name != NoTrunk {
				t = tenant(r.name)
			}
			values = []string{r.name, t, r.direction}
		}
		if g := CallGroups[r.group]; len(g.Labels) > 0 {
			r.labels = strings.TrimSuffix(labelText(g.Labels, values, "", ""), "}")
		}
	}
	for g := range CallGroups {
		of := rows[:0:0]
		for i := range rows {
			if int(rows[i].group) == g {
				of = append(of, rows[i])
			}
		}
		if len(of) == 0 {
			continue
		}
		for _, f := range callSuffixes {
			name := CallGroups[g].Prefix + f.Name
			fmt.Fprintf(w, "# TYPE %s %s\n", name, f.Kind)
			for i := range of {
				r := &of[i]
				line := func(suffix, label, value, n string) {
					w.WriteString(name)
					w.WriteString(suffix)
					switch {
					case label != "" && r.labels != "":
						w.WriteString(r.labels + "," + label + `="` + value + `"}`)
					case label != "":
						w.WriteString("{" + label + `="` + value + `"}`)
					case r.labels != "":
						w.WriteString(r.labels + "}")
					}
					w.WriteByte(' ')
					w.WriteString(n)
					w.WriteByte('\n')
				}
				count := func(n uint64) { line("", "", "", strconv.FormatUint(n, 10)) }
				histogram := func(b *buckets, bounds *[8]float64) {
					var n uint64
					for i, v := range b.n {
						n += v
						le := "+Inf"
						if i < len(bounds) {
							le = num(bounds[i])
						}
						line("_bucket", "le", le, strconv.FormatUint(n, 10))
					}
					line("_sum", "", "", num(b.sum))
					line("_count", "", "", strconv.FormatUint(n, 10))
				}
				summary := func(m mean) {
					line("_sum", "", "", num(m.sum))
					line("_count", "", "", strconv.FormatUint(m.n, 10))
				}
				switch f.Name {
				case "attempts_total":
					count(r.attempts)
				case "ended_total":
					for i, n := range r.ended {
						line("", "result", CallResults[i], strconv.FormatUint(n, 10))
					}
				case "effective_total":
					count(r.effective)
				case "in_progress":
					count(uint64(r.progress))
				case "media_known_total":
					count(r.mediaKnown)
				case "one_way_total":
					count(r.oneWay)
				case "no_media_total":
					count(r.noMedia)
				case "srd_seconds":
					histogram(&r.srd, &srdBuckets)
				case "duration_seconds":
					histogram(&r.duration, &durationBuckets)
				case "packets_expected_total":
					count(r.expected)
				case "packets_lost_total":
					count(r.lost)
				case "jitter_seconds":
					summary(r.jitter)
				case "mos":
					summary(r.mos)
				}
			}
		}
	}
}

// Page is everything that /metrics has.
type Page struct {
	Registry *Registry
	Calls    *Calls
	// Progress updates the calls in progress before they are written.
	Progress func()
	Tenant   func(trunk string) string
	Agents   func() []Agent
	// AgentFamilies are those that are written, in their order.
	AgentFamilies []AgentFamily
}

// Write writes the page. Without names there is nothing that names a trunk,
// tenant or destination of alerts.
func (p *Page) Write(w io.Writer, names bool) error {
	p.Registry.UpdateProcess()
	if p.Calls == nil {
		return p.Registry.write(w, nil)
	}
	if p.Progress != nil {
		p.Progress()
	}
	var agents []Agent
	if p.Agents != nil {
		agents = p.Agents()
	}
	others := p.Registry.count()
	for i := range agents {
		others += len(agents[i].Counters) + len(agents[i].Gauges)
	}
	p.Calls.others.Store(int64(others))
	p.Registry.Gauge("collector_metrics_series").Set(float64(others + p.Calls.Series()))
	bw := bufio.NewWriterSize(w, 64<<10)
	p.Calls.write(bw, names, p.Tenant)
	writeAgents(bw, p.AgentFamilies, agents)
	err := p.Registry.write(bw, func(f *Family) bool { return !names && slices.Contains(f.Labels, "destination") })
	if err != nil {
		return err
	}
	return bw.Flush()
}
