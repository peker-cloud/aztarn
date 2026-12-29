// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/sso"
)

// Kinds of a provider, which are also methods of a sign-in.
const (
	ProviderOIDC = "oidc"
	ProviderLDAP = "ldap"
)

// States of a provider.
const (
	ProviderUnknown = "unknown"
	ProviderAnswers = "answers"
	ProviderSilent  = "silent"
)

// SSO are the providers of accounts of the configuration. A name that is not
// one of them gives AZ-1323.
type SSO interface {
	Providers() []Provider
	// Begin and Finish are the two halves of a sign-in with OIDC.
	Begin(ctx context.Context, provider string, b sso.Begun) (address, state string, err error)
	Finish(ctx context.Context, provider, kept string, q url.Values) (sso.Back, error)
	// SignIn and Look are those of a directory.
	SignIn(ctx context.Context, provider, name, password string) (sso.Person, error)
	Look(ctx context.Context, provider, name string) (sso.Person, error)
	Test(ctx context.Context, provider string) error
	// Until is when a session that begins now ends without another answer of
	// the provider, and Began learns that it began.
	Until() time.Time
	Began(s session.Session, provider, subject string, r sso.Refresh)
}

// Providers is the answer of GET /sso/providers.
type Providers struct {
	Providers []Provider `json:"providers"`
}

// Provider is a provider of accounts of the configuration.
type Provider struct {
	Name      string     `json:"name"`
	Label     string     `json:"label"`      // for people
	Kind      string     `json:"kind"`       // `oidc` or `ldap`
	State     string     `json:"state"`      // `answers`, `silent`, or `unknown` until something was asked
	Since     *time.Time `json:"since"`      // of the state
	CheckedAt *time.Time `json:"checked_at"` // the last request to it
	Error     *string    `json:"error"`      // what happened, when it is silent
}

// Mappings is the answer of GET /sso/mappings.
type Mappings struct {
	Mappings []Mapping `json:"mappings"`
}

// Mapping gives roles and limits to the people of a group of a provider.
type Mapping struct {
	ID       string   `json:"id"`
	Provider string   `json:"provider"`
	Group    string   `json:"group"`
	Roles    []string `json:"roles"` // IDs
	Limits   Limits   `json:"limits"`
	Users    int      `json:"users"` // that have it since the last check of their groups
	Version  int      `json:"version"`
}

// MappingRequest is the body of POST /sso/mappings.
type MappingRequest struct {
	Provider string   `json:"provider"`
	Group    string   `json:"group"` // as the provider writes it
	Roles    []string `json:"roles"`
	Limits   Limits   `json:"limits"`
}

// MappingChange is the body of PUT /sso/mappings/{id}.
type MappingChange struct {
	Roles   []string `json:"roles"`
	Limits  Limits   `json:"limits"`
	Version int      `json:"version"` // the one that was read
}

// ChangedMapping is the answer to a change of a mapping.
type ChangedMapping struct {
	Mapping Mapping `json:"mapping"`
	Ended   Ended   `json:"ended"` // of whom had it
}

// ProviderTestRequest is the body of POST /sso/providers/{name}/test.
type ProviderTestRequest struct {
	Name string `json:"name"` // of a person, for a directory; can be left out
}

// ProviderTest says whether a provider answers, and what a person would get.
type ProviderTest struct {
	Answers bool          `json:"answers"`
	Error   *string       `json:"error"`
	Found   *bool         `json:"found"`  // null when nobody was looked for; false also for a disabled account
	Person  *WouldBeGiven `json:"person"` // when it was found
}

// WouldBeGiven is what a person of a provider would get with a sign-in.
type WouldBeGiven struct {
	Name        string              `json:"name"`
	Groups      []string            `json:"groups"`
	Mappings    []string            `json:"mappings"` // IDs; none: they cannot enter
	Roles       []string            `json:"roles"`
	Limits      Limits              `json:"limits"`
	Permissions []access.Permission `json:"permissions"`
}

