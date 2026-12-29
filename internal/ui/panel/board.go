// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
)

// Bounds and pace (data-model.md Bounds).
const (
	MaxBoards = 32

	Pace       = 250 * time.Millisecond
	SlowPace   = 5 * time.Second // while the collector is under pressure
	nodesEvery = 5 * time.Second
	lookEvery  = time.Second // at the pressure
)

// Sizes are how many rows a panel can show.
var Sizes = []int{25, 50, 100, 200}

// Options configure Boards.
type Options struct {
	Hub   *live.Hub
	Nodes func() []nodes.Status
	// Counts adds the counts per minute of the storage; nil without one.
	Counts func(context.Context, search.CountRequest) (*search.Counts, error)
	// Pending adds the calls that ended and are not stored yet; nil without
	// them.
	Pending func(access.Scope, func(minute time.Time, outcome string, n uint64))
	// Quality reads the statistics of the strip; nil without a storage.
	Quality func(context.Context, quality.Request) (*quality.View, error)
	// Trunks tells whether some are defined.
	Trunks func() bool
	// Pressed tells whether receiving and storing calls need what the panels
	// use.
	Pressed func() bool
	Clock   clock.Clock
	Metrics *metrics.Registry
}

// Boards are those that somebody follows. One goroutine keeps all of them.
type Boards struct {
	o     Options
	begin chan struct{} // there is a board again

	mu       sync.Mutex
	boards   map[string]*board
	sums     map[string]*sums
	panels   map[*Panel]struct{}
	slow     bool
	looked   time.Time // at the pressure
	prepared time.Time
	noded    time.Time // when the nodes were prepared

	reads  sync.WaitGroup
	ctx    context.Context // of the reads
	cancel context.CancelFunc
}

// New returns Boards without any.
func New(o Options) *Boards {
	b := &Boards{o: o, begin: make(chan struct{}, 1), boards: map[string]*board{}, sums: map[string]*sums{}, panels: map[*Panel]struct{}{}}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	return b
}

// board has the calls that match a filter within a scope, the newest first.
type board struct {
	key   string
	query *query.Query // nil for the board of a scope without a filter
	scope access.Scope
	sub   *live.Subscription
	base  *board // the one of the scope without a filter, which can be itself
	users int    // panels, and boards with this base

	rows  map[string]*live.IndexRow
	order []*live.IndexRow // the same
	views map[int]*view

	// Only of a base.
	active map[string]int // calls by node
	along  map[string]int // calls by trunk
	nodes  []byte
	noded  uint64 // changes with nodes
}

// view is what the panels of a board with the same size show.
type view struct {
	size   int
	users  int
	seq    uint64
	shown  []*live.IndexRow
	sizes  map[string]correlation.Size // of the whole calls of the rows
	linked uint64                      // when sizes were read
	total  int
	active int
	update []byte // from the one before
	whole  []byte // made when somebody needs it
}

// Panel follows a board.
type Panel struct {
	of    *Boards
	board *board
	view  *view
	sums  *sums
	wake  chan struct{}

	seen, noded, summed uint64
	slow                bool
}

// newest orders calls. Two never compare equal.
func newest(a, b *live.IndexRow) int {
	return cmp.Or(b.FirstAt.Compare(a.FirstAt), cmp.Compare(a.CallUUID, b.CallUUID))
}

func scopeKey(s access.Scope) string {
	return s.NamedKey()
}

// Join begins a panel with the calls that q finds within a scope. zone is
// where its day begins.
func (b *Boards) Join(q *query.Query, s access.Scope, size int, zone *time.Location) (*Panel, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	base, err := b.board(nil, s, nil)
	if err != nil {
		return nil, err
	}
	of := base
	if q != nil && q.Root != nil {
		if of, err = b.board(q, s, base); err != nil {
			b.leave(base)
			return nil, err
		}
		b.leave(base) // the board holds it
	}
	v := of.views[size]
	if v == nil {
		v = &view{size: size}
		of.views[size] = v
		v.prepare(of, b.o.Hub)
	}
	v.users++
	p := &Panel{of: b, board: of, view: v, sums: b.sum(s, zone), wake: make(chan struct{}, 1)}
	p.sums.panels++
	p.wake <- struct{}{}
	b.panels[p] = struct{}{}
	b.gauges()
	select {
	case b.begin <- struct{}{}:
	default:
	}
	return p, nil
}

