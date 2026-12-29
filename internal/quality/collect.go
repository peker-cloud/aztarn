// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Names of trunks and destinations that are none. definitions.Reserved keeps
// them free.
const (
	None  = "none"  // the call has no trunk, or no destination
	Other = "other" // over limits.quality_keys
)

const (
	// Quarter is the longer resolution.
	Quarter = 15 * time.Minute
	// FlushDelay is how long after its end a minute or a quarter is written.
	FlushDelay = 10 * time.Second
	// FlushEvery is how often Run looks for something to write. It also is
	// how the collector knows that it was running.
	FlushEvery = 5 * time.Second
)

// Key is one combination that statistics are kept for.
type Key = writeq.QualityKey

func named(s *string) string {
	if s == nil || *s == "" {
		return None
	}
	return *s
}

// Keys returns the combinations that a call counts in: once in the total,
// once in each of its trunks, and the same within its node. For each of its
// tenants it counts again in the total, node, trunk and destination of that
// tenant.
func Keys(r *writeq.CallRecord) []Key {
	node := ""
	if r.CountNode != nil {
		node = *r.CountNode
	} else if len(r.Nodes) > 0 {
		node = r.Nodes[0]
	}
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	p := Presence{Node: node, TrunkIn: text(r.Trunk), TrunkOut: text(r.TrunkOut), Tenant: text(r.Tenant), TenantOut: text(r.TenantOut)}
	to := named(r.Destination)
	keys := append(p.places(), Key{Scope: writeq.ScopeDestination, Destination: to}, Key{Scope: writeq.ScopeNodeDestination, Node: node, Destination: to})
	for _, t := range []string{p.Tenant, p.TenantOut} {
		if t != "" {
			keys = append(keys, Key{Scope: writeq.ScopeDestination, Destination: to, Tenant: t})
		}
	}
	return keys
}

// places are the combinations without a destination.
func (p *Presence) places() []Key {
	in, out := p.TrunkIn, p.TrunkOut
	if in == "" {
		in, out = cmp.Or(out, None), ""
	}
	if out == in {
		out = ""
	}
	keys := append(make([]Key, 0, 16), Key{Scope: writeq.ScopeTotal}, Key{Scope: writeq.ScopeNode, Node: p.Node})
	for _, trunk := range []string{in, out} {
		if trunk != "" {
			keys = append(keys, Key{Scope: writeq.ScopeTrunk, Trunk: trunk}, Key{Scope: writeq.ScopeNodeTrunk, Node: p.Node, Trunk: trunk})
		}
	}
	tenant := func(name string, trunks ...string) {
		keys = append(keys, Key{Scope: writeq.ScopeTotal, Tenant: name}, Key{Scope: writeq.ScopeNode, Node: p.Node, Tenant: name})
		for _, trunk := range trunks {
			if trunk != "" {
				keys = append(keys, Key{Scope: writeq.ScopeTrunk, Trunk: trunk, Tenant: name})
			}
		}
	}
	switch {
	case p.Tenant == "":
	case p.TenantOut == "":
		tenant(p.Tenant, in, out)
	default: // each one with its own trunk, and not with that of the other
		tenant(p.Tenant, in)
		tenant(p.TenantOut, out)
	}
	return keys
}

// folded is where a combination over the limit goes. The total and the nodes
// are always kept, and the total of each tenant.
func folded(k Key) (Key, bool) {
	switch {
	case k.Trunk != "":
		k.Trunk = Other
	case k.Destination != "":
		k.Destination = Other
	case k.Tenant != "" && k.Node != "":
		k.Node = Other
	default:
		return k, false
	}
	return k, true
}

// table has the values of each time and combination.
type table map[int64]map[Key]*Values

// resolution keeps what was not written yet, by minute or by quarter.
type resolution struct {
	step    int64 // seconds
	open    table
	fixes   table // differences to times that were already written
	flushed int64 // what begins up to here was written
}

func newResolution(step time.Duration, now time.Time) *resolution {
	r := &resolution{step: int64(step / time.Second), open: table{}, fixes: table{}}
	r.flushed = r.begin(now.Unix()) - r.step
	return r
}

