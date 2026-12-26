// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
)

var t0 = time.Date(2026, 12, 22, 15, 30, 10, 0, time.UTC)

// rig is a hub with its boards, which only step moves.
type rig struct {
	t       *testing.T
	clk     *clock.Fake
	index   *live.Index
	hub     *live.Hub
	reg     *metrics.Registry
	pressed bool
	nodes   []nodes.Status
	store   counter
	pending waiting
	b       *Boards
}

func newRig(t *testing.T, ring int) *rig {
	r := &rig{t: t, clk: clock.NewFake(t0), index: live.NewIndex(1), reg: metrics.New()}
	r.hub = live.NewHub(100, ring, r.index, r.reg, r.clk.Now)
	r.nodes = []nodes.Status{{ID: "node-b", Connection: nodes.Connected, Clock: &nodes.Clock{OffsetNS: -5}}, {ID: "node-a", Connection: nodes.Disconnected}}
	r.b = New(Options{
		Hub: r.hub, Nodes: func() []nodes.Status { return r.nodes }, Pressed: func() bool { return r.pressed }, Clock: r.clk, Metrics: r.reg,
		Pending: func(s access.Scope, add func(time.Time, string, uint64)) {
			if r.pending != nil {
				r.pending(s, add)
			}
		},
		Counts: func(ctx context.Context, q search.CountRequest) (*search.Counts, error) {
			if r.store == nil {
				return &search.Counts{}, nil
			}
			return r.store(ctx, q)
		},
	})
	return r
}

