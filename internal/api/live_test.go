// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// change gives a call a row and publishes it.
func (r *rig) change(uuid string, state live.State, nodes ...string) {
	row := &live.IndexRow{
		CallUUID: uuid, CallID: uuid + "@example.com", State: state, Caller: "5550001", Callee: "5550002", NodeIDs: nodes,
		Src: netip.MustParseAddrPort("192.0.2.10:5060"), FirstAt: r.clk.Now(), Hops: 1,
	}
	e := &live.Event{Type: live.HopAdded, CallUUID: uuid, Row: row, Hops: []live.HopSummary{{Seq: 2, Node: nodes[0], CorrectedAt: r.clk.Now(), Line: "180 Ringing", Status: 180}}}
	if state == live.Closed {
		e.Type, e.Reason, e.Hops, e.Prev = live.CallClosed, "bye", nil, r.ix.Part(0).Delete(uuid)
	} else if e.Prev = r.ix.Part(0).Put(row); e.Prev == nil {
		e.Type, e.Hops = live.CallStarted, nil
	}
	r.hub.Publish(e)
}

// follower reads a stream.
type follower struct {
	r    *rig
	resp *http.Response
	in   *bufio.Reader
	stop context.CancelFunc
}

func (r *rig) follow(addr, token, q string, header ...string) *follower {
	r.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	r.t.Cleanup(stop)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+Base+"/live/events?q="+url.QueryEscape(q), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { resp.Body.Close() })
	return &follower{r, resp, bufio.NewReader(resp.Body), stop}
}

// next returns an event as "name what", or ":" for a comment. Its data has
// to be as the document says.
func (f *follower) next() string {
	f.r.t.Helper()
	name, data := "", ""
	for {
		line, err := f.in.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return "EOF"
			}
			return err.Error()
		}
		switch line = strings.TrimSuffix(line, "\n"); {
		case line == ":":
			name = ":"
		case strings.HasPrefix(line, "event: "):
			name = line[7:]
		case strings.HasPrefix(line, "data: "):
			data = line[6:]
		case line == "" && name == ":":
			return ":"
		case line == "":
			if err := parsed(f.r.t).CheckEvent("/live/events", name, []byte(data)); err != nil {
				f.r.t.Error(err)
			}
			var d struct {
				Call struct {
					UUID  string `json:"call_uuid"`
					State string `json:"state"`
				} `json:"call"`
				Change *struct{ Messages []struct{ Status int } }
				UUID   string  `json:"call_uuid"`
				Reason string  `json:"reason"`
				Calls  *int    `json:"calls"`
				Lost   *uint64 `json:"lost"`

				Other      string `json:"other"`
				Method     string `json:"method"`
				Kind       string `json:"kind"`
				Confidence *int   `json:"confidence"`
				State      string `json:"state"`
			}
			if err := json.Unmarshal([]byte(data), &d); err != nil {
				f.r.t.Fatal(err)
			}
			out := []string{name}
			for _, s := range []string{d.Call.UUID, d.Call.State, d.UUID, d.Reason} {
				if s != "" {
					out = append(out, s)
				}
			}
			if d.Other != "" {
				out = append(out, d.Other, d.Method, d.Kind, fmt.Sprint(*d.Confidence), d.State)
			}
			if d.Change != nil && len(d.Change.Messages) > 0 {
				out = append(out, fmt.Sprint(d.Change.Messages[0].Status))
			}
			if d.Calls != nil {
				out = append(out, fmt.Sprint(*d.Calls))
			}
			if d.Lost != nil {
				out = append(out, "some")
			}
			return strings.Join(out, " ")
		}
	}
}

func (f *follower) want(events ...string) {
	f.r.t.Helper()
	for _, w := range events {
		if got := f.next(); got != w {
			f.r.t.Fatalf("got %q, want %q", got, w)
		}
	}
}

// until waits for something that another goroutine does.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) { //aztarn:allow-sleep the server runs on real sockets
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func (r *rig) openStreams() int {
	r.s.streams.mu.Lock()
	defer r.s.streams.mu.Unlock()
	return len(r.s.streams.open)
}

