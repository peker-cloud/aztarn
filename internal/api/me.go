// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
)

// Limits are the tenants, trunks and nodes that somebody is limited to.
// Without any, everything is visible.
type Limits struct {
	Tenants []string `json:"tenants"`
	Trunks  []string `json:"trunks"`
	Nodes   []string `json:"nodes"`
}

func limitsOf(l *accounts.Limits) Limits {
	return Limits{array(l.Tenants), array(l.Trunks), array(l.Nodes)}
}

func (l *Limits) stored() accounts.Limits {
	return accounts.Limits{Tenants: l.Tenants, Trunks: l.Trunks, Nodes: l.Nodes}
}

// Me is the answer of GET /me: who asks.
type Me struct {
	Kind         string              `json:"kind"` // `user` or `token`
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	DisplayName  *string             `json:"display_name"`
	Provider     *string             `json:"provider"`    // that confirms who the person is; null for a local account and a token
	Roles        []string            `json:"roles"`       // IDs; empty for a token
	Permissions  []access.Permission `json:"permissions"` // that who asks has now
	Limits       Limits              `json:"limits"`      // of its own
	SecondFactor bool                `json:"second_factor"`
	ExpiresAt    *time.Time          `json:"expires_at"` // of a token
	Owner        *TokenOwner         `json:"owner"`      // of a token; null for one of a program
	Effective    Effective           `json:"effective"`  // what this request can do: of a token with an owner, what both can
}

// Sessions is the answer of GET /me/sessions.
type Sessions struct {
	Sessions []Session `json:"sessions"` // the last one that was used first
}

