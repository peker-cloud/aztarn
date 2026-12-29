// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/access/places"
)

// Reason says why a method did not evaluate a leg.
type Reason string

// The reasons (contracts/methods.md).
const (
	Disabled     Reason = "disabled"
	Encrypted    Reason = "encrypted"
	Transcoded   Reason = "transcoded"
	NoMedia      Reason = "no_media"
	Silence      Reason = "silence"
	NoCommonNode Reason = "no_common_node"
	Clock        Reason = "clock"
	Limit        Reason = "limit"
	Ambiguous    Reason = "ambiguous"
	SharedValue  Reason = "shared_value"
	SourceDown   Reason = "source_down"
	NotEnough    Reason = "not_enough_signals"
	Pressure     Reason = "pressure"
)

// LowerScore is only a reason to withdraw a link: with what was observed
// later, its legs resemble each other less than the score that is set.
const LowerScore Reason = "lower_score"

// Reasons lists every reason.
var Reasons = []Reason{Disabled, Encrypted, Transcoded, NoMedia, Silence, NoCommonNode, Clock, Limit, Ambiguous, SharedValue, SourceDown, NotEnough, Pressure}

// Results of a method for a leg.
const (
	Linked       = "linked"
	None         = "none"
	NotEvaluated = "not_evaluated"
)

// Outcome is what a leg says of a method.
type Outcome struct {
	Method Method
	Result string
	Reason Reason // only of NotEvaluated
}

// ChangeKind says what a Change is.
type ChangeKind int

// The changes.
const (
	// Found: a link that did not join its legs before.
	Found ChangeKind = iota + 1
	// Gone: a link that does not join its legs any more.
	Gone
	// Row: the side of a link that has to be stored, as it is now.
	Row
	// SetAside: a value of a header turned out to be shared by several calls.
	SetAside
	// Memory: legs or hashes left before their time.
	Memory
)

// Change is something that whoever stores and shows the links must know.
type Change struct {
	Kind   ChangeKind
	Link   Link
	Side   int              // of Row: 0 for Link.A
	Places [2]places.Places // of Found and Gone: where each leg was
	Value  Value
}

// Counter counts by the name of a metric and its labels.
type Counter func(metric string, labels ...string)

// Options of an Engine.
type Options struct {
	Settings Settings
	Window   time.Duration // for how long a leg that closed is compared
	MaxBytes int64
	Count    Counter
	// Took is told how long the comparison of a summary took.
	Took func(time.Duration)
}

// Engine has the legs in progress and those that closed a moment ago, and
// finds the links between them. Every method can be called at any time; none
// waits for anything but another call, and each takes microseconds.
type Engine struct {
	mu   sync.Mutex
	o    Options
	legs map[ID]*member
	// byCallID has more than one leg when a Call-ID was used again.
	byCallID map[string][]*member
	closed   []*member // by when they closed
	bytes    int64
	values   values
	prints   prints
	hosts    hosts
	moments  moments
	mark     uint64               // of the last comparison by similarity
	waiting  map[string][]*member // legs whose Replaces names a Call-ID that is not known yet
	given    givens
	changes  []Change
	version  atomic.Uint64 // of the links that join legs

	lostMu sync.Mutex
	lost   map[ID]int64 // legs of which a summary was dropped, and when
}

// member is a leg in the engine.
type member struct {
	Leg
	read     uint32 // the last INVITE that was read
	ended    bool
	closedAt int64
	values   []*value
	replaces []replaced
	links    []*link
	reasons  map[Method]Reason
	prints   []*print // of the last seconds
	heard    int      // different payloads of its longest fingerprint
	leftOut  bool     // a node did not look at every stream in progress
	// sourceDown: a platform was not connected at some moment of the call.
	sourceDown bool
	mark       uint64 // the last comparison that took it
	size       int64
}

// link is a Link with what was said of it.
type link struct {
	Link
	closed [2]bool  // the leg of each side closed
	told   [2]int32 // the day of the leg of each side in the row of the other one
}

