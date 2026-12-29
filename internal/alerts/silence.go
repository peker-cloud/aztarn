// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Bounds of silences (data-model.md).
const (
	MaxSilences      = 1000 // that did not end
	MaxSilenceNames  = 100
	MaxSilence       = 30 * 24 * time.Hour
	MaxSilenceAhead  = 90 * 24 * time.Hour
	MaxSilenceReason = 500
	keepSilence      = 90 * 24 * time.Hour // after its end
)

// Silence stops the notifications of some alerts for a time (data-model.md
// Silence). Every list that is present must match.
type Silence struct {
	ID              string       `json:"id"`
	Rules           []string     `json:"rules,omitempty"` // IDs
	Trunks          []string     `json:"trunks,omitempty"`
	Nodes           []string     `json:"nodes,omitempty"`
	Tenants         []string     `json:"tenants,omitempty"`
	Everything      bool         `json:"everything,omitempty"`
	MinimumSeverity string       `json:"minimum_severity,omitempty"`
	StartsAt        time.Time    `json:"starts_at"`
	EndsAt          time.Time    `json:"ends_at"`
	Reason          string       `json:"reason"`
	CreatedBy       state.Actor  `json:"created_by"`
	EndedBy         *state.Actor `json:"ended_by,omitempty"`
	EndedAt         *time.Time   `json:"ended_at,omitempty"` // when somebody ended it before
}

// Active tells whether it stops notifications now.
func (s *Silence) Active(now time.Time) bool {
	return s.EndedAt == nil && !now.Before(s.StartsAt) && now.Before(s.EndsAt)
}

// Over tells whether it ended, by its time or by somebody.
func (s *Silence) Over(now time.Time) bool { return s.EndedAt != nil || !now.Before(s.EndsAt) }

// Covers tells whether an alert is one of its.
func (s *Silence) Covers(a *Alert) bool {
	match := func(list []string, name string) bool {
		return len(list) == 0 || name != "" && slices.Contains(list, name)
	}
	trunk, node, tenant := a.Object.places()
	return (s.Everything || len(s.Rules)+len(s.Trunks)+len(s.Nodes)+len(s.Tenants) > 0) && a.Rank() >= Rank(s.MinimumSeverity) &&
		match(s.Rules, a.Rule) && match(s.Trunks, trunk) && match(s.Nodes, node) && match(s.Tenants, tenant)
}

// check completes a new silence, and says what of it is not accepted.
func (s *Silence) check(now time.Time) error {
	bad := func(key string, args ...any) error {
		return errcode.New(errcode.SilenceInvalid, errcode.Say(key, args...))
	}
	now = now.UTC()
	if s.StartsAt.Before(now) {
		s.StartsAt = now
	}
	s.StartsAt, s.EndsAt, s.Reason = s.StartsAt.UTC().Truncate(time.Second), s.EndsAt.UTC().Truncate(time.Second), strings.TrimSpace(s.Reason)
	named := 0
	for _, l := range []*[]string{&s.Rules, &s.Trunks, &s.Nodes, &s.Tenants} {
		*l = slices.Clone(*l)
		slices.Sort(*l)
		*l = slices.Compact(*l)
		if named += len(*l); len(*l) > MaxSilenceNames {
			return bad(i18n.Key("alert.silence.error.names"), MaxSilenceNames)
		}
	}
	control := func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' }
	switch {
	case s.Everything && named > 0:
		return bad(i18n.Key("alert.silence.error.both"))
	case !s.Everything && named == 0:
		return bad(i18n.Key("alert.silence.error.nothing"))
	case s.MinimumSeverity != "" && Rank(s.MinimumSeverity) == 0:
		return bad(i18n.Key("alert.silence.error.severity"))
	case s.Reason == "" || !utf8.ValidString(s.Reason) || utf8.RuneCountInString(s.Reason) > MaxSilenceReason || strings.ContainsFunc(s.Reason, control):
		return bad(i18n.Key("alert.silence.error.reason"), MaxSilenceReason)
	case !s.EndsAt.After(s.StartsAt):
		return bad(i18n.Key("alert.silence.error.end"))
	case s.EndsAt.Sub(s.StartsAt) > MaxSilence:
		return bad(i18n.Key("alert.silence.error.long"), int(MaxSilence/(24*time.Hour)))
	case s.StartsAt.Sub(now) > MaxSilenceAhead:
		return bad(i18n.Key("alert.silence.error.ahead"), int(MaxSilenceAhead/(24*time.Hour)))
	}
	return nil
}