// Session is an open session of the web interface.
type Session struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // `normal` or `monitoring`
	BeganAt    time.Time `json:"began_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	From       string    `json:"from"`    // address
	Current    bool      `json:"current"` // the one of this request
}

func meEndpoints() []endpoint {
	person, ends := access.Rule{Person: true}, []accesslog.Action{accesslog.SessionEnd}
	return []endpoint{
		{
			method: http.MethodGet, path: "/me", doc: "Who the request is of, with their permissions and limits.",
			rule: access.Rule{Anyone: true}, answer: Me{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.Me()) },
		},
		{
			method: http.MethodGet, path: "/me/sessions", doc: "The open sessions of the person who asks. A token with an owner can read them too.",
			rule: access.Rule{Person: true, Reads: true}, answer: Sessions{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.MySessions()) },
		},
		{
			method: http.MethodDelete, path: "/me/sessions/{id}", doc: "Ends one of the own sessions.",
			rule: person, records: ends, answer: Sessions{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.EndMySession(c.vars["id"])) },
		},
	}
}

// scopeLimits are the limits of a token.
func scopeLimits(s access.Scope) Limits {
	if l := s.Limits(); len(l) > 0 {
		return Limits{array(l[0].Tenants), array(l[0].Trunks), array(l[0].Nodes)}
	}
	return Limits{[]string{}, []string{}, []string{}}
}

// Me returns who asks.
func (c *Caller) Me() (*Me, error) {
	m := &Me{Kind: string(c.who.Kind), ID: c.who.ID, Name: c.who.Name, Roles: []string{}, Permissions: array(c.who.Permissions), Limits: scopeLimits(c.who.Scope), Effective: Effective{array(c.who.Permissions), allLimits(c.who.Scope)}}
	if c.who.Kind != access.KindUser {
		if !c.who.ExpiresAt.IsZero() {
			m.ExpiresAt = &c.who.ExpiresAt
		}
		if o := c.who.Owner; o != nil {
			m.Owner = &TokenOwner{o.ID, &o.Name}
			if t, err := c.Token(c.who.ID); err == nil {
				m.Limits = t.Limits
			}
		}
		return m, nil
	}
	u, err := c.s.o.Accounts.User(c.who.ID)
	if err != nil {
		return nil, err
	}
	m.DisplayName, m.Provider, m.Roles, m.Limits, m.SecondFactor = text(u.DisplayName), text(u.Provider), array(u.Roles), limitsOf(&u.Limits), u.TOTP != nil
	return m, nil
}

func (c *Caller) sessionsOf(who access.Ref) *Sessions {
	out := &Sessions{Sessions: []Session{}}
	if c.s.o.Sessions == nil {
		return out
	}
	for _, x := range c.s.o.Sessions.List(who) {
		out.Sessions = append(out.Sessions, Session{ID: x.ID, Kind: string(x.Kind), BeganAt: x.BeganAt, LastUsedAt: x.LastUsedAt, From: x.From.String(), Current: x.ID == c.session})
	}
	return out
}

// MySessions returns the own sessions.
func (c *Caller) MySessions() *Sessions {
	who, _ := c.who.Holder()
	return c.sessionsOf(who)
}

// EndMySession ends one of them, and returns the others.
func (c *Caller) EndMySession(id string) (*Sessions, error) {
	if !slices.ContainsFunc(c.MySessions().Sessions, func(x Session) bool { return x.ID == id }) {
		return nil, errcode.New(errcode.APINotFound)
	}
	c.s.o.Sessions.EndFor(id, session.Ended) // which records it
	return c.MySessions(), nil
}

// EndMyOtherSessions ends every session but this one.
func (c *Caller) EndMyOtherSessions() int {
	return c.s.o.Sessions.EndAll(c.who.Ref(), c.session, session.Ended)
}

// The rest is only for the pages: a program uses a token (008 FR-027). Each
// change asks for the password again.

// ChangeMyPassword replaces the own password, and ends the other sessions.
func (c *Caller) ChangeMyPassword(current, password string) error {
	if err := c.s.o.Accounts.Verify(c.ctx, c.who.ID, current); err != nil {
		return err
	}
	return c.choosePassword(password)
}

// EnrolMyFactor sets the own second factor, or replaces it, and returns the
// recovery codes.
func (c *Caller) EnrolMyFactor(current, code string) ([]string, error) {
	if err := c.s.o.Accounts.Verify(c.ctx, c.who.ID, current); err != nil {
		return nil, err
	}
	return c.enrol(code)
}

// RemoveMyFactor removes the own second factor, when no role requires it.
func (c *Caller) RemoveMyFactor(current string) error {
	if err := c.s.o.Accounts.Verify(c.ctx, c.who.ID, current); err != nil {
		return err
	}
	if c.FactorRequired() {
		return errcode.New(errcode.APINotFound)
	}
	was := c.who.Generation
	c.s.o.Sessions.Follow(c.session, was+1)
	_, err := c.s.o.Accounts.RemoveFactor(c.by(), c.who.ID, c.s.o.Admin.RecordUser(c.actor(), admin.ActionUserSecondFactor))
	if err != nil {
		c.s.o.Sessions.Follow(c.session, was)
	}
	return err
}

// MyNewCodes replaces the own recovery codes.
func (c *Caller) MyNewCodes(current string) ([]string, error) {
	if err := c.s.o.Accounts.Verify(c.ctx, c.who.ID, current); err != nil {
		return nil, err
	}
	return c.s.o.Accounts.NewRecovery(c.who.ID, func() error {
		return c.s.o.Admin.Record(c.actor(), admin.ActionUserSecondFactor, c.who.ID, "recovery_codes: new")
	})
}

// FactorRequired tells whether a role of the person requires a second factor.
func (c *Caller) FactorRequired() bool {
	u, err := c.s.o.Accounts.User(c.who.ID)
	return err == nil && slices.ContainsFunc(u.Roles, func(id string) bool {
		r, err := c.s.o.Accounts.Role(id)
		return err == nil && r.SecondFactor
	})
}

// CodesLeft is how many recovery codes the person has.
func (c *Caller) CodesLeft() int {
	u, err := c.s.o.Accounts.User(c.who.ID)
	if err != nil {
		return 0
	}
	return len(u.Recovery)
}

func (c *Caller) by() accounts.By { return accounts.By{Who: c.who, Actor: c.actor()} }