// NewEngine returns an empty engine.
func NewEngine(o Options) *Engine {
	if o.Count == nil {
		o.Count = func(string, ...string) {}
	}
	if o.Took == nil {
		o.Took = func(time.Duration) {}
	}
	e := &Engine{o: o, lost: map[ID]int64{}, hosts: newHosts()}
	e.hosts.define(o.Settings.Hosts)
	e.empty()
	return e
}

func (e *Engine) empty() {
	e.legs, e.byCallID, e.waiting, e.values = map[ID]*member{}, map[string][]*member{}, map[string][]*member{}, newValues()
	e.closed, e.bytes = nil, 0
	e.prints = prints{byHash: map[uint64][]*print{}}
	e.hosts.legs = map[netip.Addr]map[*member]struct{}{}
	e.moments = moments{}
	e.given.empty()
}

// Reset forgets every leg: nobody feeds the engine any more.
func (e *Engine) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.empty()
	e.version.Add(1)
}

// Set changes the settings and the bounds. What was found stays.
func (e *Engine) Set(s Settings, window time.Duration, maxBytes int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.o.Settings, e.o.Window, e.o.MaxBytes = s, window, maxBytes
	e.hosts.define(s.Hosts)
}

func (e *Engine) on(m Method) bool { return !e.o.Settings.Off[m] }

// Handle takes what is known of a leg now. Everything that it says is
// compared at once, so that a link exists while the calls go on.
func (e *Engine) Handle(l *Leg, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.legs[l.ID]
	switch {
	case x == nil && l.Discarded:
		return
	case x == nil:
		x = &member{reasons: map[Method]Reason{}}
		x.Leg.ID, x.Leg.CallID = l.ID, l.CallID
		e.legs[l.ID] = x
		e.byCallID[l.CallID] = append(e.byCallID[l.CallID], x)
	case x.Closed:
		return // the last word was said
	}
	answer, end := x.Answer, x.End
	e.update(x, l)
	if !l.Discarded {
		e.read(x, l, now)
		e.replace(x, now)
		e.expect(x, now)
		e.hear(x, l.Prints, now)
		if e.on(BySimilarity) && (x.Answer != answer || x.End != end || l.Closed) {
			e.resemble(x, now)
		}
		e.ends(x, l.Closed)
	}
	if l.Closed || l.Discarded {
		e.close(x, l.Discarded, now)
	}
	e.trim()
}

// update keeps what a summary says; the messages are read and forgotten.
func (e *Engine) update(x *member, l *Leg) {
	refer := x.Refer
	e.hosts.remove(x)
	e.moments.remove(x)
	x.Leg = *l
	e.hosts.place(x)
	if e.on(BySimilarity) {
		e.moments.place(x)
	}
	x.Invites, x.Prints = nil, nil
	x.Closed = false // close does it
	if refer == 0 && x.Refer != 0 {
		e.transfers(x)
		for _, k := range x.links {
			if y := e.legs[k.Other(x.ID).ID]; y != nil && k.State.Joins() {
				e.transfers(y)
			}
		}
	}
	e.weigh(x)
}

// transfers marks the links of a leg that a REFER explains, when the REFER or
// the link with the leg that has it is known after them.
func (e *Engine) transfers(x *member) {
	for _, k := range x.links {
		if !k.Transfer && k.State.Joins() && e.moved(k) {
			k.Transfer = true
			e.rows(k)
		}
	}
}

// referred is how soon after a REFER the leg that it asked for begins.
const referred = 32 * time.Second

// moved tells whether a REFER in one leg came before the other one began, or
// a REFER in the leg on the other side of the server, just before: B
// transfers A to C, and the link is between A and C.
func (e *Engine) moved(k *link) bool {
	for _, r := range [2][2]Ref{{k.A, k.B}, {k.B, k.A}} {
		x := e.legs[r[0].ID]
		if x == nil {
			continue
		}
		if x.Refer != 0 && x.Refer < r[1].Start {
			return true
		}
		for _, o := range x.links {
			y := e.legs[o.Other(x.ID).ID]
			if o == k || y == nil || !o.State.Joins() || y.Refer == 0 {
				continue
			}
			if d := time.Duration(r[1].Start - y.Refer); d > 0 && d <= referred {
				return true
			}
		}
	}
	return false
}