// AddSilence adds a silence and applies it now. record writes who did it;
// without the record, or without the state on the disk, there is no silence.
func (e *Engine) AddSilence(s Silence, record func(*Silence) error) (Silence, error) {
	now := e.o.Clock.Now()
	if err := s.check(now); err != nil {
		return Silence{}, err
	}
	s.ID, s.EndedAt, s.EndedBy = newID(), nil, nil
	s.CreatedBy.From, s.CreatedBy.Client = "", "" // the audit has them
	e.silencing.Lock()
	defer e.silencing.Unlock()
	e.mu.Lock()
	n := 0
	for i := range e.silences {
		if !e.silences[i].Over(now) {
			n++
		}
	}
	e.mu.Unlock()
	if n >= MaxSilences {
		return Silence{}, errcode.New(errcode.SilenceInvalid, errcode.Say(i18n.Key("alert.silence.error.many"), MaxSilences))
	}
	if err := record(&s); err != nil {
		return Silence{}, err
	}
	return s, e.withSilences(func(list []Silence) []Silence { return append(list, s) })
}

// EndSilence ends one before its time, or takes back one that is planned. may
// tells whether who asks can.
func (e *Engine) EndSilence(id string, by state.Actor, may func(*Silence) error, record func(*Silence) error) (Silence, error) {
	e.silencing.Lock()
	defer e.silencing.Unlock()
	now := e.o.Clock.Now().UTC().Truncate(time.Second)
	e.mu.Lock()
	i := slices.IndexFunc(e.silences, func(s Silence) bool { return s.ID == id })
	var s Silence
	if i >= 0 {
		s = e.silences[i]
	}
	e.mu.Unlock()
	if i < 0 {
		return Silence{}, errcode.New(errcode.AlertNotFound)
	}
	if err := may(&s); err != nil {
		return Silence{}, err
	}
	if s.Over(now) {
		return Silence{}, errcode.New(errcode.SilenceEnded)
	}
	by.From, by.Client = "", ""
	s.EndedAt, s.EndedBy = &now, &by
	if err := record(&s); err != nil {
		return Silence{}, err
	}
	return s, e.withSilences(func(list []Silence) []Silence {
		if j := slices.IndexFunc(list, func(x Silence) bool { return x.ID == id }); j >= 0 {
			list[j] = s
		}
		return list
	})
}

// withSilences changes the list, writes it and applies it. A list that cannot
// be written stays as it was.
func (e *Engine) withSilences(change func([]Silence) []Silence) error {
	e.mu.Lock()
	was := e.silences
	e.silences, e.dirty = change(slices.Clone(was)), true
	e.quiet(e.o.Clock.Now())
	e.mu.Unlock()
	err := e.commit()
	if err != nil {
		e.mu.Lock()
		e.silences, e.dirty = was, true
		e.quiet(e.o.Clock.Now())
		e.mu.Unlock()
	}
	return err
}

// SeenBy returns what somebody sees of a silence. Whoever has a limit sees
// those that name something of theirs, or nothing in particular, without the
// names of others; then neither its reason nor who wrote it are shown, and
// whole is false (FR-023).
func (s *Silence) SeenBy(scope access.Scope, set *definitions.Set) (out Silence, whole, ok bool) {
	if scope.All() {
		return *s, true, true
	}
	out = *s
	named, seen := 0, 0
	for _, l := range []struct {
		kind string
		list *[]string
	}{{definitions.ByTrunk, &out.Trunks}, {definitions.ByNode, &out.Nodes}, {definitions.ByTenant, &out.Tenants}} {
		named += len(*l.list)
		*l.list = slices.DeleteFunc(slices.Clone(*l.list), func(n string) bool {
			a := Alert{Object: Object{Kind: l.kind, Name: n, Tenant: tenantOf(set, l.kind, n)}}
			return !a.Visible(scope)
		})
		seen += len(*l.list)
	}
	if named > 0 && seen == 0 {
		return Silence{}, false, false
	}
	if whole = named > 0 && named == seen; !whole {
		out.Reason, out.CreatedBy, out.EndedBy = "", state.Actor{}, nil
	}
	return out, whole, true
}