// board returns one with one more user.
func (b *Boards) board(q *query.Query, s access.Scope, base *board) (*board, error) {
	key := scopeKey(s)
	if q != nil {
		key += "\n" + q.String()
	}
	if x := b.boards[key]; x != nil {
		x.users++
		return x, nil
	}
	if len(b.boards) >= MaxBoards {
		return nil, errcode.New(errcode.APITooManyStreams)
	}
	sub, err := b.o.Hub.Subscribe(q, s)
	if err != nil {
		return nil, errcode.Wrap(errcode.APITooManyStreams, err)
	}
	x := &board{key: key, query: q, scope: s, sub: sub, base: base, users: 1, views: map[int]*view{}}
	if base == nil {
		x.base = x
	} else {
		base.users++
	}
	x.load(b.o.Hub)
	if base == nil {
		x.prepareNodes(b.o.Nodes())
	}
	b.boards[key] = x
	return x, nil
}

// leave takes a user away. A board without users ends.
func (b *Boards) leave(x *board) {
	if x.users--; x.users > 0 {
		return
	}
	x.sub.Close()
	delete(b.boards, x.key)
	if x.base != x {
		b.leave(x.base)
	}
}

func (b *Boards) gauges() {
	b.o.Metrics.Gauge("collector_ui_panels").Set(float64(len(b.panels)))
	b.o.Metrics.Gauge("collector_ui_boards").Set(float64(len(b.boards)))
}

// load reads all the calls again. The events that wait can be older: the
// revision of their rows says so.
func (x *board) load(hub *live.Hub) {
	x.order = hub.Current(x.query, x.scope)
	x.rows = make(map[string]*live.IndexRow, len(x.order))
	x.active, x.along = map[string]int{}, map[string]int{}
	for _, r := range x.order {
		x.rows[r.CallUUID] = r
		x.count(r, 1)
	}
}

// count keeps the calls by node and by trunk of a base.
func (x *board) count(r *live.IndexRow, n int) {
	if x.base != x && x.base != nil {
		return
	}
	add(x.active, r.NodeIDs, n)
	add(x.along, trunksOf(r, &x.scope), n)
}

func add(to map[string]int, names []string, n int) {
	for _, name := range names {
		if to[name] += n; to[name] == 0 {
			delete(to, name)
		}
	}
}

// drain applies the events that wait.
func (x *board) drain(hub *live.Hub) {
	lost := false
	for n := len(x.sub.C); n > 0; n-- {
		d := <-x.sub.C
		if lost = lost || d.Type == live.Gap; !lost {
			x.apply(d)
		}
	}
	if x.sub.Lost() > 0 || lost {
		x.load(hub)
	}
}

func (x *board) apply(d live.Delivery) {
	r := d.Row
	if r == nil {
		return
	}
	was := x.rows[r.CallUUID]
	switch {
	case d.Type == live.CallClosed:
		x.remove(was)
	case was != nil && (r.Rev < was.Rev || r.Rev == was.Rev && !d.Left): // it crossed with a read of all
	case d.Left:
		x.remove(was)
	case was != nil && was.FirstAt.Equal(r.FirstAt):
		i, _ := slices.BinarySearchFunc(x.order, was, newest)
		x.order[i], x.rows[r.CallUUID] = r, r
		x.count(r, 1)
		x.count(was, -1)
	default:
		x.remove(was)
		i, _ := slices.BinarySearchFunc(x.order, r, newest)
		x.order, x.rows[r.CallUUID] = slices.Insert(x.order, i, r), r
		x.count(r, 1)
	}
}

func (x *board) remove(r *live.IndexRow) {
	if r == nil {
		return
	}
	i, _ := slices.BinarySearchFunc(x.order, r, newest)
	x.order = slices.Delete(x.order, i, i+1)
	delete(x.rows, r.CallUUID)
	x.count(r, -1)
}

