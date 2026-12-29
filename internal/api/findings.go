// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Acknowledgements stores and reads who acknowledged findings (a storage).
type Acknowledgements interface {
	storage.AcknowledgementReader
	Acknowledge(ctx context.Context, a storage.Acknowledgement) error
}

// Acknowledgement says who reviewed the findings of a rule in a call.
type Acknowledgement struct {
	By   string    `json:"by"` // name of the token
	At   time.Time `json:"at"`
	Note *string   `json:"note"`
}

// Findings is the answer of GET /findings.
type Findings struct {
	Calls []CallFindings `json:"calls"`
	PageInfo
}

// CallFindings is a call with all its findings.
type CallFindings struct {
	FoundCall
	Findings []ListedFinding `json:"findings"` // GET /calls/{uuid}/analysis has their evidence
}

// AcknowledgeRequest is the body of PUT
// /calls/{uuid}/findings/{rule}/acknowledgement.
type AcknowledgeRequest struct {
	Note string `json:"note"` // at most 500 characters
}

// Acknowledged is the state of the findings of a rule in a call.
type Acknowledged struct {
	Rule            string           `json:"rule"`
	Acknowledgement *Acknowledgement `json:"acknowledgement"` // null while they are pending
}

func findingEndpoints() []endpoint {
	const path = "/calls/{uuid}/findings/{rule}/acknowledgement"
	rule := access.Rule{Permission: access.Acknowledge}
	return []endpoint{
		{
			method: http.MethodGet, path: "/findings", doc: "The stored calls with findings, the newest first. A call is in it when one of its findings has the state, the rule and the severity.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Findings{}, records: []accesslog.Action{accesslog.Search},
			params: searchParams(
				param{name: "state", doc: "pending (by default: not suppressed, and nobody acknowledged it), acknowledged, suppressed or all."},
				param{name: "rule", doc: "ID of a rule."}, param{name: "severity", doc: "The least severity: info, notice, warning or critical."},
			),
			serve: func(c *call) error {
				r, err := c.searchRequest()
				if err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.Findings(FindingsRequest{r, c.params.Get("state"), c.params.Get("rule"), c.params.Get("severity")}))
			},
		},
		{
			method: http.MethodPut, path: path, doc: "Acknowledges the findings of a rule in a stored call, for everybody. The last one counts. Neither the finding nor the statistics change.",
			rule: rule, body: AcknowledgeRequest{}, answer: Acknowledged{}, records: []accesslog.Action{accesslog.FindingAcknowledge},
			serve: func(c *call) error {
				var in AcknowledgeRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.Acknowledge(c.vars["uuid"], c.vars["rule"], in.Note))
			},
		},
		{
			method: http.MethodDelete, path: path, doc: "Takes an acknowledgement back: the findings are pending again.",
			rule: rule, answer: Acknowledged{}, records: []accesslog.Action{accesslog.FindingUndo},
			serve: func(c *call) error {
				return reply(c, http.StatusOK)(c.Unacknowledge(c.vars["uuid"], c.vars["rule"]))
			},
		},
	}
}

// FindingsRequest is a page of the list of findings.
type FindingsRequest struct {
	SearchRequest
	State    string // of search.FindingStates; pending when empty
	Rule     string // ID; empty: any
	Severity string // at least; empty: any
}

// Findings lists the calls with findings.
func (c *Caller) Findings(r FindingsRequest) (*Findings, error) {
	f := search.FindingFilter{State: r.State, Rule: r.Rule}
	if f.State == "" {
		f.State = search.FindingsPending
	}
	var bad error
	if !slices.Contains(search.FindingStates, f.State) {
		bad = invalid("state is not one of " + strings.Join(search.FindingStates, ", "))
	}
	if r.Rule != "" && definitions.RuleIndex(r.Rule) < 0 {
		bad = invalid("there is no rule " + clip(r.Rule))
	}
	if r.Severity != "" {
		var ok bool
		if f.Severity, ok = writeq.ParseSeverity(r.Severity); !ok {
			bad = invalid("severity is not info, notice, warning or critical")
		}
	}
	object := accesslog.Object{State: clip(f.State), Rule: clip(r.Rule), Severity: clip(r.Severity)}
	p, err := c.search(accesslog.Search, "/findings", r.SearchRequest, object, func(s Searcher, r search.Request) (*search.Page, error) {
		if bad != nil {
			return nil, bad
		}
		return s.Findings(c.ctx, r, f)
	})
	if err != nil {
		return nil, err
	}
	out := Findings{Calls: make([]CallFindings, len(p.Calls)), PageInfo: c.pageInfo(p)}
	for i := range p.Calls {
		row := &p.Calls[i]
		x := CallFindings{FoundCall: foundCall(p, i, &c.scope), Findings: make([]ListedFinding, len(row.Findings))}
		acks := byRule(p.Acknowledged[row.UUID])
		for j := range row.Findings {
			x.Findings[j] = listedFinding(&row.Findings[j])
			x.Findings[j].Acknowledgement = acks[row.Findings[j].Rule]
		}
		out.Calls[i] = x
	}
	if err := c.countLegs(p.Calls, func(i int) *Call { return &out.Calls[i].Call }); err != nil {
		return nil, err
	}
	return &out, nil
}

