// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ladder"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// maxFlow is the most messages of a page of a flow.
const maxFlow = 200

// CallGroup is the answer of GET /calls/{uuid}/group.
type CallGroup struct {
	Group   *Group          `json:"group"`   // null without links
	Methods []MethodOutcome `json:"methods"` // what each method did with this call until it closed; null when its detail has expired
}

// Group is a whole call: the legs that links join.
type Group struct {
	ID          *string `json:"id"`           // call_uuid of its first leg within reach; the same from every leg
	More        bool    `json:"more"`         // the limit of 64 legs was reached
	LegsHidden  int     `json:"legs_hidden"`  // legs that only nodes out of reach observed
	LegsExpired int     `json:"legs_expired"` // legs that are not stored any more
	Legs        []Leg   `json:"legs"`         // by their start
	Links       []Link  `json:"links"`
}

// Leg is a call of a group. What is not known is null.
type Leg struct {
	CallUUID    string    `json:"call_uuid"`
	CallID      string    `json:"call_id"`
	Open        bool      `json:"open"`  // it is the call of the request
	State       string    `json:"state"` // `live`, `closing` or `stored`
	Caller      *string   `json:"caller"`
	Callee      *string   `json:"callee"`
	Src         *string   `json:"src"` // first sender, as address:port
	Dst         *string   `json:"dst"` // last receiver, as address:port
	NodeIDs     []string  `json:"node_ids"`
	StartedAt   time.Time `json:"started_at"`
	DurationMS  *int64    `json:"duration_ms"` // from the answer to the end
	FinalStatus *int      `json:"final_status"`
	Outcome     *string   `json:"outcome"`    // `answered`, or the final status
	Kind        *string   `json:"kind"`       // how sure it is by the links from the call of the request: `deterministic` or `probable`; null for that call
	Confidence  *int      `json:"confidence"` // percent, of a probable one: that of the weakest link on the way
	Transfer    bool      `json:"transfer"`   // it comes from a transfer
}

// Link joins two legs.
type Link struct {
	Legs       []string       `json:"legs"`       // call_uuid of both; the first one started first
	Method     string         `json:"method"`     // `header`, `replaces`, `platform`, `external`, `media_fingerprint` or `similarity`
	Kind       string         `json:"kind"`       // `deterministic` or `probable`
	Confidence *int           `json:"confidence"` // percent, of a probable one
	Transfer   bool           `json:"transfer"`
	State      string         `json:"state"`    // `automatic`, `confirmed`, `rejected` or `withdrawn`
	Evidence   []LinkEvidence `json:"evidence"` // of every method that found it, the most certain first
	FoundAt    time.Time      `json:"found_at"`
	Review     *LinkReview    `json:"review"` // null when nobody reviewed it
}

// LinkReview is the last thing that a person said about a link.
type LinkReview struct {
	By   string    `json:"by"`
	At   time.Time `json:"at"`
	Note *string   `json:"note"`
}

// LinkEvidence is what a method saw. The fields that it does not have are
// null, and its lists are empty.
type LinkEvidence struct {
	Method     string       `json:"method"`
	Header     *string      `json:"header"`      // of `header`
	Value      *string      `json:"value"`       // of that header
	Messages   []uint32     `json:"messages"`    // where it was, by seq, in the first leg and in the second
	Message    *uint32      `json:"message"`     // of `replaces`: that with the Replaces, in the new leg
	CallID     *string      `json:"call_id"`     // of `replaces`: that it names; of `header`: when the value is the Call-ID of a leg
	Source     *string      `json:"source"`      // of `platform` and `external`: who said it
	Basis      *string      `json:"basis"`       // of `platform`: what joins the channels there
	At         *time.Time   `json:"at"`          // of `platform` and `external`
	Host       *string      `json:"host"`        // of `media_fingerprint` and `similarity`: through which both legs pass
	Nodes      []string     `json:"nodes"`       // that observed the media
	Equal      *int         `json:"equal"`       // payloads that are in both legs
	Compared   *int         `json:"compared"`    // payloads that both could share
	DelayMS    *int64       `json:"delay_ms"`    // of the media between the legs
	InProgress *bool        `json:"in_progress"` // of `media_fingerprint`: found by comparing calls that already went on
	Score      *int         `json:"score"`       // of `similarity`, percent
	NextBest   *int         `json:"next_best"`   // score of the next candidate
	Signals    []LinkSignal `json:"signals"`     // of `similarity`
	Version    *int64       `json:"version"`     // of the definitions with its weights
	Withdrawn  *string      `json:"withdrawn"`   // why the link was withdrawn: `shared_value`, `ambiguous` (another leg resembles as much or more), `lower_score` or `not_enough_signals`
}