// row is a call as a panel gets it.
type row struct {
	ID       string      `json:"id"`
	State    live.State  `json:"state"`
	Partial  bool        `json:"partial"`
	FirstAt  time.Time   `json:"first_at"`
	Caller   string      `json:"caller"`
	Callee   string      `json:"callee"`
	Nodes    []string    `json:"nodes"`
	Messages int         `json:"messages"`
	Media    *live.Media `json:"media"` // nil while no media was seen

	Findings []live.Provisional `json:"findings,omitempty"` // so far
	TrunkIn  string             `json:"trunk_in,omitempty"`
	TrunkOut string             `json:"trunk_out,omitempty"`
	Hidden   bool               `json:"trunk_hidden,omitempty"` // it has another one, which is not for this person

	Legs     int  `json:"legs,omitempty"` // of the whole call; absent without links
	LegsMore bool `json:"legs_more,omitempty"`
}

func rowOf(r *live.IndexRow, n correlation.Size, s *access.Scope) row {
	in, to, hidden := namesOf(r, s)
	out := row{r.CallUUID, r.State, r.Partial, r.FirstAt.UTC(), r.Caller, r.Callee, r.NodeIDs, r.Hops, nil, r.Provisional, in, to, hidden, n.Legs, n.More}
	if r.Media != (live.Media{}) {
		out.Media = &r.Media
	}
	return out
}

type change struct {
	Rows   []row     `json:"rows"`
	Order  *[]string `json:"order,omitempty"` // when it changed
	Gone   []string  `json:"gone,omitempty"`  // rows whose calls ended or no longer match
	Total  int       `json:"total"`
	Active int       `json:"active"`
}

// prepare makes the update from what the view shows to what the board has,
// and tells whether there is one.
func (v *view) prepare(x *board, hub *live.Hub) bool {
	now := x.order[:min(v.size, len(x.order))]
	linked, same := hub.Linked(), slices.Equal(v.shown, now)
	sizes := v.sizes
	if v.seq == 0 || linked != v.linked || !same {
		sizes = hub.Sizes(now, x.scope)
	}
	if v.linked = linked; v.seq > 0 && v.total == len(x.order) && v.active == len(x.base.order) && same && maps.Equal(sizes, v.sizes) {
		return false
	}
	c := change{Rows: []row{}, Total: len(x.order), Active: len(x.base.order)}
	was := make(map[string]*live.IndexRow, len(v.shown))
	for _, r := range v.shown {
		was[r.CallUUID] = r
		if x.rows[r.CallUUID] == nil {
			c.Gone = append(c.Gone, r.CallUUID)
		}
	}
	moved := len(now) != len(v.shown)
	for i, r := range now {
		if was[r.CallUUID] != r || sizes[r.CallUUID] != v.sizes[r.CallUUID] {
			c.Rows = append(c.Rows, rowOf(r, sizes[r.CallUUID], &x.scope))
		}
		moved = moved || v.shown[i].CallUUID != r.CallUUID
	}
	if moved {
		order := make([]string, len(now))
		for i, r := range now {
			order[i] = r.CallUUID
		}
		c.Order = &order
	}
	v.seq++
	v.shown, v.sizes, v.total, v.active, v.whole = slices.Clone(now), sizes, c.Total, c.Active, nil
	v.update = event("update", c)
	return true
}

// all is the whole view.
func (v *view) all(s *access.Scope) []byte {
	if v.whole == nil {
		c := change{Rows: make([]row, len(v.shown)), Total: v.total, Active: v.active}
		for i, r := range v.shown {
			c.Rows[i] = rowOf(r, v.sizes[r.CallUUID], s)
		}
		v.whole = event("view", c)
	}
	return v.whole
}

// Node is the state of a node.
type Node struct {
	ID         string           `json:"id"`
	Connection nodes.Connection `json:"connection"`
	Active     int              `json:"active"` // calls in progress that it observes
	OffsetNS   *int64           `json:"offset_ns"`
}

