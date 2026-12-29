// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/session"
)

// Bounds of a stream (research R-15).
const (
	heartbeat  = 15 * time.Second
	pulse      = 2 * time.Second // of a page, which calls its values old after 5 s of silence
	writeEvent = 10 * time.Second
	writeEnd   = 3 * time.Second // of a stream that is over
	// gather is how long events are collected after some were sent, for a
	// ring of gatherRing events or more. A quiet stream sends at once.
	gather     = 50 * time.Millisecond
	gatherRing = 4096

	streamBuffer = 16 << 10
)

// Reasons for the end of a stream, besides those of access.TokenState and of
// session.Reason.
const (
	endDuration = "max_duration"
	endShutdown = "shutdown"
	endTenants  = "tenants_changed" // for who is limited: they can have other trunks
)

// LiveCall is a call in progress. What is not known is null.
type LiveCall struct {
	CallUUID string    `json:"call_uuid"` // identifies the call in Aztarn
	CallID   string    `json:"call_id"`   // Call-ID of its first dialog
	State    string    `json:"state"`     // `trying`, `early`, `confirmed`, `terminating` or `failed`; `closed` when it ended
	Partial  bool      `json:"partial"`   // seen from the middle on
	FirstAt  time.Time `json:"first_at"`  // first message
	Caller   *string   `json:"caller"`    // user part of the From header
	Callee   *string   `json:"callee"`    // user part of the To header
	FromURI  *string   `json:"from_uri"`
	ToURI    *string   `json:"to_uri"`
	Src      *string   `json:"src"`      // first sender, as address:port
	Dst      *string   `json:"dst"`      // last receiver, as address:port
	NodeIDs  []string  `json:"node_ids"` // every node that observed it
	Messages int       `json:"messages"` // how many messages, retransmissions included
	Flows    int       `json:"flows"`    // how many media flows

	RTPFromCaller *LiveTotals `json:"rtp_from_caller"` // null while the direction is not known
	RTPFromCallee *LiveTotals `json:"rtp_from_callee"` // null while the direction is not known

	Whose

	Provisional []LiveFinding `json:"provisional"` // findings so far; those of the end of the call replace them

	Legs     *int `json:"legs"`      // how many legs its whole call has, this one included; null without linked legs
	LegsMore bool `json:"legs_more"` // there may be others
}

// LiveFinding is a finding of a call in progress. Only the rules about absent
// media are evaluated before the end.
type LiveFinding struct {
	Rule      string     `json:"rule"`
	Severity  string     `json:"severity"`  // `info`, `notice`, `warning` or `critical`
	Direction *string    `json:"direction"` // of the media that is missing, `from_caller` or `from_callee`; null for both
	Since     time.Time  `json:"since"`
	Until     *time.Time `json:"until"`     // null while it lasts
	Threshold Quantity   `json:"threshold"` // the minimum duration that applied
	// ID of the suppression that it falls under; then it gives the call no severity.
	SuppressedBy *string `json:"suppressed_by"`
}

// LiveTotals are the counters of one direction of a call in progress, from
// the node that saw most packets of it.
type LiveTotals struct {
	Packets uint64 `json:"packets"`
	Lost    uint64 `json:"lost"`
}

// LiveCalls is the answer of GET /live/calls.
type LiveCalls struct {
	Calls []LiveCall `json:"calls"` // the newest first
	More  bool       `json:"more"`  // there are more calls that match
}

// LiveBeat says that the connection is there.
type LiveBeat struct{}

// LiveGap says that events are missing.
type LiveGap struct {
	Lost *uint64 `json:"lost"` // how many; null after a reconnection
}

// LiveUpdate is a call that matches.
type LiveUpdate struct {
	Call   LiveCall    `json:"call"`
	Change *LiveChange `json:"change"` // null for a call that is new, or that was in progress when the stream began
}

// LiveChange is what changed since the last event of the call.
type LiveChange struct {
	Messages []LiveMessage `json:"messages"` // the new ones
	Counters *LiveCounters `json:"counters"` // null when they did not change
}

// LiveMessage is a new SIP message, without its text.
type LiveMessage struct {
	Seq         uint32    `json:"seq"`          // position in the call; a message that arrives late can move others
	Node        string    `json:"node"`         // the first that captured it
	CorrectedAt time.Time `json:"corrected_at"` // by the clock of the collector
	Method      *string   `json:"method"`       // of a request
	Status      *int      `json:"status"`       // of an answer
}

// LiveCounters are the totals of the media of a call, over every node.
type LiveCounters struct {
	Flows       int    `json:"flows"`
	Packets     uint64 `json:"packets"`
	Lost        uint64 `json:"lost"`
	RTCPReports int    `json:"rtcp_reports"`
}

