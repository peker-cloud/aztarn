// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
)

// DeepSearchRequest is the body of POST /deep-searches. It needs text, header,
// or a header: condition in the query.
type DeepSearchRequest struct {
	Query         string `json:"query,omitempty"`          // in the search language; it reduces the calls that are read. A header: condition needs a message with that header
	From          string `json:"from,omitempty"`           // start of the range: a time with its offset, or a local time with tz
	To            string `json:"to,omitempty"`             // end of the range, which is not included; now by default
	Last          string `json:"last,omitempty"`           // a duration before now, such as 24h, instead of from and to
	TZ            string `json:"tz,omitempty"`             // IANA name of the time zone of times without an offset; UTC by default
	Text          string `json:"text,omitempty"`           // what to find in the messages, at most 500 bytes
	Regex         bool   `json:"regex,omitempty"`          // text is a regular expression, in the syntax of Go (RE2)
	CaseSensitive bool   `json:"case_sensitive,omitempty"` // upper and lower case are not the same in text
	Header        string `json:"header,omitempty"`         // name of a header that the message must have; text is then looked for only in its content
	Method        string `json:"method,omitempty"`         // only requests with this method, and their answers
	Code          int    `json:"code,omitempty"`           // only answers with this status
}

// DeepSearch is a deep search and how far it is.
type DeepSearch struct {
	ID            string             `json:"id"`
	Owner         DeepSearchOwner    `json:"owner"`
	Query         string             `json:"query"`
	Range         DeepSearchRange    `json:"range"`
	Text          *string            `json:"text"`
	Regex         bool               `json:"regex"`
	CaseSensitive bool               `json:"case_sensitive"`
	Header        *string            `json:"header"`
	Method        *string            `json:"method"`
	Code          *int               `json:"code"`
	NodeIDs       []string           `json:"node_ids"`     // the limit of its owner: only calls that one of these nodes observed; empty without a limit
	Slow          bool               `json:"slow"`         // the text has no part that can be tested quickly: every message is read whole
	NotMeasured   []string           `json:"not_measured"` // fields of the query that this installation does not measure
	State         string             `json:"state"`        // `queued`, `running` or `paused`, and at the end `finished`, `stopped` (by a limit), `failed`, `cancelled` or `interrupted` (the collector stopped)
	Reason        *string            `json:"reason"`       // of `paused`: `write_queue` or `drops`; of `stopped`: `max_duration`, `max_results`, `max_pause`, `max_space` or `disabled`; of `failed`: `storage` or `disk`; of `cancelled`: `request`, `token_revoked` or `token_expired`
	Position      *int               `json:"position"`     // in the queue, from 1; null when it does not wait
	Progress      DeepSearchProgress `json:"progress"`
	Matches       int                `json:"matches"`      // found until now
	Skipped       map[string]int64   `json:"skipped"`      // calls that were not looked into, or not whole, by reason: `detail_expired`, `detail_too_large`, `detail_unreadable`, `day_dropped`
	DroppedDays   []string           `json:"dropped_days"` // days whose calls were dropped before the search looked at all of them
	CreatedAt     time.Time          `json:"created_at"`
	StartedAt     *time.Time         `json:"started_at"`
	EndedAt       *time.Time         `json:"ended_at"`
	ExpiresAt     *time.Time         `json:"expires_at"` // when it is deleted with its matches; null until it ends
}

// DeepSearchOwner is who created it.
type DeepSearchOwner struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DeepSearchRange is the range that is searched, by the start of the calls.
type DeepSearchRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"` // not included
}

// DeepSearchProgress is how far it is. It goes from the newest call to the
// oldest.
type DeepSearchProgress struct {
	Calls        int64     `json:"calls"`         // looked at, also those that were skipped
	CompleteFrom time.Time `json:"complete_from"` // every call from here to the end of the range was looked at
	Covered      float64   `json:"covered"`       // share of the range that this is, from 0 to 1
	ReadBytes    int64     `json:"read_bytes"`    // of compressed detail
}

// DeepSearches is the answer of GET /deep-searches.
type DeepSearches struct {
	DeepSearches []DeepSearch `json:"deep_searches"` // the newest first
}