// LinkSignal is one part of a similarity.
type LinkSignal struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value"` // from 0 to 1; null when it was not observed
}

// MethodOutcome is what a method did with a call.
type MethodOutcome struct {
	Method string  `json:"method"`
	Result string  `json:"result"` // `linked`, `none` or `not_evaluated`
	Reason *string `json:"reason"` // why it was not evaluated
}

// GroupFlow is the answer of GET /calls/{uuid}/group/flow.
type GroupFlow struct {
	Legs                []string        `json:"legs"`                  // call_uuid of those in the flow, by their start
	OrderBetweenLegs    string          `json:"order_between_legs"`    // `corrected_time`; inside a leg the order is that of SIP
	LargestCorrectionUS int64           `json:"largest_correction_us"` // of the clocks in use: how far the order between legs could be from the real one
	WithoutDetail       []string        `json:"without_detail"`        // legs whose messages have expired
	Corrections         []LegCorrection `json:"corrections"`           // of the clocks, for each leg
	Total               int             `json:"total"`                 // messages of all pages
	Messages            []FlowMessage   `json:"messages"`
	Next                *string         `json:"next"` // cursor of the next page; null after the last one
}

// LegCorrection is how a clock was corrected in a leg.
type LegCorrection struct {
	Leg string `json:"leg"` // call_uuid
	Correction
}

// FlowMessage is a message of a leg. Its captured text is in GET /calls/{uuid}.
type FlowMessage struct {
	Leg string    `json:"leg"` // call_uuid
	At  time.Time `json:"at"`  // of its place in the flow
	Message
}

func groupEndpoints() []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	return []endpoint{
		{
			method: http.MethodGet, path: "/calls/{uuid}/group", doc: "The legs of the whole call that a call belongs to, their links and what each method did.", rule: view,
			params: []param{{name: "rejected", doc: "true adds the links that a person rejected and those that were withdrawn. false by default.", kind: "boolean"}}, records: []accesslog.Action{accesslog.CallOpen}, answer: CallGroup{},
			serve: func(c *call) error {
				others, err := c.flag("rejected", false)
				if err != nil {
					return err
				}
				o, err := c.OpenCall(c.vars["uuid"], false)
				if err != nil {
					return err
				}
				g, err := c.Group(o, others)
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, g)
			},
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}/group/flow", doc: "The messages of several legs of a whole call in one order.", rule: view,
			params: []param{
				{name: "legs", doc: "call_uuid of a leg. May be repeated, up to 16. By default the whole call, or in a larger one this call and those linked to it.", many: true},
				{name: "limit", doc: "Messages per page, 1 to 200. 200 by default.", kind: "integer"},
				{name: "cursor", doc: "The value of next of the page before, with the same legs."},
			}, records: []accesslog.Action{accesslog.CallOpen}, answer: GroupFlow{},
			serve: func(c *call) error {
				limit, err := c.number("limit", maxFlow, 1, maxFlow)
				if err != nil {
					return err
				}
				w, err := c.OpenWhole(c.vars["uuid"], c.params["legs"])
				if err != nil {
					return err
				}
				out, err := w.page(limit, c.params.Get("cursor"))
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, out)
			},
		},
	}
}