func (r *resolution) begin(at int64) int64 { return at - ((at%r.step)+r.step)%r.step }

// Options of a Collector.
type Options struct {
	Push func(writeq.Record)
	// Waits tells whether rows that were pushed are not stored yet. Without
	// it, what was pushed is not pending any more.
	Waits   func(*writeq.QualityRows) bool
	Limit   int // limits.quality_keys: combinations per minute
	Clock   clock.Clock
	Metrics *metrics.Registry
	// Folded is told when combinations go to Other, with how many there are
	// and the limit. It can be nil.
	Folded func(n, limit int)
}

// Collector counts the calls that were stored and those in progress, by
// minute and by quarter of an hour. It only inserts rows: what a call adds to
// a time that was already written is a difference, which is written with the
// next quarter. Pending has everything until it is stored.
type Collector struct {
	o      Options
	keys   *metrics.Gauge
	folded *metrics.Counter

	mu       sync.Mutex
	limit    int
	minutes  *resolution
	quarters *resolution
	progress *progress
	seq      uint64
	held     bool // until the quarters of the last run are complete

	// What was pushed and maybe is not stored yet. While somebody reads,
	// nothing leaves it.
	pushed  []*writeq.QualityRows
	waiting map[writeq.UUID]struct{} // its rows
	readers int

	present   map[Presence]int // the calls in progress, for who subscribes later
	observers []Observer
}

// Observer is told of the calls as they are counted. Its methods return at
// once and call nothing of the Collector.
type Observer interface {
	// Ended has a call that ended, and what it adds.
	Ended(r *writeq.CallRecord, v *Values)
	// Moved is Collector.Moved.
	Moved(before, after *Presence)
}

// Subscribe adds an observer. Before it is told of anything, begin gets the
// calls in progress: how many are in each place. The function that it returns
// ends it.
func (c *Collector) Subscribe(o Observer, begin func(calls map[Presence]int)) (cancel func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if begin != nil {
		begin(c.present)
	}
	c.observers = append(slices.Clone(c.observers), o)
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if i := slices.Index(c.observers, o); i >= 0 {
			c.observers = slices.Delete(slices.Clone(c.observers), i, i+1)
		}
	}
}

// Present calls fn with the calls in progress, while nobody is told of a
// change.
func (c *Collector) Present(fn func(calls map[Presence]int)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(c.present)
}

// NewCollector returns a collector that begins to observe now.
func NewCollector(o Options) *Collector {
	if o.Metrics == nil {
		o.Metrics = metrics.New()
	}
	now := o.Clock.Now()
	return &Collector{
		o: o, limit: o.Limit, minutes: newResolution(time.Minute, now), quarters: newResolution(Quarter, now), progress: newProgress(now),
		keys: o.Metrics.Gauge("collector_quality_keys"), folded: o.Metrics.Counter("collector_quality_folded_total"),
		// Identifiers have it: a collector that starts again within a minute
		// does not repeat those of its last run.
		seq: uint64(now.UnixNano()), present: map[Presence]int{},
	}
}

// Begin tells that the calls are observed from now on: before, the collector
// was starting.
func (c *Collector) Begin() {
	now := c.o.Clock.Now()
	c.mu.Lock()
	c.minutes, c.quarters, c.progress = newResolution(time.Minute, now), newResolution(Quarter, now), newProgress(now)
	c.mu.Unlock()
}

// SetLimit changes limits.quality_keys.
func (c *Collector) SetLimit(n int) {
	c.mu.Lock()
	c.limit = n
	c.mu.Unlock()
}

// Call counts a call that ended and is stored, in the minute in which it
// started.
func (c *Collector) Call(r *writeq.CallRecord) {
	v, keys := Of(r), Keys(r)
	c.mu.Lock()
	over := c.add(r.FirstAt.Unix(), keys, v)
	for _, o := range c.observers {
		o.Ended(r, v)
	}
	c.mu.Unlock()
	c.tell(over)
}