func ssoEndpoints() []endpoint {
	return []endpoint{
		{
			method: http.MethodGet, path: "/sso/providers", doc: "The providers of accounts of the configuration, and whether they answer.",
			rule: manageUsers, answer: Providers{},
			serve: func(c *call) error { return c.answer(http.StatusOK, &Providers{c.Providers()}) },
		},
		{
			method: http.MethodPost, path: "/sso/providers/{name}/test", doc: "Asks a provider now and, with a directory, says what a person would get. It creates nothing. With a name it leaves an access record.",
			rule: manageUsers, records: []accesslog.Action{accesslog.SSOTest}, body: ProviderTestRequest{}, answer: ProviderTest{},
			serve: func(c *call) error {
				var in ProviderTestRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.TestProvider(c.vars["name"], in.Name))
			},
		},
		{
			method: http.MethodGet, path: "/sso/mappings", doc: "What each group of a provider gives.",
			rule: manageUsers, answer: Mappings{},
			serve: func(c *call) error { return c.answer(http.StatusOK, &Mappings{c.Mappings()}) },
		},
		{
			method: http.MethodPost, path: "/sso/mappings", doc: "Gives roles and limits to a group of a provider. People have it from their next sign-in or check. It leaves an audit record.",
			rule: manageUsers, body: MappingRequest{}, answer: Mapping{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in MappingRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateMapping(in))
			},
		},
		{
			method: http.MethodPut, path: "/sso/mappings/{id}", doc: "Changes the roles and limits of a mapping, at once for whoever has it. It leaves an audit record.",
			rule: manageUsers, body: MappingChange{}, answer: ChangedMapping{},
			serve: func(c *call) error {
				var in MappingChange
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.ChangeMapping(c.vars["id"], in))
			},
		},
		{
			method: http.MethodDelete, path: "/sso/mappings/{id}", doc: "Deletes a mapping. Whoever has no other one loses the access at once. It leaves an audit record.",
			rule: manageUsers, answer: ChangedMapping{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.DeleteMapping(c.vars["id"])) },
		},
	}
}

// Providers returns the providers of the configuration.
func (c *Caller) Providers() []Provider { return c.s.providers() }

func (s *Server) providers() []Provider {
	if s.o.SSO == nil {
		return []Provider{}
	}
	return s.o.SSO.Providers()
}

// Providers is that of a Caller, for the sign-in page. It has no error text:
// anybody can see it.
func (v *Visit) Providers() []Provider {
	l := v.s.providers()
	for i := range l {
		l[i].Error = nil
	}
	return l
}

func (s *Server) provider(name string) (*Provider, error) {
	for _, p := range s.providers() {
		if p.Name == name {
			return &p, nil
		}
	}
	return nil, errcode.New(errcode.APINotFound)
}

func (c *Caller) mapping(m *accounts.Mapping, users int) Mapping {
	return Mapping{ID: m.ID, Provider: m.Provider, Group: m.Group, Roles: array(m.Roles), Limits: limitsOf(&m.Limits), Users: users, Version: m.Version}
}

// Mappings returns every mapping, by provider and group.
func (c *Caller) Mappings() []Mapping {
	users := c.s.o.Accounts.MappingUsers()
	out := []Mapping{}
	for _, m := range c.s.o.Accounts.Mappings() {
		out = append(out, c.mapping(&m, users[m.ID]))
	}
	return out
}

// Mapping returns one.
func (c *Caller) Mapping(id string) (*Mapping, error) {
	m, err := c.s.o.Accounts.Mapping(id)
	if err != nil {
		return nil, err
	}
	return new(c.mapping(&m, c.s.o.Accounts.MappingUsers()[id])), nil
}

// CreateMapping gives something to a group.
func (c *Caller) CreateMapping(r MappingRequest) (*Mapping, error) {
	if _, err := c.s.provider(r.Provider); err != nil {
		return nil, invalid("provider is not one of the configuration")
	}
	m, err := c.s.o.Accounts.CreateMapping(c.by(), accounts.MappingValues{Provider: r.Provider, Group: r.Group, Roles: r.Roles, Limits: r.Limits.stored()}, c.s.o.Admin.RecordMapping(c.actor(), admin.ActionMappingCreate))
	if err != nil {
		return nil, err
	}
	return new(c.mapping(&m, 0)), nil
}

// ChangeMapping changes what a group gets.
func (c *Caller) ChangeMapping(id string, r MappingChange) (*ChangedMapping, error) {
	m, ended, err := c.s.o.Accounts.ChangeMapping(c.by(), id, r.Version, accounts.MappingValues{Roles: r.Roles, Limits: r.Limits.stored()}, c.s.o.Admin.RecordMapping(c.actor(), admin.ActionMappingChange))
	if err != nil {
		return nil, err
	}
	return &ChangedMapping{c.mapping(&m, c.s.o.Accounts.MappingUsers()[id]), endedOf(ended)}, nil
}

// DeleteMapping deletes one.
func (c *Caller) DeleteMapping(id string) (*ChangedMapping, error) {
	m, err := c.Mapping(id)
	if err != nil {
		return nil, err
	}
	ended, err := c.s.o.Accounts.DeleteMapping(id, c.s.o.Admin.RecordMapping(c.actor(), admin.ActionMappingDelete))
	if err != nil {
		return nil, err
	}
	return &ChangedMapping{*m, endedOf(ended)}, nil
}