// LiveReady says that the current calls were sent.
type LiveReady struct {
	Calls int `json:"calls"` // how many
}

// LiveClosed is a call that ended.
type LiveClosed struct {
	Call   LiveCall `json:"call"`
	Reason string   `json:"reason"` // as close_reason of a stored call
}

// LiveLinked is a link between a call that matches and another one that the
// subscriber may see.
type LiveLinked struct {
	CallUUID   string `json:"call_uuid"`
	Other      string `json:"other"`      // call_uuid of the other leg
	Method     string `json:"method"`     // the most certain that found it, as in GET /calls/{uuid}/group
	Kind       string `json:"kind"`       // `deterministic` or `probable`
	Confidence *int   `json:"confidence"` // percent, of a probable one
	State      string `json:"state"`      // `automatic`, `confirmed`, `rejected` or `withdrawn`; only with the first two they are legs of one call
}

// LiveLeft is a call that goes on but no longer matches.
type LiveLeft struct {
	CallUUID string `json:"call_uuid"`
}

// LiveEnd is the last event of a stream.
type LiveEnd struct {
	Reason string `json:"reason"` // `expired`, `revoked`, `renewed` or `permissions_changed` (the token), `disabled`, `deleted`, `withdrawn` (by its provider), `limits_changed` or `owner_stopped` (the person, or the owner of the token), `sign_out`, `idle`, `max` or `limit` (the session), `tenants_changed` (connect again), `max_duration` or `shutdown`
}

// event is an event of a stream, for its document.
type event struct {
	name, doc string
	data      any // zero value of its type
}

var liveEvents = []event{
	{"beat", "The connection is there. Every 2 seconds, and only for a request with a session of the web interface.", LiveBeat{}},
	{"gap", "Events are missing: ask for the calls again, or rely on those that follow.", LiveGap{}},
	{"call", "A call that matches: at the start one for each current call, then each new or changed one, at most once per second for a call.", LiveUpdate{}},
	{"ready", "The current calls were sent.", LiveReady{}},
	{"call_closed", "A call that matched ended.", LiveClosed{}},
	{"call_linked", "A call that matches was linked with another one, or its link changed.", LiveLinked{}},
	{"call_left", "A call goes on but no longer matches.", LiveLeft{}},
	{"end", "The stream is over.", LiveEnd{}},
}

func liveEndpoints(o *Options) []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	params := []param{{name: "q", doc: "The query, in the search language, with the fields of live calls."}}
	return []endpoint{
		{
			method: http.MethodGet, path: "/live/calls", doc: "The calls in progress that match, the newest first, at most 1,000.", rule: view,
			params: params, answer: LiveCalls{}, records: []accesslog.Action{accesslog.LiveSearch},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.LiveCalls(c.params.Get("q"))) },
		},
		{
			method: http.MethodGet, path: "/live/events", doc: "Follows the calls in progress that match, as Server-Sent Events.", rule: view,
			params: params, events: liveEvents, records: []accesslog.Action{accesslog.LiveSubscribe, accesslog.LiveEnd},
			serve: func(c *call) error { return follow(c, o) },
		},
	}
}

func liveCall(r *live.IndexRow, n correlation.Size, s *access.Scope) LiveCall {
	out := LiveCall{
		CallUUID: r.CallUUID, CallID: r.CallID, State: string(r.State), Partial: r.Partial, FirstAt: r.FirstAt.UTC(),
		Caller: text(r.Caller), Callee: text(r.Callee), FromURI: text(r.FromURI), ToURI: text(r.ToURI), Src: address(r.Src), Dst: address(r.Dst),
		NodeIDs: array(r.NodeIDs), Messages: r.Hops, Flows: r.Flows, RTPFromCaller: liveTotals(r.Media.FromCaller), RTPFromCallee: liveTotals(r.Media.FromCallee),
		Whose: whose(s, r.Places()), Provisional: liveFindings(r.Provisional),
	}
	out.Legs, out.LegsMore = legsOf(n)
	return out
}

func liveFindings(list []live.Provisional) []LiveFinding {
	out := make([]LiveFinding, len(list))
	for i, p := range list {
		origin := writeq.OriginDefault
		if p.Threshold.Set {
			origin = writeq.OriginSet
		}
		out[i] = LiveFinding{Rule: p.Rule, Severity: p.Severity, Direction: text(p.Direction), Since: p.Since.UTC(), Threshold: Quantity{p.Threshold.Value, p.Threshold.Unit, &origin}, SuppressedBy: text(p.SuppressedBy)}
		if p.Until != nil {
			out[i].Until = new(p.Until.UTC())
		}
	}
	return out
}