func nodesOf(list []nodes.Status, sees func(node string) bool, active map[string]int) []Node {
	out := []Node{}
	for _, n := range list {
		if !sees(n.ID) {
			continue
		}
		x := Node{ID: n.ID, Connection: n.Connection, Active: active[n.ID]}
		if n.Clock != nil {
			x.OffsetNS = new(n.Clock.OffsetNS)
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Node) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func (x *board) prepareNodes(list []nodes.Status) {
	e := append(event("nodes", nodesOf(list, x.scope.SeesNode, x.active)), event("trunks", x.along)...)
	if string(e) != string(x.nodes) {
		x.nodes = e
		x.noded++
	}
}

func event(name string, data any) []byte {
	b, err := json.Marshal(data)
	if err != nil {
		panic(err) // only types of this package
	}
	return slices.Concat([]byte("event: "), []byte(name), []byte("\ndata: "), b, []byte("\n\n"))
}

// Run keeps the boards until ctx ends. Without panels it rests.
func (b *Boards) Run(ctx context.Context) {
	defer b.reads.Wait()
	defer b.cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.begin:
		}
		t := b.o.Clock.NewTicker(Pace)
		for more := true; more; {
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C():
				more = b.step(b.o.Clock.Now())
			}
		}
		t.Stop()
	}
}

// step does what is due, and tells whether there is still a panel.
func (b *Boards) step(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.panels) == 0 {
		return false
	}
	began := time.Now()
	if now.Sub(b.looked) >= lookEvery {
		b.looked, b.slow = now, b.o.Pressed()
	}
	// The rings of the hub are bounded: they are emptied at any pace.
	for _, x := range b.boards {
		x.drain(b.o.Hub)
	}
	every := Pace
	if b.slow {
		every = SlowPace
	}
	if now.Sub(b.prepared) >= every-Pace/2 { // a tick can come a little early
		b.prepared = now
		for _, x := range b.boards {
			for _, v := range x.views {
				v.prepare(x, b.o.Hub)
			}
		}
	}
	if now.Sub(b.noded) >= nodesEvery-Pace/2 {
		b.noded = now
		list := b.o.Nodes()
		for _, x := range b.boards {
			if x.base == x {
				x.prepareNodes(list)
			}
		}
	}
	b.sumsDue(now)
	for p := range b.panels {
		if p.news() {
			p.call()
		}
	}
	b.o.Metrics.Histogram("collector_ui_board_seconds").Observe(time.Since(began).Seconds())
	return true
}

func (p *Panel) news() bool {
	return p.seen != p.view.seq || p.noded != p.board.base.noded || p.summed != p.sums.seq || p.slow != p.of.slow
}

func (p *Panel) call() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Wake tells that Next has something.
func (p *Panel) Wake() <-chan struct{} { return p.wake }

// Next returns the events since the last time, or nothing. A panel that
// missed an update gets the whole view instead.
func (p *Panel) Next() []byte {
	b := p.of
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []byte
	if p.slow != b.slow {
		p.slow = b.slow
		every := Pace
		if p.slow {
			every = SlowPace
		}
		out = append(out, event("pace", map[string]int64{"every_ms": every.Milliseconds()})...)
	}
	switch p.seen {
	case p.view.seq:
	case p.view.seq - 1:
		if p.seen > 0 {
			out = append(out, p.view.update...)
			break
		}
		fallthrough
	default:
		out = append(out, p.view.all(&p.board.scope)...)
	}
	if p.noded != p.board.base.noded {
		out = append(out, p.board.base.nodes...)
	}
	if p.summed != p.sums.seq {
		out = append(out, p.sums.event...)
	}
	p.seen, p.noded, p.summed = p.view.seq, p.board.base.noded, p.sums.seq
	return out
}

// Close ends the panel.
func (p *Panel) Close() {
	b := p.of
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.panels[p]; !ok {
		return
	}
	delete(b.panels, p)
	if p.view.users--; p.view.users == 0 {
		delete(p.board.views, p.view.size)
	}
	p.sums.panels--
	p.sums.used = b.o.Clock.Now()
	b.leave(p.board)
	b.gauges()
}
