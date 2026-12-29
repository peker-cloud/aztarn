// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"cmp"
	"encoding/json"
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Commands of the definitions of trunks and rules (spec 006
// contracts/configuration.md).
const (
	CmdDefinitionsShow  = "definitions_show"
	CmdDefinitionsApply = "definitions_apply"
	CmdDefinitionsReset = "definitions_reset"
)

// DefinitionsReply answers the three.
type DefinitionsReply struct {
	V        int                   `json:"v"`
	Document *definitions.Document `json:"definitions"`
	// Unreadable: the file cannot be read, and the defaults are in use.
	Unreadable bool `json:"unreadable"`
	// Kept is the name that the unreadable file has after a reset.
	Kept string `json:"kept,omitempty"`
	// Effective has every rule with the values in use, for --effective.
	Effective []EffectiveRule `json:"effective,omitempty"`
}

// EffectiveRule is a rule with the values in use and where they come from,
// for the whole installation or a scope.
type EffectiveRule struct {
	Rule       string                    `json:"rule"`
	Scope      *definitions.Scope        `json:"scope,omitempty"` // nil: the whole installation
	Enabled    EffectiveValue            `json:"enabled"`
	Severity   EffectiveValue            `json:"severity"`
	Parameters map[string]EffectiveValue `json:"parameters"`
}

// EffectiveValue has where a value comes from.
type EffectiveValue struct {
	Value  any                `json:"value"`
	Origin definitions.Origin `json:"origin"`
}

// Effective returns every rule for the installation, and for each scope the
// rules that it changes.
func Effective(set *definitions.Set) (out []EffectiveRule) {
	add := func(i int, scope *definitions.Scope) {
		var in definitions.Scope
		if scope != nil {
			in = *scope
		}
		r, s := &definitions.Rules[i], set.Rule(i, definitions.Of{Tenant: in.Tenant, Node: in.Node, Trunk: in.Trunk})
		x := EffectiveRule{
			Rule: r.ID, Scope: scope, Enabled: EffectiveValue{s.Enabled, s.EnabledOrigin},
			Severity: EffectiveValue{s.Severity.Value.String(), s.Severity.Origin}, Parameters: map[string]EffectiveValue{},
		}
		for j := range r.Params {
			x.Parameters[r.Params[j].Name] = EffectiveValue{r.Params[j].Write(s.Params[j].Value), s.Params[j].Origin}
		}
		out = append(out, x)
	}
	for i := range definitions.Rules {
		add(i, nil)
	}
	for _, o := range set.Document().Overrides {
		for i := range definitions.Rules {
			if _, ok := o.Rules[definitions.Rules[i].ID]; ok {
				add(i, &o.Scope)
			}
		}
	}
	return out
}

// auditedChanges is the most changes that one record lists.
const auditedChanges = 1000

// RecordDefinitions writes the audit record of a change of the definitions,
// with every value before and after.
func (s *Server) RecordDefinitions(by state.Actor, action string, before, after *definitions.Document) error {
	r := Record{At: s.d.Clock.Now(), Actor: by, Action: action, Target: fmt.Sprintf("version %d", after.Version), Result: ResultOK}
	list := definitions.Differences(before, after)
	for i, d := range list {
		if i == auditedChanges {
			r.Changes = append(r.Changes, fmt.Sprintf("and %d more", len(list)-i))
			break
		}
		r.Changes = append(r.Changes, d.Path+": "+cmp.Or(d.Before, "unset")+" -> "+cmp.Or(d.After, "unset"))
	}
	if err := s.d.Audit.Write(r); err != nil {
		return err
	}
	s.d.Log.Info("definitions changed", "action", action, "version", after.Version, "changes", len(list), "actor", by.String())
	return nil
}

// RecordSuppression writes the audit record of a suppression that begins or
// ends.
func (s *Server) RecordSuppression(by state.Actor, action string, x *definitions.Suppression) error {
	r := Record{At: s.d.Clock.Now(), Actor: by, Action: action, Target: x.ID, Result: ResultOK, Changes: []string{"rule: " + x.Rule}}
	switch {
	case x.Scope.Node != "":
		r.Changes = append(r.Changes, "node: "+x.Scope.Node)
	case x.Scope.Trunk != "":
		r.Changes = append(r.Changes, "trunk: "+x.Scope.Trunk)
	}
	r.Changes = append(r.Changes, "from: "+x.From.Format(time.RFC3339), "until: "+x.Until.Format(time.RFC3339))
	if x.Reason != "" {
		r.Changes = append(r.Changes, "reason: "+x.Reason)
	}
	if err := s.d.Audit.Write(r); err != nil {
		return err
	}
	s.d.Log.Info("suppression changed", "action", action, "suppression", x.ID, "rule", x.Rule, "actor", by.String())
	return nil
}

func (s *Server) definitionsShow(effective bool) any {
	set := s.d.Definitions.Current()
	out := DefinitionsReply{V: Version, Document: set.Document(), Unreadable: s.d.Definitions.Unreadable() != nil}
	if effective {
		out.Effective = Effective(set)
	}
	return out
}

func (s *Server) definitionsApply(p Peer, version *int64, document json.RawMessage) (any, error) {
	if version == nil || len(document) == 0 {
		return nil, errcode.New(errcode.CollectorAdminBadRequest, "it needs a version and a document")
	}
	next, err := definitions.Parse(document)
	if err != nil {
		return nil, err
	}
	set, err := s.d.Definitions.Change(*version, p.User, next, func(before, after *definitions.Document) error {
		return s.RecordDefinitions(p.actor(), ActionDefinitionsChange, before, after)
	})
	if err != nil {
		return nil, err
	}
	return DefinitionsReply{V: Version, Document: set.Document()}, nil
}

func (s *Server) definitionsReset(p Peer) (any, error) {
	set, kept, err := s.d.Definitions.Reset(p.User, func(before, after *definitions.Document) error {
		return s.RecordDefinitions(p.actor(), ActionDefinitionsReset, before, after)
	})
	if err != nil {
		return nil, err
	}
	return DefinitionsReply{V: Version, Document: set.Document(), Kept: kept}, nil
}
