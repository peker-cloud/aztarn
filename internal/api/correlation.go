// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/search"
)

// CorrelationState is the answer of GET /correlation/status.
type CorrelationState struct {
	statusview.CorrelationStatus
	ValuesSetAside []ValueSetAside `json:"values_set_aside"` // the last one that was noticed first
}

// ValueSetAside is a value of a header that calls which are not related have
// in common, so it links none.
type ValueSetAside struct {
	Header string    `json:"header"`
	Value  string    `json:"value"`
	Trunk  *string   `json:"trunk"`  // of the call with which it was noticed; null without one
	Reason string    `json:"reason"` // `many_legs`: more than a call can have; `returned`: it came back after its calls ended
	At     time.Time `json:"at"`
}

// Limits of the pairs of a request.
const (
	maxPairs     = 500
	maxPairsBody = 512 << 10
)

// PairsRequest is the body of POST /correlation/pairs.
type PairsRequest struct {
	Pairs []Pair `json:"pairs"` // 1 to 500
}

// Pair says that the calls with two Call-IDs belong to one call.
type Pair struct {
	A string `json:"a"`
	B string `json:"b"`
}

// PairsAnswer says which pairs were accepted. It never says whether Aztarn
// knows a call.
type PairsAnswer struct {
	Accepted int           `json:"accepted"`
	Refused  []RefusedPair `json:"refused"`
}

// RefusedPair is a pair that cannot be of two calls.
type RefusedPair struct {
	Index  int    `json:"index"`  // in the request, from 0
	Reason string `json:"reason"` // `empty`, `too_long` or `equal`
}

func correlationEndpoints() []endpoint {
	manage := access.Rule{Permission: access.ManageCorrelation, Whole: true}
	return []endpoint{
		{
			method: http.MethodPut, path: "/calls/{uuid}/links/{other}/review", doc: "Confirms or rejects the link of two stored calls. A rejected one joins them no more, and no probable method links them again. It leaves an audit record.",
			rule: access.Rule{Permission: access.ManageCorrelation}, body: ReviewRequest{}, answer: Link{},
			serve: func(c *call) error {
				var in ReviewRequest
				if err := c.body(&in); err != nil {
					return err
				}
				if in.State == string(correlation.Automatic) {
					return invalid("state is not confirmed or rejected")
				}
				return reply(c, http.StatusOK)(c.ReviewLink(c.vars["uuid"], c.vars["other"], in.State, in.Note))
			},
		},
		{
			method: http.MethodDelete, path: "/calls/{uuid}/links/{other}/review", doc: "Undoes the review of a link, which is automatic again. It leaves an audit record.",
			rule: access.Rule{Permission: access.ManageCorrelation}, answer: Link{},
			serve: func(c *call) error {
				return reply(c, http.StatusOK)(c.ReviewLink(c.vars["uuid"], c.vars["other"], string(correlation.Automatic), ""))
			},
		},
		{
			method: http.MethodGet, path: "/correlation/links", doc: "The links that need or had a review, the last one that was found first, with both legs.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Links{}, records: []accesslog.Action{accesslog.Search},
			params: append(rangeParams[:len(rangeParams):len(rangeParams)],
				param{name: "state", doc: "`pending`, by default: the probable ones that nobody reviewed. `confirmed`, `rejected`, `withdrawn` or `all`."},
				param{name: "method", doc: "Only those whose first evidence is of this method."},
				param{name: "confidence_below", doc: "Only probable ones under this percentage, 1 to 100.", kind: "integer"},
				param{name: "limit", doc: "Links per page, 1 to 1000. 100 by default. A page can have fewer, also when another one follows.", kind: "integer"},
				param{name: "cursor", doc: "The value of next of the page before. The other parameters must be the same."}),
			serve: func(c *call) error {
				r := LinksRequest{Range: c.rangeText(), State: c.params.Get("state"), Method: c.params.Get("method"), Cursor: c.params.Get("cursor")}
				var err error
				if r.ConfidenceBelow, err = c.number("confidence_below", 0, 1, 100); err != nil {
					return err
				}
				if r.Limit, err = c.number("limit", search.DefaultLimit, 1, search.MaxLimit); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.Links(r))
			},
		},
		{
			method: http.MethodGet, path: "/correlation/status", doc: "The state of the correlation of legs: its memory, links and sources, and the header values that are not used.",
			rule: manage, answer: CorrelationState{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.CorrelationStatus()) },
		},
		{
			method: http.MethodPost, path: "/correlation/pairs", doc: "Takes pairs of Call-IDs that another platform knows to be of one call. The answer never says whether a call exists, and sending a pair again has no effect.",
			rule: access.Rule{Permission: access.SendPairs, Whole: true}, body: PairsRequest{}, most: maxPairsBody, answer: PairsAnswer{}, records: []accesslog.Action{accesslog.CorrelationPairs},
			serve: func(c *call) error {
				var q PairsRequest
				if err := c.body(&q); err != nil {
					return err
				}
				out, err := c.SendPairs(q.Pairs)
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, out)
			},
		},
		{
			method: http.MethodPost, path: "/correlation/recalibration", doc: "Proposes a threshold and weights of similarity from the links that people reviewed, and says what they and those in use would do with links that did not serve to propose. It changes nothing: PUT /definitions applies them. It needs 50 confirmed and 50 rejected links.",
			rule: manage, answer: Recalibration{}, records: []accesslog.Action{accesslog.Search},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.Recalibrate()) },
		},
	}
}

// SendPairs takes the pairs that can be of two calls.
func (c *Caller) SendPairs(pairs []Pair) (*PairsAnswer, error) {
	if len(pairs) == 0 {
		return nil, invalid("pairs has none")
	}
	if len(pairs) > maxPairs {
		return nil, statusError{invalid("pairs has more than " + strconv.Itoa(maxPairs)), http.StatusRequestEntityTooLarge}
	}
	out := &PairsAnswer{Refused: []RefusedPair{}}
	var good [][2]string
	for i, p := range pairs {
		reason := ""
		switch {
		case p.A == "" || p.B == "":
			reason = "empty"
		case len(p.A) > correlation.MaxCallID || len(p.B) > correlation.MaxCallID:
			reason = "too_long"
		case p.A == p.B:
			reason = "equal"
		}
		if reason != "" {
			out.Refused = append(out.Refused, RefusedPair{i, reason})
			continue
		}
		good = append(good, [2]string{p.A, p.B})
	}
	// Only how many: a Call-ID is not written anywhere.
	rec := accesslog.Record{Action: accesslog.CorrelationPairs, Object: &accesslog.Object{Pairs: len(pairs)}}
	var err error
	if room := c.s.o.Collector.PairsRoom(); room < len(good) {
		err = errcode.New(errcode.TooManyPairs)
	}
	if err := c.recordOutcome(rec, err); err != nil {
		return nil, err
	}
	c.s.o.Collector.SendPairs(c.who.Name, good)
	out.Accepted = len(good)
	return out, nil
}

// CorrelationStatus returns the state of the correlation of legs.
func (c *Caller) CorrelationStatus() *CorrelationState {
	out := &CorrelationState{CorrelationStatus: c.s.o.Collector.CorrelationStatus(), ValuesSetAside: []ValueSetAside{}}
	for _, v := range c.s.o.Collector.ValuesSetAside() {
		out.ValuesSetAside = append(out.ValuesSetAside, ValueSetAside{Header: v.Name, Value: v.Text, Trunk: text(v.Trunk), Reason: v.Reason, At: v.Since})
	}
	return out
}