func liveTotals(t *live.Totals) *LiveTotals {
	if t == nil {
		return nil
	}
	return &LiveTotals{t.Packets, t.Lost}
}

func liveChange(e *live.Event) *LiveChange {
	if e.Type == live.CallStarted {
		return nil
	}
	out := &LiveChange{Messages: []LiveMessage{}}
	for _, h := range e.Hops {
		m := LiveMessage{Seq: h.Seq, Node: h.Node, CorrectedAt: h.CorrectedAt.UTC(), Method: text(h.Method)}
		if h.Status != 0 {
			m.Status = &h.Status
		}
		out.Messages = append(out.Messages, m)
	}
	if k := e.Counters; k != nil {
		out.Counters = &LiveCounters{k.Flows, k.Packets, k.Lost, k.RTCPReports}
	}
	return out
}

// sse writes an event. With an id, a client that connects again names it.
func sse(name string, id uint64, data any) []byte {
	b, err := json.Marshal(data)
	if err != nil {
		panic(err) // only types of this file
	}
	out := make([]byte, 0, len(b)+64)
	if id > 0 {
		out = append(strconv.AppendUint(append(out, "id: "...), id, 10), '\n')
	}
	out = append(append(append(out, "event: "...), name...), "\ndata: "...)
	return append(append(out, b...), "\n\n"...)
}

// encoded writes an event. Every subscriber without limits gets it alike;
// for the others, the legs and names are those within their scope.
func encoded(hub *live.Hub, s access.Scope, e *live.Event) []byte {
	write := func(e *live.Event) []byte {
		if e.Linked != nil {
			return encodeLive(e, correlation.Size{}, &s)
		}
		return encodeLive(e, hub.Sizes([]*live.IndexRow{e.Row}, s)[e.CallUUID], &s)
	}
	if s.All() || e.Linked != nil {
		return e.Encoded(write)
	}
	return write(e)
}

func encodeLive(e *live.Event, n correlation.Size, s *access.Scope) []byte {
	if l := e.Linked; l != nil {
		return sse("call_linked", e.Seq, LiveLinked{e.CallUUID, l.Other, l.Method, l.Kind, percent(l.Confidence), l.State})
	}
	if e.Type == live.CallClosed {
		return sse("call_closed", e.Seq, LiveClosed{liveCall(e.Row, n, s), e.Reason})
	}
	return sse("call", e.Seq, LiveUpdate{liveCall(e.Row, n, s), liveChange(e)})
}

// streams are those that are open.
type streams struct {
	mu   sync.Mutex
	open map[*liveStream]struct{}
	stop bool
}

// liveStream is the connection of a subscriber.
type liveStream struct {
	who     *access.Identity
	session string // ID, or empty
	control *http.ResponseController
	to      http.ResponseWriter
	buffer  *bufio.Writer
	over    chan struct{} // closed when it has to end

	mu     sync.Mutex
	reason string
	done   bool // the connection is no longer ours
	at     time.Time
}

// add counts a stream within the limits.
func (s *Server) addStream(c *Caller, w http.ResponseWriter) (*liveStream, error) {
	cfg := s.o.Config()
	s.streams.mu.Lock()
	defer s.streams.mu.Unlock()
	mine := 0
	for x := range s.streams.open {
		if x.who.Kind == c.who.Kind && x.who.ID == c.who.ID {
			mine++
		}
	}
	if len(s.streams.open) >= cfg.MaxStreams || mine >= cfg.MaxStreamsPerIdentity {
		return nil, errcode.New(errcode.APITooManyStreams)
	}
	st := &liveStream{who: c.who, session: c.session, control: http.NewResponseController(w), to: w, over: make(chan struct{})}
	st.buffer = bufio.NewWriterSize(st, streamBuffer)
	if s.streams.stop {
		st.end(endShutdown)
	}
	s.streams.open[st] = struct{}{}
	s.o.Metrics.Gauge("collector_api_streams").Set(float64(len(s.streams.open)))
	return st, nil
}

func (s *Server) removeStream(st *liveStream) {
	st.mu.Lock()
	st.done = true
	st.mu.Unlock()
	s.streams.mu.Lock()
	defer s.streams.mu.Unlock()
	delete(s.streams.open, st)
	s.o.Metrics.Gauge("collector_api_streams").Set(float64(len(s.streams.open)))
}

// EndStreams ends the streams of an identity and returns how many there were.
func (s *Server) EndStreams(who access.Ref, why access.TokenState) int {
	return s.endStreams(string(why), func(st *liveStream) bool { return st.who.Ref() == who })
}