func (s *Server) given(provider string, p *sso.Person) *WouldBeGiven {
	x := s.o.Accounts.Given(provider, p.Groups)
	return &WouldBeGiven{Name: p.Name, Groups: array(p.Groups), Mappings: array(x.Mappings), Roles: array(x.Roles), Limits: limitsOf(&x.Limits), Permissions: array(x.Permissions)}
}

func ofProvider(method, provider string, groups, roles []string) *accesslog.Object {
	return &accesslog.Object{Method: method, Provider: provider, Groups: slices.Clone(groups[:min(len(groups), accesslog.MaxGroups)]), Roles: roles}
}

// TestProvider asks a provider whether it answers and, for a directory with
// the name of somebody, what they would get.
func (c *Caller) TestProvider(provider, name string) (*ProviderTest, error) {
	p, err := c.s.provider(provider)
	if err != nil {
		return nil, err
	}
	if name != "" && p.Kind != ProviderLDAP {
		return nil, invalid("name is for a directory: with OIDC there is a trial sign-in in the web interface")
	}
	out := &ProviderTest{}
	if name == "" {
		err = c.s.o.SSO.Test(c.ctx, provider)
	} else {
		var x sso.Person
		if x, err = c.s.o.SSO.Look(c.ctx, provider, name); err == nil {
			out.Person = c.s.given(provider, &x)
		}
		found := err == nil
		if found || errors.Is(err, sso.ErrRefused) {
			out.Found, err = &found, nil
		}
		o := ofProvider(ProviderLDAP, provider, x.Groups, nil)
		if out.Person != nil {
			o.Roles = out.Person.Roles
		}
		if werr := c.record(accesslog.Record{Action: accesslog.SSOTest, Object: o}); werr != nil {
			return nil, werr
		}
	}
	if err != nil {
		if c.ctx.Err() != nil {
			return nil, err
		}
		out.Error = new(sso.Said(err))
		return out, nil
	}
	out.Answers = true
	return out, nil
}

// trials are the results of the trial sign-ins that nobody saw yet.
type trials struct {
	mu  sync.Mutex
	all map[string]trial
}

type trial struct {
	of       string // ID of the administrator who began it
	at       time.Time
	provider string
	given    *WouldBeGiven
}

const (
	trialFor  = 10 * time.Minute
	maxTrials = 100
)

func (t *trials) keep(x trial, now time.Time) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.all == nil {
		t.all = map[string]trial{}
	}
	oldest := ""
	for id, o := range t.all {
		if now.Sub(o.at) >= trialFor {
			delete(t.all, id)
		} else if oldest == "" || o.at.Before(t.all[oldest].at) {
			oldest = id
		}
	}
	if len(t.all) >= maxTrials {
		delete(t.all, oldest)
	}
	id := requestID(now)
	x.at = now
	t.all[id] = x
	return id
}

func (t *trials) take(id, of string, now time.Time) *trial {
	t.mu.Lock()
	defer t.mu.Unlock()
	x, ok := t.all[id]
	if !ok || x.of != of {
		return nil
	}
	delete(t.all, id)
	if now.Sub(x.at) >= trialFor {
		return nil
	}
	return &x
}

// Trial returns the provider and the result of a trial sign-in of this
// caller, once, and records that it was seen. nil: there is none.
func (c *Caller) Trial(id string) (provider string, given *WouldBeGiven, err error) {
	x := c.s.trials.take(id, c.who.ID, c.s.o.Clock.Now())
	if x == nil {
		return "", nil, nil
	}
	if err := c.record(accesslog.Record{Action: accesslog.SSOTest, Object: ofProvider(ProviderOIDC, x.provider, x.given.Groups, x.given.Roles)}); err != nil {
		return "", nil, err
	}
	return x.provider, x.given, nil
}

// GoToProvider begins a sign-in at a provider of OIDC. It returns its
// address, and what the browser has to keep until it returns. trial is for
// who manages users.
func (v *Visit) GoToProvider(provider, next, zone string, trial bool) (address, state string, err error) {
	p, err := v.s.provider(provider)
	if err != nil {
		return "", "", err
	}
	if p.Kind != ProviderOIDC {
		return "", "", errcode.New(errcode.APINotFound)
	}
	b := sso.Begun{Next: next, Zone: zone}
	if trial {
		if v.Session == nil || v.Session.Kind != session.Normal {
			return "", "", errcode.New(errcode.APIUnauthenticated)
		}
		if _, err := access.Decide(v.Who, manageUsers); err != nil {
			return "", "", err
		}
		b.Trial = v.Who.ID
	}
	address, state, err = v.s.o.SSO.Begin(v.ctx, provider, b)
	return address, state, v.said(p, err)
}