// Approximate sizes in bytes.
const (
	legSize   = 680
	flowSize  = 120
	linkSize  = 500
	valueSize = 160
)

func (e *Engine) weigh(x *member) {
	pauses := 0
	for i := range x.Flows {
		pauses += len(x.Flows[i].Silences)
	}
	n := int64(16*pauses + legSize + 2*len(x.CallID) + flowSize*len(x.Flows) + linkSize*len(x.links) + 64*len(x.Dialogs) + 32*len(x.Nodes))
	e.bytes += n - x.size
	x.size = n
}

// join links two legs, or adds evidence to their link. The other one may
// have left the memory already: it is stored then.
func (e *Engine) join(x *member, other Ref, ev Evidence, confidence int, transfer bool, now time.Time) *link {
	if other.ID == x.ID || other.CallID == x.CallID {
		return nil // one Call-ID is one call
	}
	y := e.legs[other.ID]
	if k := x.link(other.ID); k != nil {
		if k.State == Withdrawn {
			k.Evidence, k.State = nil, Automatic
			k.Add(&ev, confidence)
			k.FoundAt, k.Transfer = now, transfer || e.moved(k)
			e.found(k)
			e.explain(x, y)
		} else if k.Add(&ev, confidence) {
			k.Transfer = k.Transfer || transfer
			e.rows(k)
		}
		return k
	}
	if e.reach(x)+e.reach(y) > MaxGroup {
		x.reasons[ev.Method] = Limit
		e.o.Count("collector_correlation_dropped_total", "group")
		return nil
	}
	k := &link{Link: Link{A: other, B: x.ref(), State: Automatic, FoundAt: now}}
	if k.B.Before(k.A) {
		k.A, k.B = k.B, k.A
	}
	k.Add(&ev, confidence)
	x.links = append(x.links, k)
	e.weigh(x)
	k.closed[k.side(x.ID)] = x.Closed
	if y != nil {
		k.closed[k.side(y.ID)] = y.Closed // it was stored before the link was found
		y.links = append(y.links, k)
		e.weigh(y)
	} else {
		k.closed[k.side(other.ID)] = true
	}
	k.Transfer = transfer || e.moved(k)
	e.found(k)
	e.explain(x, y)
	return k
}

// explain looks at the other links of two legs that were joined, when one of
// them has a REFER.
func (e *Engine) explain(x, y *member) {
	if y == nil {
		return
	}
	if y.Refer != 0 {
		e.transfers(x)
	}
	if x.Refer != 0 {
		e.transfers(y)
	}
}

func (m *member) link(id ID) *link {
	for _, k := range m.links {
		if k.Other(m.ID).ID == id {
			return k
		}
	}
	return nil
}

// reach is the number of legs of a group, as far as the memory has them.
func (e *Engine) reach(x *member) int {
	if x == nil {
		return 1
	}
	seen, todo := map[ID]bool{x.ID: true}, []*member{x}
	for len(todo) > 0 && len(seen) <= MaxGroup {
		m := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, k := range m.links {
			o := k.Other(m.ID).ID
			if !k.State.Joins() || seen[o] {
				continue
			}
			seen[o] = true
			if y := e.legs[o]; y != nil {
				todo = append(todo, y)
			}
		}
	}
	return len(seen)
}

func (e *Engine) found(k *link) {
	e.version.Add(1)
	e.o.Count("collector_links_total", string(k.Method()))
	e.changes = append(e.changes, Change{Kind: Found, Link: k.Link, Places: e.places(k)})
	e.rows(k)
}

func (e *Engine) places(k *link) (out [2]places.Places) {
	for i, r := range []Ref{k.A, k.B} {
		if x := e.legs[r.ID]; x != nil {
			out[i] = x.Places()
		}
	}
	return out
}