// DeepSearchMatches is a page of matches.
type DeepSearchMatches struct {
	State   string            `json:"state"`   // of the deep search
	Matches []DeepSearchMatch `json:"matches"` // in the order in which they were found
	Next    *string           `json:"next"`    // cursor of the next page; while the search goes on there is always one, also after an empty page
}

// DeepSearchMatch is a message that matches.
type DeepSearchMatch struct {
	CallUUID        string    `json:"call_uuid"`
	FirstAt         time.Time `json:"first_at"`         // start of the call
	Seq             int       `json:"seq"`              // of the message, as GET /calls/{uuid} numbers them; one that arrives late can move others
	Late            bool      `json:"late"`             // arrived after the call was stored
	Node            string    `json:"node"`             // that captured it
	Message         string    `json:"message"`          // method of a request, or status of an answer
	CapturedAt      time.Time `json:"captured_at"`      // by the clock of the collector
	Offset          int       `json:"offset"`           // where the match begins in the message, in bytes
	Context         string    `json:"context"`          // raw SIP around it, at most 256 bytes
	ContextEncoding string    `json:"context_encoding"` // `utf8` or `base64`
}

func deepEndpoints(o *Options) []endpoint {
	rule := access.Rule{Permission: access.DeepSearch}
	jobs := func() (*deep.Manager, error) {
		if o.Deep == nil {
			return nil, errcode.New(errcode.APIStorageNotAvailable)
		}
		return o.Deep, nil
	}
	return []endpoint{
		{
			method: http.MethodPost, path: "/deep-searches", doc: "Starts a search inside the captured messages, in the background.", rule: rule,
			body: DeepSearchRequest{}, answer: DeepSearch{}, status: http.StatusAccepted, records: []accesslog.Action{accesslog.DeepSearchCreate},
			serve: func(c *call) error {
				m, err := jobs()
				if err != nil {
					return err
				}
				var in DeepSearchRequest
				if err := c.body(&in); err != nil {
					return err
				}
				rec := accesslog.Record{Action: accesslog.DeepSearchCreate, Object: &accesslog.Object{Query: &in.Query, Text: in.Text, Header: in.Header}}
				recorded := false
				j, err := m.Create(c.who, deep.Request{
					Query: in.Query, Range: query.RangeText{From: in.From, To: in.To, Last: in.Last, Zone: in.TZ}, Text: in.Text, Regex: in.Regex,
					CaseSensitive: in.CaseSensitive, Header: in.Header, Method: in.Method, Code: in.Code,
				}, func(j deep.Job) error {
					recorded = true
					rec.Object.Job, rec.Object.From, rec.Object.To = j.ID, &j.From, &j.To
					return c.record(rec)
				})
				if err != nil && !recorded {
					return c.recordOutcome(rec, err)
				}
				if err != nil {
					return err
				}
				// A token that ended before there was a job did not cancel it.
				if c.who.Kind == access.KindToken {
					if _, valid := o.Token(c.who.ID); !valid {
						m.EndToken(c.who.ID, access.TokenRevoked)
						return errcode.New(errcode.APIUnauthenticated)
					}
				}
				return c.answer(http.StatusAccepted, new(deepSearch(&j)))
			},
		},
		{
			method: http.MethodGet, path: "/deep-searches", rule: rule, answer: DeepSearches{},
			doc: "The deep searches of the token. With settings.manage and without a limit to nodes, those of everybody.",
			serve: func(c *call) error {
				m, err := jobs()
				if err != nil {
					return err
				}
				out := DeepSearches{DeepSearches: []DeepSearch{}}
				for _, j := range m.List(c.who) {
					out.DeepSearches = append(out.DeepSearches, deepSearch(&j))
				}
				return c.answer(http.StatusOK, &out)
			},
		},
		{
			method: http.MethodGet, path: "/deep-searches/{id}", doc: "A deep search and its progress.", rule: rule, answer: DeepSearch{},
			serve: func(c *call) error {
				m, err := jobs()
				if err != nil {
					return err
				}
				j, err := m.Get(c.who, c.vars["id"])
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, new(deepSearch(&j)))
			},
		},
		{
			method: http.MethodGet, path: "/deep-searches/{id}/matches", rule: rule, answer: DeepSearchMatches{}, records: []accesslog.Action{accesslog.DeepSearchMatches},
			doc: "The matches found until now. Those of calls that the token may not see are left out.",
			params: []param{
				{name: "limit", doc: "Matches per page, 1 to 500. 50 by default.", kind: "integer"},
				{name: "cursor", doc: "The value of next of the page before."},
			},
			serve: func(c *call) error {
				m, err := jobs()
				if err != nil {
					return err
				}
				limit, err := c.number("limit", search.DefaultLimit, 1, search.MaxLimit)
				if err != nil {
					return err
				}
				cursor := c.params.Get("cursor")
				p, err := m.Matches(c.ctx, c.who, c.vars["id"], cursor, limit)
				if cursor == "" { // the other pages need the cursor of this one
					rec := accesslog.Record{Action: accesslog.DeepSearchMatches, Object: &accesslog.Object{Job: clip(c.vars["id"])}}
					err = c.recordOutcome(rec, err)
				}
				if err != nil {
					return err
				}
				out := DeepSearchMatches{State: string(p.Job.State), Matches: make([]DeepSearchMatch, len(p.Matches)), Next: text(p.Next)}
				for i := range p.Matches {
					x := &p.Matches[i]
					out.Matches[i] = DeepSearchMatch{
						CallUUID: x.CallUUID.String(), FirstAt: x.FirstAt, Seq: x.Hop, Late: x.Late, Node: x.Node, Message: x.Message,
						CapturedAt: x.CapturedAt, Offset: x.Offset, Context: x.Context, ContextEncoding: x.Encoding,
					}
				}
				return c.answer(http.StatusOK, &out)
			},
		},
		{
			method: http.MethodPost, path: "/deep-searches/{id}/cancel", rule: rule, answer: DeepSearch{}, records: []accesslog.Action{accesslog.DeepSearchCancel},
			doc: "Ends a deep search. Its matches stay until it expires. One that ended before is not changed.",
			serve: func(c *call) error {
				m, err := jobs()
				if err != nil {
					return err
				}
				j, err := m.Cancel(c.who, c.vars["id"])
				if err := c.recordOutcome(accesslog.Record{Action: accesslog.DeepSearchCancel, Object: &accesslog.Object{Job: clip(c.vars["id"])}}, err); err != nil {
					return err
				}
				return c.answer(http.StatusOK, new(deepSearch(&j)))
			},
		},
	}
}