func (c *Caller) group(o *Opened) (*search.CallGroup, error) {
	if c.s.o.Groups == nil {
		return nil, nil
	}
	return c.s.o.Groups.Of(c.ctx, search.RefOf(&o.found.Row), c.scope)
}

// Group returns the whole call of an open call. With others it also has the
// links that join nothing any more.
func (c *Caller) Group(o *Opened, others bool) (*CallGroup, error) {
	g, err := c.group(o)
	if err != nil {
		return nil, err
	}
	out := &CallGroup{Methods: c.methods(o, g)}
	if g == nil || !others && len(g.Legs) == 0 {
		return out, nil
	}
	out.Group = groupOf(g, o.Call.CallUUID, others)
	return out, nil
}

func groupOf(g *search.CallGroup, open string, others bool) *Group {
	out := &Group{More: g.More, LegsHidden: g.Hidden, LegsExpired: g.Expired, Legs: make([]Leg, len(g.Legs)), Links: []Link{}}
	if len(g.Legs) > 0 {
		out.ID = new(g.ID.String())
	}
	for i := range g.Legs {
		out.Legs[i] = legRow(&g.Legs[i], open)
	}
	list := g.Links
	if others {
		list = slices.Concat(g.Links, g.Others)
	}
	for i := range list {
		out.Links = append(out.Links, linkRow(&list[i]))
	}
	return out
}

func legRow(l *search.Leg, open string) Leg {
	r := callRow(&l.Row, l.Where == search.CallLive, new(access.Scope)) // a leg says no trunk
	out := Leg{
		CallUUID: r.CallUUID, CallID: r.CallID, Open: r.CallUUID == open, State: l.Where, Caller: r.Caller, Callee: r.Callee, Src: r.Src, Dst: r.Dst, NodeIDs: r.NodeIDs,
		StartedAt: r.FirstAt, DurationMS: r.DurationMS, FinalStatus: r.FinalStatus, Outcome: r.Outcome, Transfer: l.Transfer,
	}
	if !out.Open {
		out.Kind, out.Confidence = &l.Kind, percent(l.Confidence)
	}
	return out
}