// rows says again the sides whose leg is stored.
func (e *Engine) rows(k *link) {
	for side := range k.closed {
		e.row(k, side)
	}
}

func (e *Engine) row(k *link, side int) {
	if !k.closed[side] {
		return
	}
	other := &k.B
	if side == 1 {
		other = &k.A
	}
	k.told[1-side] = other.Day
	e.changes = append(e.changes, Change{Kind: Row, Link: k.Link, Side: side})
}

// close keeps a leg for the window. Its links can be stored now, with the
// day that it has at last.
func (e *Engine) close(x *member, discarded bool, now time.Time) {
	x.Closed, x.closedAt = true, now.UnixNano()
	x.sourceDown = x.sourceDown || e.given.down
	if discarded {
		for _, k := range slices.Clone(x.links) {
			k.closed[k.side(x.ID)] = false
			if k.State.Joins() {
				e.withdraw(k, "") // nothing of it is stored
			}
			if y := e.legs[k.Other(x.ID).ID]; y != nil {
				y.links = slices.DeleteFunc(y.links, func(o *link) bool { return o == k })
				e.weigh(y)
			}
		}
		e.values.discard(x)
		e.remove(x)
		return
	}
	for _, o := range e.outcomes(x) {
		if o.Result == NotEvaluated && o.Reason != Disabled {
			e.o.Count("collector_correlation_not_evaluated_total", string(o.Method), string(o.Reason))
		}
	}
	for _, k := range x.links {
		side := k.side(x.ID)
		r := &k.A
		if side == 1 {
			r = &k.B
		}
		r.Day, k.closed[side] = x.Day, true
		e.row(k, side)
		if k.closed[1-side] && k.told[side] != x.Day {
			e.row(k, 1-side)
		}
	}
	e.closed = append(e.closed, x)
}

// withdraw takes back a link, and says why.
func (e *Engine) withdraw(k *link, why Reason) {
	method := k.Method()
	k.State = Withdrawn
	k.Evidence = slices.Clone(k.Evidence) // others can have the ones of before
	k.Evidence[0].Withdrawn = why
	e.version.Add(1)
	e.o.Count("collector_links_withdrawn_total", string(method))
	e.changes = append(e.changes, Change{Kind: Gone, Link: k.Link, Places: e.places(k)})
	e.rows(k)
}

func (e *Engine) remove(x *member) {
	delete(e.legs, x.ID)
	list := slices.DeleteFunc(e.byCallID[x.CallID], func(m *member) bool { return m == x })
	if len(list) == 0 {
		delete(e.byCallID, x.CallID)
	} else {
		e.byCallID[x.CallID] = list
	}
	e.unwait(x)
	for len(x.prints) > 0 {
		e.prints.drop(x.prints[0])
	}
	e.hosts.remove(x)
	e.moments.remove(x)
	e.bytes -= x.size
	x.size = 0
}

// trim frees the oldest legs that closed while there are too many.
func (e *Engine) trim() {
	n, hashes := 0, false
	for e.bytes+e.prints.bytes > e.o.MaxBytes && e.prints.first() {
		hashes = true
	}
	if hashes {
		e.o.Count("collector_correlation_dropped_total", "hashes")
	}
	for n < len(e.closed) && e.bytes > e.o.MaxBytes {
		e.remove(e.closed[n])
		n++
		e.o.Count("collector_correlation_dropped_total", "memory")
	}
	if n > 0 {
		e.closed = slices.Delete(e.closed, 0, n)
	}
	if n > 0 || hashes {
		e.changes = append(e.changes, Change{Kind: Memory})
	}
}

// Tick lets go what is not compared any more.
func (e *Engine) Tick(now time.Time) {
	e.mu.Lock()
	n := 0
	for limit := now.Add(-e.o.Window).UnixNano(); n < len(e.closed) && e.closed[n].closedAt <= limit; n++ {
		e.remove(e.closed[n])
	}
	e.closed = slices.Delete(e.closed, 0, n)
	e.values.expire(now)
	e.prints.expire(now)
	e.expireGiven(now)
	e.mu.Unlock()

	e.lostMu.Lock()
	defer e.lostMu.Unlock()
	for id, at := range e.lost {
		if at < now.Add(-valueLife).UnixNano() {
			delete(e.lost, id)
		}
	}
}