func (r *rig) actions() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, x := range r.records {
		s := string(x.Action) + " " + string(x.Result)
		if x.Object != nil && x.Object.Query != nil && *x.Object.Query != "" {
			s += " " + *x.Object.Query
		}
		if x.Calls != nil {
			s += fmt.Sprint(" ", *x.Calls)
		}
		out = append(out, strings.TrimSpace(s))
	}
	r.records = nil
	return strings.Join(out, "; ")
}

// Requirements: 004/FR-015, 004/FR-030, 004/FR-035
func TestLiveCalls(t *testing.T) {
	r := newRig(t)
	r.change("one", live.Early, "edge-a")
	r.clk.Advance(time.Second)
	r.change("two", live.Confirmed, "edge-b")
	list := func(token, q string) string {
		t.Helper()
		w := r.do(asked{path: "/live/calls?q=" + url.QueryEscape(q), token: token})
		if err := parsed(t).Check(http.MethodGet, "/live/calls", w.Code, w.Body.Bytes()); err != nil {
			t.Error(err)
		}
		var out LiveCalls
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.More {
			t.Errorf("%+v %v", out, err)
		}
		var ids []string
		for _, c := range out.Calls {
			ids = append(ids, c.CallUUID)
		}
		return strings.Join(ids, " ")
	}
	for _, tc := range [][3]string{
		{"all", "", "two one"},
		{"all", "state:early", "one"},
		{"all", "from:5550001 -node:edge-a", "two"},
		{"all", "from:5559999", ""},
		{"calls", "", "one"},
		{"calls", "node:edge-b", ""},
	} {
		if got := list(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%s asks %q: %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
	if got := r.actions(); !strings.HasPrefix(got, "live.search ok 2; live.search ok state:early 1; ") {
		t.Errorf("records %s", got)
	}
	e := r.failed(r.do(asked{path: "/live/calls?q=" + url.QueryEscape("duration:>1m"), token: "all"}), 400, errcode.QueryFieldNotHere)
	if e.Details == nil || !strings.Contains(e.Message, "duration") {
		t.Errorf("%+v", e)
	}
	if got := r.actions(); got != "live.search refused duration:>1m" {
		t.Errorf("records %s", got)
	}
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	r.failed(r.do(asked{path: "/live/calls", token: "all"}), 503, errcode.AccessLogUnwritable)
	r.failed(r.do(asked{path: "/live/events", token: "all"}), 503, errcode.AccessLogUnwritable)
	if n := r.openStreams(); n != 0 || r.hub.Subscribers() != 0 {
		t.Errorf("%d streams without a record", n)
	}
}

// Requirements: 004/FR-015, 004/FR-030, 004/FR-035
func TestLiveEvents(t *testing.T) {
	r := newRig(t)
	addr := r.listen()
	r.change("one", live.Early, "edge-a")
	r.change("two", live.Confirmed, "edge-b")
	f := r.follow(addr, "all", "state:early")
	if h := f.resp.Header; f.resp.StatusCode != 200 || h.Get("Content-Type") != "text/event-stream; charset=utf-8" || h.Get("Cache-Control") != "no-store" || h.Get("X-Request-Id") == "" {
		t.Errorf("%d %v", f.resp.StatusCode, h)
	}
	f.want("call one early", "ready 1")
	mine := r.follow(addr, "calls", "")
	mine.want("call one early", "ready 1")

	r.change("three", live.Early, "edge-b")
	r.change("one", live.Early, "edge-a")
	r.change("two", live.Early, "edge-b")
	r.change("two", live.Early, "edge-b", "edge-a") // seen by another node
	r.change("one", live.Confirmed, "edge-a")
	r.change("three", live.Closed, "edge-b")
	r.change("one", live.Closed, "edge-a")
	f.want("call three early", "call one early 180", "call two early 180", "call two early 180", "call_left one", "call_closed three closed bye")
	mine.want("call one early 180", "call two early 180", "call one confirmed 180", "call_closed one closed bye")

	// Nothing happens: a comment keeps the connection open.
	r.clk.Advance(heartbeat)
	f.want(":")

	// A client that comes back names what it saw last.
	again := r.follow(addr, "all", "", "Last-Event-ID", "7")
	again.want("gap", "call two early", "ready 1")

	if got := r.reg.Gauge("collector_api_streams").Value(); got != 3 {
		t.Errorf("%v streams in the metric", got)
	}
	for _, x := range []*follower{f, mine, again} {
		x.stop()
	}
	until(t, "the streams of clients that left stay open", func() bool { return r.openStreams() == 0 && r.hub.Subscribers() == 0 })
	until(t, "the ends are not counted", func() bool {
		return r.reg.Counter("collector_api_requests_total", "/live/events", "200").Value() == 3
	})
	got := strings.Split(r.actions(), "; ")
	slices.Sort(got)
	if want := []string{"live.end ok", "live.end ok", "live.end ok state:early", "live.subscribe ok", "live.subscribe ok", "live.subscribe ok state:early"}; !slices.Equal(got, want) {
		t.Errorf("records %q", got)
	}
	r.failed(r.do(asked{path: "/live/events?q=" + url.QueryEscape("mos:<3"), token: "all"}), 400, errcode.QueryFieldNotHere)
	if got := r.actions(); got != "live.subscribe refused mos:<3" {
		t.Errorf("records %s", got)
	}
}

// Requirements: 007/FR-001, 007/FR-027
func TestLinkedEvent(t *testing.T) {
	r := newRig(t)
	addr := r.listen()
	r.change("one", live.Confirmed, "edge-a")
	all, mine := r.follow(addr, "all", ""), r.follow(addr, "calls", "")
	all.want("call one confirmed", "ready 1")
	mine.want("call one confirmed", "ready 1")
	row, _, _ := r.ix.Find("one")
	link := func(state string, nodes ...string) {
		r.hub.Publish(&live.Event{Type: live.CallLinked, CallUUID: "one", Row: row, Prev: row, Linked: &live.Linked{Other: "two", Method: "similarity", Kind: "probable", Confidence: 82, State: state, Places: access.Places{Nodes: nodes}}})
	}
	link("automatic", "edge-b")
	link("withdrawn", "edge-a")
	all.want("call_linked one two similarity probable 82 automatic", "call_linked one two similarity probable 82 withdrawn")
	mine.want("call_linked one two similarity probable 82 withdrawn")
}

// Requirements: 004/FR-036, 004/FR-028
func TestWhatEndsAStream(t *testing.T) {
	r := newRig(t)
	addr := r.listen()
	revoked, other := r.follow(addr, "all", ""), r.follow(addr, "other", "")
	revoked.want("ready 0")
	other.want("ready 0")
	began := time.Now()
	if n := r.s.EndStreams(access.Ref{Kind: access.KindToken, ID: "all"}, access.TokenRevoked); n != 1 {
		t.Errorf("%d streams ended", n)
	}
	revoked.want("end revoked", "EOF")
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("ended after %v", d)
	}
	r.change("one", live.Early, "edge-a")
	other.want("call one early")
	r.s.EndStreams(access.Ref{Kind: access.KindToken, ID: "other"}, access.TokenExpired)
	other.want("end expired", "EOF")

	long := r.follow(addr, "all", "")
	long.want("call one early", "ready 1")
	r.clk.Advance(time.Hour)
	for got := long.next(); got != "end max_duration"; got = long.next() {
		if got != ":" {
			t.Fatalf("got %q", got)
		}
	}
	long.want("EOF")

	// A token that ends while its stream opens.
	r.mu.Lock()
	r.over = true
	r.mu.Unlock()
	r.failed(r.do(asked{path: "/live/events", token: "all"}), 401, errcode.APIUnauthenticated)
}

// Requirements: 004/FR-028
func TestStreamsEndWithTheServer(t *testing.T) {
	r := newRig(t)
	f := r.follow(r.listen(), "all", "")
	f.want("ready 0")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.s.Shutdown(ctx); err != nil {
		t.Error(err)
	}
	f.want("end shutdown", "EOF")
}

// Requirements: 004/FR-028
func TestStreamLimits(t *testing.T) {
	r := newRig(t)
	r.set(func(c *config.API) { c.MaxStreamsPerIdentity, c.MaxStreams = 2, 3 })
	addr := r.listen()
	refused := func(token string) {
		t.Helper()
		w := r.do(asked{path: "/live/events", token: token})
		r.failed(w, 429, errcode.APITooManyStreams)
		if w.Header().Get("Retry-After") == "" {
			t.Error("no Retry-After")
		}
	}
	first := r.follow(addr, "all", "")
	first.want("ready 0")
	r.follow(addr, "all", "").want("ready 0")
	refused("all")
	r.follow(addr, "other", "").want("ready 0")
	refused("other")
	if n := r.reg.Counter("collector_api_refused_total", "streams").Value(); n != 2 {
		t.Errorf("%v refused", n)
	}
	first.stop()
	until(t, "the place of a client that left is not free", func() bool { return r.openStreams() == 2 })
	r.follow(addr, "all", "").want("ready 0")

	r.set(func(c *config.API) { c.MaxStreams = 100 })
	r.hub.SetLimits(3, 1024) // live.max_subscribers
	refused("other")
}

// A reader that stops reading loses events and is told, and nobody else
// waits for it.
//
// Requirements: 004/FR-028
func TestSlowReaderAffectsNobody(t *testing.T) {
	r := newRig(t)
	addr := r.listen()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(4 << 10)
	fmt.Fprintf(conn, "GET %s/live/events HTTP/1.1\r\nHost: example.com\r\nAuthorization: Bearer other\r\n\r\n", Base)
	until(t, "the slow stream does not open", func() bool { return r.hub.Subscribers() == 1 })
	quick := r.follow(addr, "all", "callid:last*")
	quick.want("ready 0")
	for i := range 60_000 {
		r.change(fmt.Sprintf("%0100d", i%500), live.Early, "edge-a")
	}
	began := time.Now()
	r.change("last", live.Early, "edge-a")
	quick.want("call last early")
	if d := time.Since(began); d > time.Second {
		t.Errorf("the quick reader waited %v", d)
	}
	// It reads again.
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	in, gap, buf := bufio.NewReader(conn), false, []byte("event: gap\ndata: {\"lost\":")
	for !gap {
		line, err := in.ReadBytes('\n')
		if err != nil {
			t.Fatalf("no gap: %v", err)
		}
		if bytes.HasPrefix(buf, line) {
			line, _ = in.ReadBytes('\n')
			gap = bytes.HasPrefix(line, []byte("data: {\"lost\":")) && !bytes.Contains(line, []byte("null"))
		}
	}
	r.s.EndStreams(access.Ref{Kind: access.KindToken, ID: "other"}, access.TokenRevoked)
	until(t, "the slow stream stays", func() bool { return r.openStreams() == 1 })
}

// What happens while the current calls are sent arrives once.
//
// Requirements: 004/FR-015
func TestEventsThatCrossWithTheStart(t *testing.T) {
	ev := func(typ live.EventType, id string, seq, rev uint64) *live.Event {
		return &live.Event{Type: typ, CallUUID: id, Seq: seq, Row: &live.IndexRow{CallUUID: id, Rev: rev}}
	}
	s := seen{before: 10, after: 20, revs: map[string]uint64{"known": 5}}
	for i, tc := range []struct {
		e       *live.Event
		left    bool
		crossed bool
	}{
		{ev(live.HopAdded, "old", 10, 1), false, true},
		{ev(live.HopAdded, "known", 11, 5), false, true},
		{ev(live.HopAdded, "known", 12, 6), false, false},
		{ev(live.HopAdded, "known", 13, 6), true, true}, // it had left before it came back
		{ev(live.HopAdded, "known", 14, 7), true, false},
		{ev(live.HopAdded, "other", 15, 8), true, true},
		{ev(live.CallClosed, "other", 16, 0), false, true},
		{ev(live.CallStarted, "new", 17, 9), false, false},
		{ev(live.CallClosed, "new", 18, 0), false, false},
		{ev(live.HopAdded, "known", 21, 1), false, false},
		{ev(live.CallClosed, "other", 19, 0), false, false},
	} {
		if got := s.crossed(tc.e, tc.left); got != tc.crossed {
			t.Errorf("%d: %t", i, got)
		}
	}
}
