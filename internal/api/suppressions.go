// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Suppressions is the answer of GET /suppressions.
type Suppressions struct {
	Suppressions []Suppression `json:"suppressions"` // the newest first; one leaves 30 days after its end
}

// Suppression marks the findings of a rule in a scope and for a time, because
// they are expected. Without a node and a trunk it is for the whole
// installation.
type Suppression struct {
	ID        string     `json:"id"`
	Rule      string     `json:"rule"`
	Node      *string    `json:"node"`
	Trunk     *string    `json:"trunk"`
	State     string     `json:"state"` // `planned`, `active`, `expired` or `ended`
	From      time.Time  `json:"from"`
	Until     time.Time  `json:"until"`
	Reason    *string    `json:"reason"`
	By        string     `json:"by"` // name of the token
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at"` // when somebody ended it
}

// SuppressionRequest is the body of POST /suppressions.
type SuppressionRequest struct {
	Rule   string     `json:"rule"`
	Node   string     `json:"node"`
	Trunk  string     `json:"trunk"`  // instead of a node
	From   *time.Time `json:"from"`   // now by default, and when it is in the past
	Until  time.Time  `json:"until"`  // at most one year after it begins
	Reason string     `json:"reason"` // at most 500 characters
}

func suppressionEndpoints() []endpoint {
	rule := access.Rule{Permission: access.ManageRules, Whole: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/suppressions", doc: "The rules that are suppressed for a time, those that ended in the last 30 days included.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Suppressions{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Suppressions()) },
		},
		{
			method: http.MethodPost, path: "/suppressions", doc: "Suppresses a rule for a time: its findings are stored, marked with the suppression, and give a call no severity. It leaves an audit record.",
			rule: rule, body: SuppressionRequest{}, answer: Suppression{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in SuppressionRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.Suppress(in))
			},
		},
		{
			method: http.MethodPost, path: "/suppressions/{id}/end", doc: "Ends a suppression that is planned or active. It leaves an audit record.",
			rule: rule, answer: Suppression{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.EndSuppression(c.vars["id"])) },
		},
	}
}

// maySee: those of a node or trunk are for who may know it.
func (c *Caller) maySee(x *definitions.Suppression) bool {
	return (x.Scope.Node == "" || c.scope.SeesNode(x.Scope.Node)) && (x.Scope.Trunk == "" || c.scope.SeesTrunk(x.Scope.Trunk))
}

// Suppressions returns those that the caller may see, the newest first.
func (c *Caller) Suppressions() *Suppressions {
	out := Suppressions{Suppressions: []Suppression{}}
	for _, x := range c.s.o.Suppressions.Current().Newest() {
		if c.maySee(&x) {
			out.Suppressions = append(out.Suppressions, *c.suppression(&x))
		}
	}
	return &out
}

func (c *Caller) suppression(x *definitions.Suppression) *Suppression {
	return &Suppression{
		ID: x.ID, Rule: x.Rule, Node: text(x.Scope.Node), Trunk: text(x.Scope.Trunk), State: x.State(c.s.o.Clock.Now()), From: x.From, Until: x.Until,
		Reason: text(x.Reason), By: x.ByName, CreatedAt: x.CreatedAt, EndedAt: x.EndedAt,
	}
}

// Suppress suppresses a rule for a time.
func (c *Caller) Suppress(r SuppressionRequest) (*Suppression, error) {
	x := definitions.Suppression{Rule: r.Rule, Scope: definitions.Scope{Node: r.Node, Trunk: r.Trunk}, Until: r.Until, Reason: r.Reason, ByID: c.who.ID, ByName: c.who.Name}
	if r.From != nil {
		x.From = *r.From
	}
	out, err := c.s.o.Suppressions.Create(x, c.InUse(), func(x *definitions.Suppression) error {
		return c.s.o.Admin.RecordSuppression(c.actor(), admin.ActionSuppressionCreate, x)
	})
	if err != nil {
		return nil, err
	}
	return c.suppression(out), nil
}

// EndSuppression ends one before its time.
func (c *Caller) EndSuppression(id string) (*Suppression, error) {
	out, err := c.s.o.Suppressions.End(id, c.maySee, func(x *definitions.Suppression) error {
		return c.s.o.Admin.RecordSuppression(c.actor(), admin.ActionSuppressionEnd, x)
	})
	if err != nil {
		return nil, err
	}
	return c.suppression(out), nil
}