// percent is null for 0, which a deterministic link has.
func percent(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

func linkRow(l *search.LegLink) Link {
	out := Link{
		Legs: []string{l.A.ID.String(), l.B.ID.String()}, Method: string(l.Method()), Kind: l.Method().Kind(), Confidence: percent(l.Confidence), Transfer: l.Transfer,
		State: string(l.State), Evidence: make([]LinkEvidence, len(l.Evidence)), FoundAt: l.FoundAt.UTC(),
	}
	for i := range l.Evidence {
		out.Evidence[i] = evidenceRow(&l.Evidence[i])
	}
	if r := l.Review; r != nil {
		out.Review = &LinkReview{By: r.ByName, At: r.At.UTC(), Note: text(r.Note)}
	}
	return out
}

func evidenceRow(e *correlation.Evidence) LinkEvidence {
	out := LinkEvidence{
		Method: string(e.Method), Header: text(e.Name), Value: text(e.Value), Messages: array(e.Messages), CallID: text(e.CallID), Source: text(e.Source), Basis: text(e.Basis),
		At: e.At, Host: text(e.Host), Nodes: array(e.Nodes), DelayMS: e.DelayMS, Score: percent(e.Score), NextBest: e.NextBest, Signals: []LinkSignal{}, Withdrawn: text(string(e.Withdrawn)),
	}
	if e.Message != 0 {
		out.Message = &e.Message
	}
	switch e.Method {
	case correlation.ByFingerprint:
		out.Equal, out.Compared, out.InProgress = &e.Equal, &e.Compared, &e.InProgress
	case correlation.BySimilarity:
		out.Version = &e.Version
		for _, s := range e.Signals {
			out.Signals = append(out.Signals, LinkSignal{s.Name, s.Value})
		}
	}
	return out
}

// methods says what each method did with a call. A link counts over it: it
// can be found after the call closed.
func (c *Caller) methods(o *Opened, g *search.CallGroup) []MethodOutcome {
	var out []MethodOutcome
	switch {
	case o.State == search.CallLive && c.s.o.Groups != nil && c.s.o.Groups.Said != nil:
		for _, x := range c.s.o.Groups.Said(correlation.ID(o.found.Row.UUID)) {
			out = append(out, MethodOutcome{string(x.Method), x.Result, text(string(x.Reason))})
		}
	case o.found.State == storage.StateFound:
		out = []MethodOutcome{}
		for _, x := range o.found.Detail.GetCorrelation() {
			m := MethodOutcome{Method: x.GetMethod(), Result: correlation.None, Reason: text(x.GetReason())}
			switch x.GetResult() {
			case callv1.CorrelationResult_CORRELATION_RESULT_LINKED:
				m.Result = correlation.Linked
			case callv1.CorrelationResult_CORRELATION_RESULT_NOT_EVALUATED:
				m.Result = correlation.NotEvaluated
			}
			out = append(out, m)
		}
	}
	id := correlation.ID(o.found.Row.UUID)
	for i := range out {
		if g != nil && slices.ContainsFunc(g.Links, func(l search.LegLink) bool {
			return (l.A.ID == id || l.B.ID == id) && slices.ContainsFunc(l.Evidence, func(e correlation.Evidence) bool { return string(e.Method) == out[i].Method })
		}) {
			out[i].Result, out[i].Reason = correlation.Linked, nil
		}
	}
	return out
}

// Whole is several legs of a whole call, open.
type Whole struct {
	Group   *Group
	Legs    []*Opened // by their start
	Largest time.Duration

	hops []ladder.LegHop
}

// OpenWhole opens legs of the whole call of a call, without their captured
// text. Without a choice they are all of it, or in a larger one the call and
// those linked to it. A call without links is one of a single leg.
func (c *Caller) OpenWhole(uuid string, chosen []string) (*Whole, error) {
	if len(chosen) > ladder.MaxLegs {
		return nil, errcode.New(errcode.TooManyLegs, ladder.MaxLegs)
	}
	o, err := c.OpenCall(uuid, false)
	if err != nil {
		return nil, err
	}
	g, err := c.group(o)
	if err != nil {
		return nil, err
	}
	if g == nil || g.Leg(correlation.ID(o.found.Row.UUID)) == nil {
		me := correlation.Member{ID: correlation.ID(o.found.Row.UUID), Start: o.found.Row.FirstAt.UnixNano()}
		g = &search.CallGroup{ID: me.ID, Legs: []search.Leg{{Member: me, Row: o.found.Row, Where: o.State}}}
	}
	legs, err := choose(g, correlation.ID(o.found.Row.UUID), chosen)
	if err != nil {
		return nil, err
	}
	w := &Whole{Group: groupOf(g, o.Call.CallUUID, false)}
	var hops [][]ladder.Hop
	for _, l := range legs {
		x := o
		if l.ID != correlation.ID(o.found.Row.UUID) {
			found, err := c.s.o.Opener.OpenOn(c.ctx, storage.CallRef{UUID: l.Row.UUID, Day: l.Row.Day}, c.scope)
			if errors.Is(err, assembly.ErrCopies) {
				return nil, errcode.Wrap(errcode.SearchBusy, err)
			}
			if err != nil {
				return nil, err
			}
			if x, err = c.opened(found, new("request"), nil); err != nil {
				return nil, err
			}
			if err = c.recordOpen(l.Row.UUID.String()); err != nil {
				return nil, err
			}
		}
		w.Legs, hops = append(w.Legs, x), append(hops, ladder.Merge(x.found.Detail, x.found.Additions))
	}
	w.hops = ladder.Flow(hops)
	w.Largest = ladder.LargestCorrection(w.hops)
	return w, nil
}

// choose returns the legs of a flow, by their start.
func choose(g *search.CallGroup, open correlation.ID, chosen []string) ([]*search.Leg, error) {
	in := map[correlation.ID]bool{}
	for _, s := range chosen {
		id, err := writeq.ParseUUID(s)
		if err != nil || g.Leg(correlation.ID(id)) == nil {
			return nil, errcode.New(errcode.APINotFound) // as one that is out of reach
		}
		in[correlation.ID(id)] = true
	}
	if len(chosen) == 0 {
		in[open] = true
		add := func(id correlation.ID) {
			if len(in) < ladder.MaxLegs {
				in[id] = true
			}
		}
		for i := range g.Links {
			if l := &g.Links[i]; l.A.ID == open || l.B.ID == open {
				add(l.Other(open).ID)
			}
		}
		if len(g.Legs) <= ladder.MaxLegs {
			for i := range g.Legs {
				add(g.Legs[i].ID)
			}
		}
	}
	var out []*search.Leg
	for i := range g.Legs {
		if in[g.Legs[i].ID] {
			out = append(out, &g.Legs[i])
		}
	}
	return out, nil
}

// Count is how many messages the flow has.
func (w *Whole) Count() int { return len(w.hops) }

// Cursor is that of the page that begins after n messages of the flow.
func (w *Whole) Cursor(n int) string {
	given := make([]int, len(w.Legs))
	for _, h := range w.hops[:min(n, len(w.hops))] {
		given[h.Leg] = h.Seq
	}
	return cursorOf(given)
}

func cursorOf(given []int) string {
	return strings.Trim(strings.ReplaceAll(fmt.Sprint(given), " ", "."), "[]")
}

// Messages returns those from one position of the flow to another.
func (w *Whole) Messages(from, to int) []FlowMessage {
	from, to = min(from, len(w.hops)), min(to, len(w.hops))
	out := make([]FlowMessage, 0, to-from)
	for _, h := range w.hops[from:to] {
		out = append(out, FlowMessage{Leg: w.Legs[h.Leg].Call.CallUUID, At: time.Unix(0, h.At).UTC(), Message: message(h.Seq, h.Hop, false, false)})
	}
	return out
}

// page returns a page of the flow. The cursor has how many messages of each
// leg were given: a call in progress goes on after them.
func (w *Whole) page(limit int, cursor string) (*GroupFlow, error) {
	given := make([]int, len(w.Legs))
	if cursor != "" {
		parts := strings.Split(cursor, ".")
		if len(parts) != len(given) {
			return nil, errcode.New(errcode.SearchCursorInvalid)
		}
		for i, p := range parts {
			n, err := strconv.ParseUint(p, 10, 31)
			if err != nil {
				return nil, errcode.New(errcode.SearchCursorInvalid)
			}
			given[i] = int(n)
		}
	}
	out := &GroupFlow{OrderBetweenLegs: "corrected_time", LargestCorrectionUS: w.Largest.Microseconds(), Total: len(w.hops), WithoutDetail: []string{}, Corrections: []LegCorrection{}, Legs: []string{}, Messages: []FlowMessage{}}
	for _, l := range w.Legs {
		out.Legs = append(out.Legs, l.Call.CallUUID)
		if l.DetailState != string(storage.StateFound) {
			out.WithoutDetail = append(out.WithoutDetail, l.Call.CallUUID)
		}
		for _, x := range l.Corrections {
			out.Corrections = append(out.Corrections, LegCorrection{l.Call.CallUUID, x})
		}
	}
	for i, h := range w.hops {
		if h.Seq <= given[h.Leg] {
			continue
		}
		if len(out.Messages) == limit {
			out.Next = new(cursorOf(given))
			break
		}
		given[h.Leg] = h.Seq
		out.Messages = append(out.Messages, w.Messages(i, i+1)...)
	}
	return out, nil
}