// Take returns what changed since the last time.
func (e *Engine) Take() []Change {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.changes
	e.changes = nil
	return out
}

// maxLost bounds the legs that are known to have lost a summary.
const maxLost = 65_536

// Lost says that a summary of a leg was dropped, so that no method claims
// that it looked and found nothing.
func (e *Engine) Lost(id ID, now time.Time) {
	e.lostMu.Lock()
	defer e.lostMu.Unlock()
	if len(e.lost) < maxLost {
		e.lost[id] = now.UnixNano()
	}
}

// Outcomes says what each method did with a leg, in the order of Methods.
func (e *Engine) Outcomes(id ID) []Outcome {
	e.lostMu.Lock()
	_, lost := e.lost[id]
	e.lostMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.legs[id]
	if x == nil {
		x, lost = &member{}, true // its first summary did not arrive yet
	}
	out := e.outcomes(x)
	for i := range out {
		if lost && out[i].Result == None {
			out[i].Result, out[i].Reason = NotEvaluated, Pressure
		}
	}
	return out
}

func (e *Engine) outcomes(x *member) []Outcome {
	out := make([]Outcome, len(Methods))
	for i, m := range Methods {
		o := Outcome{Method: m, Result: None}
		switch reason, ok := x.reasons[m]; {
		case slices.ContainsFunc(x.links, func(k *link) bool {
			return k.State.Joins() && slices.ContainsFunc(k.Evidence, func(ev Evidence) bool { return ev.Method == m })
		}):
			o.Result = Linked
		case !e.on(m) || m == ByPlatform && e.given.platforms == 0:
			o.Result, o.Reason = NotEvaluated, Disabled
		case ok:
			o.Result, o.Reason = NotEvaluated, reason
		case m == ByPlatform && (x.sourceDown || !x.Closed && e.given.down):
			o.Result, o.Reason = NotEvaluated, SourceDown
		case m == ByFingerprint:
			if reason := e.unheard(x); reason != "" {
				o.Result, o.Reason = NotEvaluated, reason
			}
		}
		out[i] = o
	}
	return out
}

// Links returns those of some legs, whatever their state, each one once.
func (e *Engine) Links(refs []Ref) ([]Link, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Link
	for i, r := range refs {
		x := e.legs[r.ID]
		if x == nil {
			continue
		}
		for _, k := range x.links {
			o := k.Other(r.ID)
			if e.legs[o.ID] != nil && slices.ContainsFunc(refs[:i], func(r Ref) bool { return r.ID == o.ID }) {
				continue
			}
			out = append(out, k.Link)
		}
	}
	return out, nil
}

// Known tells whether the memory has a link between two legs.
func (e *Engine) Known(a, b ID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.between(a, b) != nil
}

// Review sets what a person said of a link that is stored already, nil to
// undo it. A link that is not in memory is not compared any more either.
func (e *Engine) Review(a, b ID, s State, r *Review) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if k := e.between(a, b); k != nil {
		k.State, k.Review = s, r
		e.version.Add(1)
	}
}

// Reviewed returns a link as it is now.
func (e *Engine) Reviewed(a, b ID) (Link, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if k := e.between(a, b); k != nil {
		return k.Link, true
	}
	return Link{}, false
}

func (e *Engine) between(a, b ID) *link {
	for _, p := range [2][2]ID{{a, b}, {b, a}} {
		if x := e.legs[p[0]]; x != nil {
			if k := x.link(p[1]); k != nil {
				return k
			}
		}
	}
	return nil
}

// Stats is what the engine holds.
type Stats struct {
	Legs     int
	Bytes    int64
	SetAside int // values
}

// Stats returns what the engine holds now.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Stats{Legs: len(e.legs), Bytes: e.bytes + e.values.bytes + e.prints.bytes, SetAside: e.values.aside}
}
