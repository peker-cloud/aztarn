// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// AlertSilences is the answer of GET /alerts/silences.
type AlertSilences struct {
	Silences []AlertSilence `json:"silences"` // the latest start first; one leaves 90 days after its end
}

// AlertSilence stops the notifications of some alerts for a time. Of the lists
// that have names, all must match.
type AlertSilence struct {
	ID              string        `json:"id"`
	State           string        `json:"state"` // `planned`, `active` or `ended`
	Rules           []SilenceRule `json:"rules"`
	Trunks          []string      `json:"trunks"`
	Nodes           []string      `json:"nodes"`
	Tenants         []string      `json:"tenants"`
	Everything      bool          `json:"everything"`
	MinimumSeverity *string       `json:"minimum_severity"` // of the alerts that it covers; null for all
	StartsAt        time.Time     `json:"starts_at"`
	EndsAt          time.Time     `json:"ends_at"`
	Reason          *string       `json:"reason"`     // null when it is not complete
	CreatedBy       *string       `json:"created_by"` // name of the person or token
	EndedAt         *time.Time    `json:"ended_at"`   // when somebody ended it before
	EndedBy         *string       `json:"ended_by"`
	Complete        bool          `json:"complete"` // false when it also has to do with others than those that you can see
}

// SilenceRule names a rule of a silence.
type SilenceRule struct {
	ID   string  `json:"id"`
	Name *string `json:"name"` // null when it was deleted
}

// AlertSilenceRequest is the body of POST /alerts/silences. It needs a rule,
// trunk, node or tenant, or everything.
type AlertSilenceRequest struct {
	Rules           []string   `json:"rules"` // IDs
	Trunks          []string   `json:"trunks"`
	Nodes           []string   `json:"nodes"`
	Tenants         []string   `json:"tenants"`
	Everything      bool       `json:"everything"`
	MinimumSeverity string     `json:"minimum_severity"`
	StartsAt        *time.Time `json:"starts_at"` // now by default; at most 90 days ahead
	EndsAt          time.Time  `json:"ends_at"`   // at most 30 days after the start
	Reason          string     `json:"reason"`    // up to 500 characters
}

func silenceEndpoints() []endpoint {
	rule := access.Rule{Permission: access.SilenceAlerts}
	return []endpoint{
		{
			method: http.MethodGet, path: "/alerts/silences", doc: "The silences: now, planned, and those that ended in the last 90 days. Whoever has limits sees those that have to do with their tenants, trunks and nodes.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: AlertSilences{},
			serve: func(c *call) error {
				list := c.AlertSilences()
				out := AlertSilences{Silences: make([]AlertSilence, len(list))}
				for i := range list {
					out.Silences[i] = c.silence(&list[i])
				}
				return c.answer(http.StatusOK, out)
			},
		},
		{
			method: http.MethodPost, path: "/alerts/silences", doc: "Silences alerts for a time: they are evaluated and shown, and nobody is told of them. Whoever has limits names something of theirs. It leaves an audit record.",
			rule: rule, body: AlertSilenceRequest{}, answer: AlertSilence{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in AlertSilenceRequest
				if err := c.body(&in); err != nil {
					return err
				}
				x := alerts.Silence{Rules: in.Rules, Trunks: in.Trunks, Nodes: in.Nodes, Tenants: in.Tenants, Everything: in.Everything, MinimumSeverity: in.MinimumSeverity, EndsAt: in.EndsAt, Reason: in.Reason}
				if in.StartsAt != nil {
					x.StartsAt = *in.StartsAt
				}
				s, err := c.SilenceAlerts(x)
				if err != nil {
					return err
				}
				return c.answer(http.StatusCreated, c.silence(s))
			},
		},
		{
			method: http.MethodPost, path: "/alerts/silences/{id}/end", doc: "Ends a silence now, or takes back one that is planned. The alerts that still fire are notified. It leaves an audit record.",
			rule: rule, answer: AlertSilence{},
			serve: func(c *call) error {
				s, err := c.EndAlertSilence(c.vars["id"])
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, c.silence(s))
			},
		},
	}
}

// SeenSilence is a silence as somebody sees it.
type SeenSilence struct {
	alerts.Silence
	Complete bool // nothing of it is hidden
}

// States of a silence.
const (
	SilencePlanned = "planned"
	SilenceActive  = "active"
	SilenceEnded   = "ended"
)

// State is that of now.
func (s *SeenSilence) State(now time.Time) string {
	switch {
	case s.Over(now):
		return SilenceEnded
	case s.Active(now):
		return SilenceActive
	}
	return SilencePlanned
}

// AlertSilences returns those that have to do with what the caller sees, the
// latest start first.
func (c *Caller) AlertSilences() (out []SeenSilence) {
	set := c.InUse()
	list := c.s.o.Alerts.Engine.Silences()
	for i := range list {
		if s, whole, ok := list[i].SeenBy(c.scope, set); ok {
			out = append(out, SeenSilence{s, whole})
		}
	}
	return out
}