// tell reports that combinations were folded.
func (c *Collector) tell(over int) {
	if over > 0 && c.o.Folded != nil {
		c.o.Folded(over, c.limit)
	}
}

// add counts values at a time, in both resolutions. It returns how many
// combinations there are when some went to Other.
func (c *Collector) add(at int64, keys []Key, v *Values) (over int) {
	for _, r := range []*resolution{c.minutes, c.quarters} {
		begin := r.begin(at)
		target := r.open
		if begin <= r.flushed {
			target = r.fixes
		}
		values := target[begin]
		if values == nil {
			values = map[Key]*Values{}
			target[begin] = values
		}
		for _, k := range keys {
			if n, full := put(values, k, v, c.limit); full {
				over = n
				if r == c.minutes {
					c.folded.Inc()
				}
			}
		}
	}
	return over
}

// put adds values to a combination, or to Other when there are limit of them.
func put(values map[Key]*Values, k Key, v *Values, limit int) (n int, full bool) {
	have := values[k]
	if have == nil && limit > 0 && len(values) >= limit {
		if k, full = folded(k); full {
			n, have = len(values), values[k]
		}
	}
	if have == nil {
		have = &Values{}
		values[k] = have
	}
	have.Add(v)
	return n, full
}

// Flush writes the minutes and quarters that ended, and with a quarter the
// differences.
func (c *Collector) Flush(now time.Time) { c.flush(now, false) }

// FlushAll writes everything, also what did not end.
func (c *Collector) FlushAll(now time.Time) { c.flush(now, true) }

func (c *Collector) flush(now time.Time, all bool) {
	c.mu.Lock()
	over := c.advance(now)
	c.keys.Set(float64(len(c.minutes.open[c.minutes.begin(now.Unix())])))
	if all {
		c.progress.end(c.progress.at, func(minute int64, k Key, v *Values) { over = max(over, c.add(minute/1000, []Key{k}, v)) })
	}
	if c.held && !all {
		c.mu.Unlock()
		c.tell(over)
		return
	}
	var rows []writeq.QualityRow
	c.seq++
	due := now.Add(-FlushDelay).Unix()
	fixes := all || c.quarters.begin(due)-c.quarters.step > c.quarters.flushed
	for _, r := range []*resolution{c.minutes, c.quarters} {
		if fixes {
			rows = c.take(rows, r, r.fixes, true, 1<<62)
		}
		last := r.begin(due) - r.step
		if all {
			last = max(last, r.begin(now.Unix()))
		}
		if last > r.flushed {
			rows = c.take(rows, r, r.open, false, last)
			r.flushed = last
		}
	}
	c.stored()
	if len(rows) > 0 {
		r := &writeq.QualityRows{Rows: rows}
		c.o.Push(r)
		if c.o.Waits != nil {
			c.pushed = append(c.pushed, r)
			if c.waiting == nil {
				c.waiting = map[writeq.UUID]struct{}{}
			}
			for i := range rows {
				c.waiting[rows[i].ID] = struct{}{}
			}
		}
	}
	c.mu.Unlock()
	c.tell(over)
}

// stored forgets the rows that do not wait any more. c.mu is held.
func (c *Collector) stored() {
	if c.readers > 0 {
		return
	}
	c.pushed = slices.DeleteFunc(c.pushed, func(r *writeq.QualityRows) bool {
		if c.o.Waits(r) {
			return false
		}
		for i := range r.Rows {
			delete(c.waiting, r.Rows[i].ID)
		}
		return true
	})
	if len(c.pushed) == 0 {
		c.waiting = nil
	}
}

// Reading is for who reads the storage and then what is pending, so that
// every value is in one of them.
type Reading struct {
	c      *Collector
	Oldest time.Time // of what waits to be stored; zero without any
}

// Read begins to read. Done ends it.
func (c *Collector) Read() *Reading {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stored()
	c.readers++
	r := &Reading{c: c}
	for _, p := range c.pushed {
		for i := range p.Rows {
			if at := p.Rows[i].At; r.Oldest.IsZero() || at.Before(r.Oldest) {
				r.Oldest = at
			}
		}
	}
	return r
}