func deepSearch(j *deep.Job) DeepSearch {
	out := DeepSearch{
		ID: j.ID, Owner: DeepSearchOwner{string(j.Owner.Kind), j.Owner.ID, j.Owner.Name}, Query: j.Query, Range: DeepSearchRange{j.From.UTC(), j.To.UTC()},
		Text: text(j.Text), Regex: j.Regex, CaseSensitive: j.CaseSensitive, Header: text(j.Header), Method: text(j.Method),
		NodeIDs: array(j.Nodes), Slow: j.Slow, NotMeasured: array(j.NotMeasured), State: string(j.State), Reason: text(j.Reason),
		Progress: DeepSearchProgress{Calls: j.Progress.Calls, CompleteFrom: j.Progress.CompleteFrom.UTC(), ReadBytes: j.Progress.Bytes},
		Matches:  j.Matches, Skipped: j.Skipped, DroppedDays: []string{}, CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, EndedAt: j.EndedAt, ExpiresAt: j.ExpiresAt,
	}
	if j.Code != 0 {
		out.Code = &j.Code
	}
	if j.Position > 0 {
		out.Position = &j.Position
	}
	if whole := j.To.Sub(j.From); whole > 0 {
		out.Progress.Covered = float64(j.To.Sub(j.Progress.CompleteFrom)) / float64(whole)
	}
	for _, d := range j.DroppedDays {
		out.DroppedDays = append(out.DroppedDays, d.String())
	}
	return out
}