func parse(t *testing.T, s string) *query.Query {
	t.Helper()
	q, err := query.Parse(s, query.Live)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func only(t *testing.T, names ...string) access.Scope {
	t.Helper()
	s, err := access.Nodes(names...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// call starts a call or changes it, n seconds after t0.
func (r *rig) call(id string, n int, change ...func(*live.IndexRow)) {
	x := &live.IndexRow{CallUUID: id, State: live.Trying, FirstAt: t0.Add(time.Duration(n) * time.Second), NodeIDs: []string{"node-a"}, Hops: 1}
	for _, f := range change {
		f(x)
	}
	prev := r.index.Part(0).Put(x)
	kind := live.CallStarted
	if prev != nil {
		kind = live.HopAdded
	}
	r.hub.Publish(&live.Event{Type: kind, CallUUID: id, NodeIDs: x.NodeIDs, Row: x, Prev: prev})
}

func hops(n int) func(*live.IndexRow)         { return func(x *live.IndexRow) { x.Hops = n } }
func on(names ...string) func(*live.IndexRow) { return func(x *live.IndexRow) { x.NodeIDs = names } }

func from(number string) func(*live.IndexRow) { return func(x *live.IndexRow) { x.Caller = number } }
func state(s live.State) func(*live.IndexRow) { return func(x *live.IndexRow) { x.State = s } }

func (r *rig) end(id string) {
	x := r.index.Part(0).Delete(id)
	r.hub.Publish(&live.Event{Type: live.CallClosed, CallUUID: id, NodeIDs: x.NodeIDs, Row: x, Prev: x})
}

func (r *rig) join(q string, s access.Scope, size int) *Panel {
	r.t.Helper()
	p, err := r.b.Join(parse(r.t, q), s, size, time.UTC)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(p.Close)
	return p
}

// step moves the time one pace.
func (r *rig) step() {
	r.clk.Advance(Pace)
	r.b.step(r.clk.Now())
}

type got struct {
	Rows   []row
	Order  *[]string
	Gone   []string
	Total  int
	Active int
}

// next returns the events of a panel by name.
func (r *rig) next(p *Panel) map[string]string {
	r.t.Helper()
	out := map[string]string{}
	for e := range strings.SplitSeq(string(p.Next()), "\n\n") {
		if e == "" {
			continue
		}
		name, data, ok := strings.Cut(strings.TrimPrefix(e, "event: "), "\ndata: ")
		if _, twice := out[name]; !ok || twice {
			r.t.Fatalf("event %q", e)
		}
		out[name] = data
	}
	return out
}

func (r *rig) read(s string) (g got) {
	r.t.Helper()
	if err := json.Unmarshal([]byte(s), &g); err != nil {
		r.t.Fatalf("%q: %v", s, err)
	}
	return g
}

func ids(rows []row) string {
	var out []string
	for _, x := range rows {
		out = append(out, x.ID)
	}
	return strings.Join(out, " ")
}

// Requirements: 005/FR-030, 005/FR-022
func TestOneBoardForEqualPanels(t *testing.T) {
	r := newRig(t, 64)
	r.call("1", 1, from("5550001"))
	r.call("2", 2, from("5550002"), on("node-b"))
	all := access.Everything()
	a, b := r.join("from:5550001 state:trying", all, 50), r.join("  from:5550001   state:trying ", all, 50)
	c := r.join("from:5550001 state:trying", only(t, "node-b"), 50)
	if a.board != b.board || a.view != b.view || a.board == c.board {
		t.Error("the filter and the scope make the board")
	}
	if n := len(r.b.boards); n != 4 { // and the two scopes without a filter
		t.Errorf("%d boards", n)
	}
	if v := r.read(r.next(a)["view"]); ids(v.Rows) != "1" || v.Total != 1 || v.Active != 2 {
		t.Errorf("%+v", v)
	}
	if v := r.read(r.next(c)["view"]); len(v.Rows) != 0 || v.Total != 0 || v.Active != 1 {
		t.Errorf("another scope: %+v", v)
	}
	r.next(b)
	r.call("1", 1, from("5550001"), hops(2))
	r.step()
	x, y := a.Next(), b.Next()
	if len(x) == 0 || !bytes.Equal(x, y) {
		t.Errorf("not the same bytes: %q, %q", x, y)
	}
	if r.reg.Gauge("collector_ui_panels").Value() != 3 || r.reg.Gauge("collector_ui_boards").Value() != 4 {
		t.Error("gauges")
	}
	a.Close()
	a.Close()
	b.Close()
	if n := len(r.b.boards); n != 2 {
		t.Errorf("%d boards after two panels ended, one of them twice", n)
	}
	c.Close()
	if len(r.b.boards) != 0 || r.hub.Subscribers() != 0 || r.reg.Gauge("collector_ui_boards").Value() != 0 {
		t.Error("a board without panels goes on")
	}
	if r.b.step(r.clk.Now()) {
		t.Error("nothing to do, and it goes on")
	}
}

// Requirements: 005/FR-003
func TestOnlyWhatChanged(t *testing.T) {
	r := newRig(t, 64)
	for i := range 5 {
		r.call(fmt.Sprint(i), i)
	}
	p := r.join("", access.Everything(), 25)
	r.join("", access.Everything(), 200) // of another size, which does not disturb
	if v := r.read(r.next(p)["view"]); ids(v.Rows) != "4 3 2 1 0" || v.Total != 5 || v.Active != 5 {
		t.Fatalf("%+v", v)
	}
	r.step()
	if e, ok := r.next(p)["update"]; ok {
		t.Errorf("without a change: %s", e)
	}
	r.call("2", 2, hops(3), state(live.Early))
	r.call("2", 2, hops(4), state(live.Confirmed))
	r.step()
	u := r.read(r.next(p)["update"])
	if ids(u.Rows) != "2" || u.Rows[0].Messages != 4 || u.Order != nil || u.Gone != nil {
		t.Errorf("a change: %+v", u)
	}
	r.end("3")
	r.call("5", 5)
	r.step()
	u = r.read(r.next(p)["update"])
	if ids(u.Rows) != "5" || u.Order == nil || strings.Join(*u.Order, " ") != "5 4 2 1 0" || !slices.Equal(u.Gone, []string{"3"}) || u.Total != 5 {
		t.Errorf("one call ended and another began: %+v", u)
	}
	// A message that comes late moves the start of a call.
	r.call("0", 9, hops(2))
	r.step()
	if u = r.read(r.next(p)["update"]); u.Order == nil || strings.Join(*u.Order, " ") != "0 5 4 2 1" {
		t.Errorf("moved: %+v", u)
	}
	for _, id := range []string{"0", "1", "2", "4", "5"} {
		r.end(id)
	}
	r.step()
	if u = r.read(r.next(p)["update"]); u.Order == nil || len(*u.Order) != 0 || u.Total != 0 || len(u.Gone) != 5 {
		t.Errorf("all ended: %+v", u)
	}
	if len(p.board.active) != 0 {
		t.Errorf("active calls by node: %v", p.board.active)
	}
}

// Requirements: 005/FR-003, 005/FR-010
func TestCallsThatEnterAndLeave(t *testing.T) {
	r := newRig(t, 64)
	r.call("1", 1)
	p := r.join("state:confirmed", access.Everything(), 25)
	if v := r.read(r.next(p)["view"]); v.Total != 0 || v.Active != 1 {
		t.Fatalf("%+v", v)
	}
	r.call("1", 1, state(live.Confirmed))
	r.step()
	if u := r.read(r.next(p)["update"]); ids(u.Rows) != "1" || u.Total != 1 {
		t.Errorf("entered: %+v", u)
	}
	r.call("1", 1, state(live.Terminating))
	r.step()
	if u := r.read(r.next(p)["update"]); len(u.Rows) != 0 || !slices.Equal(u.Gone, []string{"1"}) || u.Total != 0 || u.Active != 1 {
		t.Errorf("left: %+v", u)
	}
	// What is counted without the filter changes too.
	r.call("2", 2)
	r.step()
	if u := r.read(r.next(p)["update"]); u.Total != 0 || u.Active != 2 {
		t.Errorf("another call: %+v", u)
	}
}

// Requirements: 005/FR-003
func TestMoreCallsThanRows(t *testing.T) {
	r := newRig(t, 4096)
	for i := range 300 {
		r.call(fmt.Sprintf("%03d", i), i)
	}
	p := r.join("", access.Everything(), 25)
	v := r.read(r.next(p)["view"])
	if len(v.Rows) != 25 || v.Rows[0].ID != "299" || v.Total != 300 {
		t.Fatalf("%d rows of %d", len(v.Rows), v.Total)
	}
	for i := range 200 { // of calls that nobody sees
		r.call(fmt.Sprintf("%03d", i), i, hops(2))
	}
	r.step()
	if e := r.next(p); e["update"] != "" || e["view"] != "" {
		t.Errorf("events: %v", e)
	}
	r.end("280")
	r.step()
	u := r.read(r.next(p)["update"])
	if ids(u.Rows) != "274" || len(*u.Order) != 25 || u.Total != 299 {
		t.Errorf("the next one takes its place: %+v", u)
	}
}

// Requirements: 005/FR-003
func TestPanelThatMissedAnUpdate(t *testing.T) {
	r := newRig(t, 64)
	r.call("1", 1)
	slow, fast := r.join("", access.Everything(), 25), r.join("", access.Everything(), 25)
	r.next(slow)
	r.next(fast)
	for i := 2; i < 5; i++ {
		r.call("1", 1, hops(i))
		r.step()
		if u := r.read(r.next(fast)["update"]); u.Rows[0].Messages != i {
			t.Errorf("%+v", u)
		}
	}
	e := r.next(slow)
	if v := r.read(e["view"]); e["update"] != "" || ids(v.Rows) != "1" || v.Rows[0].Messages != 4 {
		t.Errorf("%v", e)
	}
	r.call("1", 1, hops(9))
	r.step()
	if e := r.next(slow); e["view"] != "" || e["update"] == "" {
		t.Errorf("after that, updates again: %v", e)
	}
}

// A ring that overflows loses nothing for good.
//
// Requirements: 005/FR-030
func TestLostEvents(t *testing.T) {
	r := newRig(t, 4)
	r.call("a", 0)
	p := r.join("", access.Everything(), 25)
	r.next(p)
	for i := range 20 {
		r.call(fmt.Sprintf("%02d", i), i)
	}
	r.end("a")
	for i := range 10 {
		r.end(fmt.Sprintf("%02d", i))
	}
	r.step()
	if u := r.read(r.next(p)["update"]); u.Total != 10 || len(u.Rows) != 10 || !slices.Equal(u.Gone, []string{"a"}) {
		t.Errorf("%+v", u)
	}
	if p.board.active["node-a"] != 10 {
		t.Errorf("%v", p.board.active)
	}
}

// What the events and the whole list say ends the same, in any order.
//
// Requirements: 005/FR-003
func TestEventsThatCrossWithTheList(t *testing.T) {
	r := newRig(t, 4096)
	p := r.join("state:confirmed", access.Everything(), 200)
	x := p.board
	for i := range 2000 {
		id := fmt.Sprint(i * 7 % 40)
		switch _, _, here := r.index.Find(id); {
		case i%5 == 4 && here:
			r.end(id)
		default:
			r.call(id, i%3, state([]live.State{live.Confirmed, live.Early}[i%11%2]), on([]string{"node-a", "node-b"}[i%2]))
		}
		if i%13 == 0 {
			x.load(r.hub) // with events that wait and are older
		}
		if i%17 == 0 {
			r.step()
		}
	}
	r.step()
	want := r.hub.Current(x.query, x.scope)
	if !slices.Equal(x.order, want) || len(x.rows) != len(want) || len(want) == 0 {
		t.Errorf("%d rows, want %d", len(x.order), len(want))
	}
	all := r.hub.Current(nil, access.Everything())
	n := map[string]int{}
	for _, c := range all {
		n[c.NodeIDs[0]]++
	}
	if x.base.active["node-a"] != n["node-a"] || x.base.active["node-b"] != n["node-b"] || !slices.Equal(x.base.order, all) {
		t.Errorf("by node: %v, want %v", x.base.active, n)
	}
}

// Requirements: 005/FR-030
func TestPace(t *testing.T) {
	r := newRig(t, 4096)
	p := r.join("", access.Everything(), 25)
	r.next(p)
	updates := func(steps int) (n int, pace string) {
		for i := range steps {
			r.call("1", 1, hops(i))
			r.step()
			e := r.next(p)
			if e["update"] != "" {
				n++
			}
			if e["pace"] != "" {
				pace = e["pace"]
			}
		}
		return n, pace
	}
	if n, pace := updates(40); n != 40 || pace != "" {
		t.Errorf("%d updates in 10 s, pace %q", n, pace)
	}
	r.pressed = true
	if n, pace := updates(80); n < 4 || n > 8 || pace != `{"every_ms":5000}` {
		t.Errorf("%d updates in 20 s under pressure, pace %q", n, pace)
	}
	if q := r.join("", access.Everything(), 25); r.next(q)["pace"] == "" {
		t.Error("a new panel is not told")
	}
	r.pressed = false
	if n, pace := updates(40); n < 36 || pace != `{"every_ms":250}` {
		t.Errorf("%d updates in 10 s after it, pace %q", n, pace)
	}
}

// Requirements: 005/FR-030
func TestBoardsAreBounded(t *testing.T) {
	r := newRig(t, 16)
	for i := range MaxBoards - 1 {
		r.join(fmt.Sprintf("from:%d", i), access.Everything(), 25)
	}
	if _, err := r.b.Join(parse(t, "from:999"), access.Everything(), 25, time.UTC); !errcode.Is(err, errcode.APITooManyStreams) {
		t.Errorf("one more: %v", err)
	}
	r.join("from:3", access.Everything(), 25) // the same as another
	if _, err := r.b.Join(nil, only(t, "node-a"), 25, time.UTC); !errcode.Is(err, errcode.APITooManyStreams) {
		t.Errorf("another scope: %v", err)
	}
	if len(r.b.boards) != MaxBoards || r.hub.Subscribers() != MaxBoards {
		t.Errorf("%d boards, %d subscribers", len(r.b.boards), r.hub.Subscribers())
	}
}

// Requirements: 005/FR-010, 005/FR-022
func TestNodes(t *testing.T) {
	r := newRig(t, 64)
	r.call("1", 1, on("node-a", "node-b"))
	r.call("2", 2, on("node-b"))
	all, one := r.join("from:1", access.Everything(), 25), r.join("", only(t, "node-a"), 25)
	if e := r.next(all)["nodes"]; e != `[{"id":"node-a","connection":"disconnected","active":1,"offset_ns":null},{"id":"node-b","connection":"connected","active":2,"offset_ns":-5}]` {
		t.Errorf("nodes, whatever the filter: %s", e)
	}
	if e := r.next(one)["nodes"]; e != `[{"id":"node-a","connection":"disconnected","active":1,"offset_ns":null}]` {
		t.Errorf("limited: %s", e)
	}
	r.end("1")
	n := 0
	for range 40 {
		r.call("2", 2, on("node-b"), hops(n))
		r.step()
		if e := r.next(all)["nodes"]; e != "" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d events for one change", n)
	}
}

// Requirements: 005/FR-030
func TestRun(t *testing.T) {
	r := newRig(t, 64)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.b.Run(ctx) }()
	p := r.join("", access.Everything(), 25)
	<-p.Wake()
	r.next(p)
	r.call("1", 1)
	for end := time.After(10 * time.Second); ; {
		r.clk.Advance(Pace)
		select {
		case <-p.Wake():
		case <-end:
			t.Fatal("no update")
		default:
			continue
		}
		if r.next(p)["update"] != "" {
			break
		}
	}
	cancel()
	<-done
}