// EndSession ends the streams of a session.
func (s *Server) EndSession(id string, why session.Reason) {
	s.endStreams(string(why), func(st *liveStream) bool { return st.session == id })
}

func (s *Server) endStreams(why string, which func(*liveStream) bool) int {
	s.streams.mu.Lock()
	defer s.streams.mu.Unlock()
	n := 0
	for st := range s.streams.open {
		if which(st) {
			st.end(why)
			n++
		}
	}
	return n
}

// stopStreams ends every stream, and those that still begin.
func (s *Server) stopStreams() {
	s.streams.mu.Lock()
	s.streams.stop = true
	s.streams.mu.Unlock()
	s.endStreams(endShutdown, func(*liveStream) bool { return true })
}

// end tells the stream to end. A write that waits for a slow reader does not
// delay it much.
func (st *liveStream) end(why string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.reason != "" || st.done {
		return
	}
	st.reason = why
	_ = st.control.SetWriteDeadline(time.Now().Add(writeEnd))
	close(st.over)
}

// ending returns why the stream has to end, if it has to.
func (st *liveStream) ending() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.reason
}

// Write sends to the connection within the time of an event.
func (st *liveStream) Write(b []byte) (int, error) {
	st.extend()
	return st.to.Write(b)
}

// flush leaves nothing in a buffer.
func (st *liveStream) flush() error {
	if err := st.buffer.Flush(); err != nil {
		return err
	}
	st.extend()
	return st.control.Flush()
}

// extend gives the next write its time.
func (st *liveStream) extend() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if now := time.Now(); st.reason == "" && now.Sub(st.at) > time.Second {
		st.at = now
		_ = st.control.SetWriteDeadline(now.Add(writeEvent))
	}
}

// send writes, and with flush at once.
func (st *liveStream) send(b []byte, flush bool) error {
	if _, err := st.buffer.Write(b); err != nil || !flush {
		return err
	}
	return st.flush()
}

// stream answers with a live stream of the calls that match text, within
// the limits of streams and with its records. join subscribes to what send
// then sends; began is called when nothing can refuse it any more.
func (c *Caller) stream(w http.ResponseWriter, text string, join func(*query.Query, access.Scope) (leave func(), err error), began func(), send func(*liveStream) error) error {
	q, err := c.liveQuery(text)
	object := &accesslog.Object{Query: &text}
	var st *liveStream
	if err == nil {
		st, err = c.s.addStream(c, w)
	}
	if err == nil {
		defer c.s.removeStream(st)
		var leave func()
		if leave, err = join(q, c.scope); err == nil {
			defer leave()
		}
	}
	// A token or session that ended before the stream was counted did not end
	// it.
	if err == nil && !c.current() {
		err = errcode.New(errcode.APIUnauthenticated)
	}
	if err := c.recordOutcome(accesslog.Record{Action: accesslog.LiveSubscribe, Object: object}, err); err != nil {
		return err
	}
	defer func() {
		if err := c.record(accesslog.Record{Action: accesslog.LiveEnd, Object: object}); err != nil {
			c.s.o.Log.Error("the end of a live stream was not recorded", "request_id", c.id, "error", err)
		}
	}()
	began()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("X-Accel-Buffering", "no") // a proxy that collects events delays them
	w.WriteHeader(http.StatusOK)
	if err := send(st); err != nil && !errors.Is(err, errOver) {
		c.s.o.Log.Debug("a live stream was cut", "request_id", c.id, "error", err)
	}
	return nil // what was sent stands: each event is whole
}

// follow answers GET /live/events.
func follow(c *call, o *Options) error {
	var sub *live.Subscription
	var q *query.Query
	return c.stream(c.w, c.params.Get("q"), func(asked *query.Query, s access.Scope) (func(), error) {
		var err error
		q = asked
		if sub, err = o.Live.Subscribe(q, s); err != nil {
			return nil, errcode.Wrap(errcode.APITooManyStreams, err)
		}
		return sub.Close, nil
	}, func() {
		c.timer.Stop()
		c.status, c.answered = http.StatusOK, c.s.o.Clock.Now()
	}, func(st *liveStream) error { return c.follow(st, sub, o.Live, q) })
}

// Feed is what a live stream of a page sends.
type Feed interface {
	Wake() <-chan struct{} // tells that Next has something
	Next() []byte          // whole events, or nothing
	Close()
}