// said is the error of a provider for whoever signs in.
func (v *Visit) said(p *Provider, err error) error {
	switch {
	case err == nil || v.ctx.Err() != nil:
		return err
	case errors.Is(err, sso.ErrRefused):
		return errcode.New(errcode.AccountRefused)
	case errors.Is(err, sso.ErrOver):
		return errcode.New(errcode.SignInOver)
	}
	return errcode.Wrap(errcode.ProviderFailed, err, p.Label)
}

// Returned is where a sign-in at a provider leads to.
type Returned struct {
	Entry
	Next  string
	Trial string // of the result of a trial, which signs nobody in
}

// ComeBack is the second half: kept is what the browser kept, and q what the
// provider says.
func (v *Visit) ComeBack(c *Caller, provider, kept string, q url.Values) (Returned, error) {
	p, err := v.s.provider(provider)
	if err != nil {
		return Returned{}, err
	}
	if p.Kind != ProviderOIDC {
		return Returned{}, errcode.New(errcode.APINotFound)
	}
	defer v.took(ProviderOIDC)()
	b, err := v.s.o.SSO.Finish(v.ctx, provider, kept, q)
	out := Returned{Next: b.Next}
	if b.Trial != "" {
		if err != nil {
			return out, v.said(p, err)
		}
		out.Trial = v.s.trials.keep(trial{of: b.Trial, provider: provider, given: v.s.given(provider, &b.Person)}, v.s.o.Clock.Now())
		return out, nil
	}
	out.Entry, err = v.proven(c, p, &b.Person, b.Refresh, b.Zone, err)
	return out, err
}

// EnterDirectory signs a person in with the name and password that they have
// in a directory. Whatever is wrong gives AZ-1701.
func (v *Visit) EnterDirectory(c *Caller, provider, name, password, zone string) (Entry, error) {
	p, err := v.s.provider(provider)
	if err != nil || p.Kind != ProviderLDAP {
		return Entry{}, invalid("with is not a directory")
	}
	defer v.took(ProviderLDAP)()
	if err := v.tooMany(ProviderLDAP); err != nil {
		return Entry{}, err
	}
	x, err := v.s.o.SSO.SignIn(v.ctx, provider, name, password)
	return v.proven(c, p, &x, sso.Refresh{}, zone, err)
}

// proven opens the session of somebody for whom a provider vouched, and makes
// their account the first time.
func (v *Visit) proven(c *Caller, p *Provider, x *sso.Person, r sso.Refresh, zone string, err error) (Entry, error) {
	object := ofProvider(p.Kind, p.Name, x.Groups, nil)
	if err != nil {
		err = v.refusedSignIn(p.Kind, accounts.Signed{}, v.said(p, err))
		v.attempt = object
		return Entry{}, err
	}
	by := state.Actor{Kind: state.ActorUser, From: v.From.String(), Client: c.client}
	in, err := v.s.o.Accounts.Enter(accounts.Proven{Provider: p.Name, Subject: x.Subject, Name: x.Name, Display: x.Display, Groups: x.Groups}, by, func(new accounts.Change) accounts.Recorder {
		action := admin.ActionUserChange
		if new == accounts.Created {
			action = admin.ActionUserCreate
		}
		return func(ch accounts.Changed) error {
			who := by
			who.ID, who.User = ch.After.ID, ch.After.Name
			return v.s.o.Admin.RecordUser(who, action)(ch)
		}
	})
	if err != nil {
		err = v.refusedSignIn(p.Kind, in, err)
		v.attempt = object
		return Entry{}, err
	}
	object.Roles = in.User.Roles
	return v.open(c, in, zone, object, &proof{p.Name, x.Subject, r})
}

type proof struct {
	provider, subject string
	refresh           sso.Refresh
}

// begin opens a session. That of somebody of a provider ends when it does
// not confirm their groups any more.
func (v *Visit) begin(who *access.Identity, kind session.Kind, zone string, of *proof, audit func(session.Session) error) (string, error) {
	var until *time.Time
	if of != nil {
		until = new(v.s.o.SSO.Until())
	}
	x, text, err := v.s.o.Sessions.BeginUntil(who, kind, v.From, zone, until, audit)
	if err == nil && of != nil {
		v.s.o.SSO.Began(x, of.provider, of.subject, of.refresh)
	}
	return text, err
}

// ProviderLabel is the name of a provider for people.
func (c *Caller) ProviderLabel(name string) string {
	if p, err := c.s.provider(name); err == nil {
		return cmp.Or(p.Label, name)
	}
	return name
}