func (c *Caller) silence(s *SeenSilence) AlertSilence {
	out := AlertSilence{
		ID: s.ID, State: s.State(c.s.o.Clock.Now()), Rules: []SilenceRule{}, Trunks: append([]string{}, s.Trunks...), Nodes: append([]string{}, s.Nodes...), Tenants: append([]string{}, s.Tenants...), Everything: s.Everything,
		MinimumSeverity: text(s.MinimumSeverity), StartsAt: s.StartsAt, EndsAt: s.EndsAt, Reason: text(s.Reason), CreatedBy: text(s.CreatedBy.User), EndedAt: s.EndedAt, Complete: s.Complete,
	}
	if s.EndedBy != nil {
		out.EndedBy = text(s.EndedBy.User)
	}
	doc := c.InUse().Document()
	for _, id := range s.Rules {
		x := SilenceRule{ID: id}
		if r := doc.AlertRule(id); r != nil {
			x.Name = text(r.Name)
		}
		out.Rules = append(out.Rules, x)
	}
	return out
}

// SilenceAlerts silences alerts for a time.
func (c *Caller) SilenceAlerts(x alerts.Silence) (*SeenSilence, error) {
	if err := c.maySilence(&x); err != nil {
		return nil, err
	}
	x.CreatedBy = c.actor()
	s, err := c.s.o.Alerts.Engine.AddSilence(x, func(s *alerts.Silence) error {
		return c.recordSilence(admin.ActionSilenceCreate, s)
	})
	if err != nil {
		return nil, err
	}
	return &SeenSilence{s, true}, nil
}

// maySilence refuses names that do not exist, and for whoever has limits those
// that are not theirs, with the same words.
func (c *Caller) maySilence(x *alerts.Silence) error {
	bad := func(key string, args ...any) error {
		return errcode.New(errcode.SilenceInvalid, errcode.Say(key, args...))
	}
	if !c.scope.All() {
		if _, whole, ok := x.SeenBy(c.scope, c.InUse()); !ok || !whole {
			return bad(i18n.Key("alert.silence.error.theirs"))
		}
	}
	set := c.InUse()
	doc := set.Document()
	for _, l := range []struct {
		names []string
		has   func(string) bool
	}{
		{x.Rules, func(n string) bool { return doc.AlertRule(n) != nil }},
		{x.Trunks, func(n string) bool {
			return slices.ContainsFunc(doc.Trunks, func(t definitions.Trunk) bool { return t.Name == n })
		}},
		{x.Nodes, c.hasNode},
		{x.Tenants, func(n string) bool { return set.Tenant(n) != nil }},
	} {
		for _, n := range l.names {
			if !l.has(n) {
				return bad(i18n.Key("alert.silence.error.unknown"), clip(n))
			}
		}
	}
	return nil
}

// hasNode tells whether a node exists, or has an alert.
func (c *Caller) hasNode(name string) bool {
	for _, n := range c.s.o.Nodes.List() {
		if n.ID == name {
			return true
		}
	}
	return slices.ContainsFunc(c.s.o.Alerts.Engine.Alerts(), func(a alerts.Alert) bool { return a.Object.Kind == definitions.ByNode && a.Object.Name == name })
}

// EndAlertSilence ends a silence before its time. Whoever has limits can end
// one that is only of theirs.
func (c *Caller) EndAlertSilence(id string) (*SeenSilence, error) {
	s, err := c.s.o.Alerts.Engine.EndSilence(id, c.actor(), func(s *alerts.Silence) error {
		switch _, whole, ok := s.SeenBy(c.scope, c.InUse()); {
		case !ok:
			return errcode.New(errcode.AlertNotFound)
		case !whole:
			return errcode.New(errcode.APINotForNodeTokens)
		}
		return nil
	}, func(s *alerts.Silence) error { return c.recordSilence(admin.ActionSilenceEnd, s) })
	if err != nil {
		return nil, err
	}
	return &SeenSilence{s, true}, nil
}

func (c *Caller) recordSilence(action string, s *alerts.Silence) error {
	var out []string
	for _, l := range []struct {
		name string
		list []string
	}{{"rules", s.Rules}, {"trunks", s.Trunks}, {"nodes", s.Nodes}, {"tenants", s.Tenants}} {
		if len(l.list) > 0 {
			out = append(out, l.name+": "+strings.Join(l.list, ", "))
		}
	}
	if s.Everything {
		out = append(out, "everything")
	}
	if s.MinimumSeverity != "" {
		out = append(out, "minimum_severity: "+s.MinimumSeverity)
	}
	out = append(out, "starts_at: "+s.StartsAt.Format(time.RFC3339), "ends_at: "+s.EndsAt.Format(time.RFC3339), "reason: "+s.Reason)
	return c.s.o.Admin.Record(c.actor(), action, s.ID, out...)
}