// feed sends what a Feed has until the stream has to end.
func (c *Caller) feed(st *liveStream, gone <-chan struct{}, f Feed) error {
	clk := c.s.o.Clock
	beat, longest := clk.NewTicker(pulse), clk.NewTimer(c.s.o.Config().StreamMax.D())
	defer beat.Stop()
	defer longest.Stop()
	for {
		var err error
		select {
		case <-st.over:
			_ = st.send(sse("end", 0, LiveEnd{st.ending()}), true)
			return errOver
		case <-longest.C():
			st.end(endDuration)
		case <-gone:
			return errOver
		case <-beat.C():
			err = st.send(sse("beat", 0, LiveBeat{}), true)
		case <-f.Wake():
			if b := f.Next(); len(b) > 0 && st.ending() == "" {
				err = st.send(b, true)
			}
		}
		if err != nil {
			return err
		}
	}
}

var errOver = errors.New("api: the stream is over")

// seen are the calls sent at the start, with their revision, until the
// events that crossed with them have passed.
type seen struct {
	before, after uint64
	revs          map[string]uint64
}

// crossed tells whether the subscriber already has what an event says, or
// never heard of its call.
func (s *seen) crossed(e *live.Event, left bool) bool {
	if s.revs == nil {
		return false
	}
	if e.Seq > s.after {
		s.revs = nil
		return false
	}
	rev, known := s.revs[e.CallUUID]
	switch {
	case e.Seq <= s.before:
		return true
	case e.Type == live.CallClosed:
		return !known
	case left:
		return !known || e.Row.Rev <= rev
	case known && e.Row.Rev <= rev:
		return true
	}
	s.revs[e.CallUUID] = e.Row.Rev
	return false
}

func (c *call) follow(st *liveStream, sub *live.Subscription, hub *live.Hub, q *query.Query) error {
	if c.r.Header.Get("Last-Event-ID") != "" {
		if err := st.send(sse("gap", 0, LiveGap{}), false); err != nil {
			return err
		}
	}
	start := seen{before: hub.Seq()}
	rows := hub.Current(q, c.scope)
	start.after, start.revs = hub.Seq(), make(map[string]uint64, len(rows))
	sizes := hub.Sizes(rows, c.scope)
	for _, r := range rows {
		if st.ending() != "" {
			break
		}
		start.revs[r.CallUUID] = r.Rev
		if err := st.send(sse("call", start.before, LiveUpdate{Call: liveCall(r, sizes[r.CallUUID], &c.scope)}), false); err != nil {
			return err
		}
	}
	n := len(rows)
	rows = nil
	if st.ending() == "" {
		if err := st.send(sse("ready", start.before, LiveReady{n}), true); err != nil {
			return err
		}
	}

	// A page has to notice a silent connection, and does not see comments.
	every, sign := heartbeat, []byte(":\n\n")
	if c.session != "" {
		every, sign = pulse, sse("beat", 0, LiveBeat{})
	}
	clk := c.s.o.Clock
	beat, longest := clk.NewTicker(every), clk.NewTimer(c.s.o.Config().StreamMax.D())
	defer beat.Stop()
	defer longest.Stop()
	pause := time.NewTimer(0)
	defer pause.Stop()
	var events <-chan live.Delivery // nil while events are collected
	for {
		var err error
		select {
		case <-st.over:
			_ = st.send(sse("end", 0, LiveEnd{st.ending()}), true)
			return errOver
		case <-longest.C():
			st.end(endDuration)
		case <-c.r.Context().Done():
			return errOver
		case <-beat.C():
			err = st.send(sign, true)
		case <-pause.C:
			events = sub.C
		case d := <-events:
			if lost := sub.Lost(); lost > 0 {
				err = st.send(sse("gap", 0, LiveGap{&lost}), false)
			}
			for more := len(sub.C); ; more-- {
				if err == nil {
					err = st.deliver(&start, hub, c.scope, d)
				}
				if err != nil || more == 0 || st.ending() != "" {
					break
				}
				d = <-sub.C
			}
			if err == nil && st.ending() == "" {
				err = st.flush()
			}
			events = nil
			pause.Reset(gather * time.Duration(min(cap(sub.C), gatherRing)) / gatherRing)
		}
		if err != nil {
			return err
		}
	}
}

func (st *liveStream) deliver(start *seen, hub *live.Hub, s access.Scope, d live.Delivery) error {
	switch {
	case d.Type == live.Gap:
		return st.send(sse("gap", 0, LiveGap{&d.Lost}), false)
	case d.Linked != nil:
		return st.send(encoded(hub, s, d.Event), false)
	case d.Row == nil || start.crossed(d.Event, d.Left):
		return nil
	case d.Left:
		return st.send(sse("call_left", d.Seq, LiveLeft{d.CallUUID}), false)
	}
	return st.send(encoded(hub, s, d.Event), false)
}