func byRule(list []storage.Acknowledgement) map[string]*Acknowledgement {
	out := map[string]*Acknowledgement{}
	for i := range list {
		out[list[i].Rule] = acknowledgement(&list[i])
	}
	return out
}

func acknowledgement(a *storage.Acknowledgement) *Acknowledgement {
	return &Acknowledgement{By: a.ByName, At: a.At.UTC(), Note: text(a.Note)}
}

// acknowledged are those of an open call, by rule. Only a stored one has any.
func (c *Caller) acknowledged(o *Opened) (map[string]*Acknowledgement, error) {
	if !o.Acknowledges() || c.s.o.Acknowledged == nil {
		return map[string]*Acknowledgement{}, nil
	}
	row := &o.found.Row
	got, err := c.s.o.Acknowledged.Acknowledgements(c.ctx, []storage.CallRef{{UUID: row.UUID, Day: row.Day}}, 0)
	if err != nil {
		return nil, err
	}
	return byRule(got[row.UUID]), nil
}

// Acknowledges tells whether the findings of the call can be acknowledged: it
// is stored, and was not brought back from the archive.
func (o *Opened) Acknowledges() bool { return o.State == search.CallStored && !o.Rehydrated }

// Acknowledge acknowledges the findings of a rule in a call, for everybody.
func (c *Caller) Acknowledge(uuid, rule, note string) (*Acknowledged, error) {
	note, err := noteOf(note)
	if err != nil {
		return nil, err
	}
	return c.review(accesslog.FindingAcknowledge, uuid, rule, note)
}

// noteOf is what a person wrote about something that they reviewed.
func noteOf(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > storage.MaxNote || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return "", errcode.New(errcode.APIRequestInvalid, errcode.Say("finding.note.long", storage.MaxNote))
	}
	return s, nil
}

// Unacknowledge takes an acknowledgement back.
func (c *Caller) Unacknowledge(uuid, rule string) (*Acknowledged, error) {
	return c.review(accesslog.FindingUndo, uuid, rule, "")
}

func (c *Caller) review(action accesslog.Action, uuid, rule, note string) (*Acknowledged, error) {
	if c.s.o.Acknowledged == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	o, err := c.look(uuid)
	if err != nil {
		return nil, err
	}
	row := &o.found.Row
	switch {
	case o.State != search.CallStored || !slices.ContainsFunc(row.Findings, func(f writeq.Finding) bool { return f.Rule == rule }):
		return nil, errcode.New(errcode.NoSuchFinding, clip(rule))
	case o.Rehydrated:
		return nil, errcode.New(errcode.NotAcknowledged)
	}
	out := &Acknowledged{Rule: rule}
	a := storage.Acknowledgement{
		Call: storage.CallRef{UUID: row.UUID, Day: row.Day}, Rule: rule, State: storage.FindingAcknowledged,
		ByID: c.who.ID, ByName: c.who.Name, At: c.s.o.Clock.Now().UTC(), Note: note,
	}
	if action == accesslog.FindingUndo {
		a.State = storage.FindingPending
		if acks, err := c.acknowledged(o); err != nil || acks[rule] == nil {
			return out, err
		}
	} else {
		out.Acknowledgement = acknowledgement(&a)
	}
	rec := accesslog.Record{Action: action, Object: &accesslog.Object{Call: o.Call.CallUUID, Rule: rule}}
	if err := c.record(rec); err != nil {
		return nil, err
	}
	if err := c.s.o.Acknowledged.Acknowledge(c.ctx, a); err != nil {
		return nil, c.recordOutcome(rec, err)
	}
	return out, nil
}