// Has reports whether a row that was read from the storage is one that
// Pending has too.
func (r *Reading) Has(row *writeq.QualityRow) bool {
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	_, ok := r.c.waiting[row.ID]
	return ok
}

// Done ends reading.
func (r *Reading) Done() {
	r.c.mu.Lock()
	r.c.readers--
	r.c.mu.Unlock()
}

// take moves the values up to a time to rows.
func (c *Collector) take(rows []writeq.QualityRow, r *resolution, from table, correction bool, last int64) []writeq.QualityRow {
	var times []int64
	for at := range from {
		if at <= last {
			times = append(times, at)
		}
	}
	slices.Sort(times)
	for _, at := range times {
		begin := len(rows)
		for k, v := range from[at] {
			if !v.Empty() {
				rows = append(rows, newRow(c.seq, at, r == c.quarters, correction, k, v))
			}
		}
		slices.SortFunc(rows[begin:], func(a, b writeq.QualityRow) int { return compareKeys(a.QualityKey, b.QualityKey) })
		delete(from, at)
	}
	return rows
}

func compareKeys(a, b Key) int {
	return cmp.Or(strings.Compare(a.Scope, b.Scope), strings.Compare(a.Node, b.Node), strings.Compare(a.Trunk, b.Trunk), strings.Compare(a.Destination, b.Destination), strings.Compare(a.Tenant, b.Tenant))
}

// newRow gives a row an identifier made of what it is and when it was
// written: a write that is repeated is skipped, and a difference is a new row.
// It begins with the time, so that the rows of a minute are together in the
// index, and a write changes few pages of a day.
func newRow(seq uint64, at int64, quarter, correction bool, k Key, v *Values) writeq.QualityRow {
	b := binary.BigEndian.AppendUint64(make([]byte, 0, 128), seq)
	b = append(binary.BigEndian.AppendUint64(b, uint64(at)), byte(flag(quarter)), byte(flag(correction)))
	for _, s := range []string{k.Scope, k.Node, k.Trunk, k.Destination, k.Tenant} {
		b = append(append(b, s...), 0)
	}
	sum := sha256.Sum256(b)
	var id writeq.UUID
	binary.BigEndian.PutUint32(id[:4], uint32(at))
	copy(id[4:], sum[:])
	return writeq.QualityRow{QualityKey: k, ID: id, At: time.Unix(at, 0).UTC(), Quarter: quarter, Correction: correction, Values: v.Encode()}
}

// Pending calls fn with what was not stored yet, of the times from from until
// before to. fn must be short, and must not keep or change the values.
func (c *Collector) Pending(quarters bool, from, to time.Time, fn func(at time.Time, k Key, v *Values)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.o.Clock.Now()
	c.advance(now)
	r := c.minutes
	if quarters {
		r = c.quarters
	}
	each := func(begin int64, k Key, v *Values) {
		if at := time.Unix(begin, 0).UTC(); !at.Before(from) && at.Before(to) {
			fn(at, k, v)
		}
	}
	for _, t := range []table{r.open, r.fixes} {
		for at, values := range t {
			for k, v := range values {
				each(at, k, v)
			}
		}
	}
	for _, p := range c.pushed {
		for i := range p.Rows {
			row := &p.Rows[i]
			if row.Quarter != quarters || row.At.Before(from) || !row.At.Before(to) {
				continue
			}
			if v, err := Decode(row.Values); err == nil { // Encode made it
				fn(row.At, row.QualityKey, v)
			}
		}
	}
	c.progress.now(func(minute int64, k Key, v *Values) { each(r.begin(minute/1000), k, v) })
}

// Run writes what is due until ctx ends, and then everything.
func (c *Collector) Run(ctx context.Context) {
	t := c.o.Clock.NewTicker(FlushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			c.FlushAll(c.o.Clock.Now())
			return
		case now := <-t.C():
			c.Flush(now)
		}
	}
}
