// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/sso"
	"github.com/peker-cloud/aztarn/internal/sso/ldap"
	"github.com/peker-cloud/aztarn/internal/sso/oidc"
)

const (
	ssoTick  = 2 * time.Second
	ssoRetry = 5 * time.Minute // after a check without an answer
	ssoSoon  = 30 * time.Second
	ssoCheck = 5 * time.Minute // most of the time of one round of a provider
)

// signOn are the providers of accounts of the configuration (008 R-11, R-12):
// their state, and the check of the groups of whoever came in through them.
type signOn struct {
	rt   *Runtime
	list []*provider
}

type provider struct {
	name, label string
	oidc        *oidc.Provider  // or
	ldap        *ldap.Directory //

	mu       sync.Mutex
	state    string
	since    time.Time
	asked    time.Time
	err      string
	next     time.Time // of the check of a directory, or of whether it answers
	sessions map[string]*followed
}

// followed is a session whose provider lets its groups be asked again. It is
// only in memory: after a restart the session ends at its limit.
type followed struct {
	owner, subject string
	refresh        sso.Refresh
	next           time.Time
}

func (rt *Runtime) newSignOn(cfg *config.Config) (*signOn, error) {
	s := &signOn{rt: rt}
	for _, c := range cfg.SSO.OIDC {
		c = c.WithDefaults()
		p, err := oidc.New(oidc.Options{
			Config: c, Clock: rt.Clock, Secret: func() (string, error) { return c.Secret(config.HostEnv()) },
			Callback: strings.TrimRight(cfg.SSO.PublicURL, "/") + "/sso/" + c.Name + "/callback",
		})
		if err != nil {
			return nil, errcode.Wrap(errcode.ProviderFailed, err, c.Name)
		}
		s.list = append(s.list, &provider{name: c.Name, label: c.Label, oidc: p})
	}
	for _, c := range cfg.SSO.LDAP {
		c = c.WithDefaults()
		p, err := ldap.New(ldap.Options{Config: c, Password: func() (string, error) { return c.Password(config.HostEnv()) }})
		if err != nil {
			return nil, errcode.Wrap(errcode.ProviderFailed, err, c.Name)
		}
		s.list = append(s.list, &provider{name: c.Name, label: c.Label, ldap: p})
	}
	for _, p := range s.list {
		p.state, p.sessions = api.ProviderUnknown, map[string]*followed{}
	}
	return s, nil
}

func (p *provider) kind() string {
	if p.oidc != nil {
		return api.ProviderOIDC
	}
	return api.ProviderLDAP
}

// Providers implements api.SSO.
func (s *signOn) Providers() []api.Provider {
	out := make([]api.Provider, 0, len(s.list))
	for _, p := range s.list {
		p.mu.Lock()
		x := api.Provider{Name: p.name, Label: p.label, Kind: p.kind(), State: p.state}
		if p.state != api.ProviderUnknown {
			x.Since, x.CheckedAt = new(p.since), new(p.asked)
		}
		if p.state == api.ProviderSilent {
			x.Error = new(p.err)
		}
		p.mu.Unlock()
		out = append(out, x)
	}
	return out
}

func (s *signOn) of(name, kind string) (*provider, error) {
	for _, p := range s.list {
		if p.name == name && (kind == "" || p.kind() == kind) {
			return p, nil
		}
	}
	return nil, errcode.New(errcode.APINotFound)
}

// said learns from the answer to a request whether a provider answers.
func (s *signOn) said(ctx context.Context, p *provider, err error) error {
	result, now := "ok", s.rt.Clock.Now()
	switch {
	case errors.Is(err, sso.ErrOver):
		return err // nobody asked it
	case errors.Is(err, sso.ErrRefused):
		result = "refused"
	case errors.Is(context.Cause(ctx), context.Canceled):
		return err // whoever asked left
	case err != nil:
		result = "error"
	}
	s.rt.Metrics.Counter("collector_sso_requests_total", p.name, result).Inc()
	next, up := api.ProviderAnswers, 1.0
	if result == "error" {
		next, up = api.ProviderSilent, 0
	}
	p.mu.Lock()
	was := p.state
	p.asked = now
	if next != was {
		p.state, p.since = next, now
	}
	if err != nil {
		p.err = sso.Said(err)
	}
	p.mu.Unlock()
	s.rt.Metrics.Gauge("collector_sso_up", p.name).Set(up)
	if next != was && !(was == api.ProviderUnknown && next == api.ProviderAnswers) {
		e := observe.Event{Type: observe.EventProviderState, Subject: p.name, Value: up, Unit: "items", Reason: next}
		if err != nil {
			e.Detail = sso.Said(err)
		}
		s.rt.Events.Add(e)
	}
	return err
}

// Begin implements api.SSO.
func (s *signOn) Begin(ctx context.Context, name string, b sso.Begun) (address, kept string, err error) {
	p, err := s.of(name, api.ProviderOIDC)
	if err != nil {
		return "", "", err
	}
	address, kept, err = p.oidc.Begin(ctx, b)
	if err != nil { // the addresses of the provider are known already most times
		err = s.said(ctx, p, err)
	}
	return address, kept, err
}

// Finish implements api.SSO.
func (s *signOn) Finish(ctx context.Context, name, kept string, q url.Values) (sso.Back, error) {
	p, err := s.of(name, api.ProviderOIDC)
	if err != nil {
		return sso.Back{}, err
	}
	b, err := p.oidc.Finish(ctx, kept, q)
	return b, s.said(ctx, p, err)
}

// SignIn implements api.SSO.
func (s *signOn) SignIn(ctx context.Context, name, user, password string) (sso.Person, error) {
	p, err := s.of(name, api.ProviderLDAP)
	if err != nil {
		return sso.Person{}, err
	}
	x, err := p.ldap.SignIn(ctx, user, password)
	return x, s.said(ctx, p, err)
}

// Look implements api.SSO.
func (s *signOn) Look(ctx context.Context, name, user string) (sso.Person, error) {
	p, err := s.of(name, api.ProviderLDAP)
	if err != nil {
		return sso.Person{}, err
	}
	x, err := p.ldap.Look(ctx, user)
	return x, s.said(ctx, p, err)
}

// Test implements api.SSO.
func (s *signOn) Test(ctx context.Context, name string) error {
	p, err := s.of(name, "")
	if err != nil {
		return err
	}
	return s.test(ctx, p)
}

func (s *signOn) test(ctx context.Context, p *provider) error {
	if p.oidc != nil {
		return s.said(ctx, p, p.oidc.Test(ctx))
	}
	return s.said(ctx, p, p.ldap.Test(ctx))
}

// Until implements api.SSO.
func (s *signOn) Until() time.Time {
	return s.rt.Clock.Now().Add(s.rt.Config().SSO.SessionMax.D())
}

// every is the time between two checks. It is less than what a session lasts
// without one.
func (s *signOn) every() time.Duration {
	c := s.rt.Config().SSO
	return min(c.CheckEvery.D(), c.SessionMax.D()/2)
}

func (s *signOn) nextOf(r sso.Refresh) time.Time {
	d := s.every()
	if r.For > 0 {
		d = max(min(d, r.For/2), ssoSoon)
	}
	return s.rt.Clock.Now().Add(d)
}

// Began implements api.SSO.
func (s *signOn) Began(x session.Session, name, subject string, r sso.Refresh) {
	if p, err := s.of(name, api.ProviderOIDC); err == nil && r.Token != "" {
		p.mu.Lock()
		p.sessions[x.ID] = &followed{owner: x.Identity.ID, subject: subject, refresh: r, next: s.nextOf(r)}
		p.mu.Unlock()
	}
}

// run checks the groups until ctx ends. Each provider has its own turn: one
// that does not answer does not delay the others.
func (s *signOn) run(ctx context.Context) {
	var all sync.WaitGroup
	for _, p := range s.list {
		all.Go(func() {
			tick := s.rt.Clock.NewTicker(ssoTick)
			defer tick.Stop()
			for {
				s.check(ctx, p)
				select {
				case <-ctx.Done():
					return
				case <-tick.C():
				}
			}
		})
	}
	all.Wait()
}

func (s *signOn) check(ctx context.Context, p *provider) {
	ctx, cancel := context.WithTimeout(ctx, ssoCheck)
	defer cancel()
	p.mu.Lock()
	due := !s.rt.Clock.Now().Before(p.next)
	p.mu.Unlock()
	var err error
	if p.oidc != nil {
		s.checkSessions(ctx, p)
		if due {
			err = s.test(ctx, p)
		}
	} else if due {
		err = s.checkDirectory(ctx, p)
	}
	if !due || ctx.Err() != nil && errors.Is(context.Cause(ctx), context.Canceled) {
		return
	}
	next := s.every()
	if err != nil {
		next = min(next, ssoRetry)
	}
	p.mu.Lock()
	p.next = s.rt.Clock.Now().Add(next)
	p.mu.Unlock()
}

// confirm keeps what a provider said. The change is of the collector, and
// each one has its record.
func (s *signOn) confirm(list []accounts.Checked) error {
	if len(list) == 0 {
		return nil
	}
	_, err := s.rt.Accounts.Confirm(list, s.rt.Admin.RecordUser(state.Actor{Kind: state.ActorProcess, User: "collector"}, admin.ActionUserChange))
	if err != nil {
		s.rt.Log.Error("the groups that a provider confirmed were not kept", "error", err)
	}
	return err
}

// checkDirectory reads the groups of whoever has a session or a token.
func (s *signOn) checkDirectory(ctx context.Context, p *provider) error {
	ids, subjects := map[string]string{}, []string(nil)
	for _, u := range s.rt.Accounts.OfProvider(p.name) {
		if len(s.sessionsOf(u.ID)) > 0 || s.hasToken(u.ID) {
			ids[u.Subject] = u.ID
			subjects = append(subjects, u.Subject)
		}
	}
	if len(subjects) == 0 {
		return s.test(ctx, p)
	}
	var list []accounts.Checked
	err := s.said(ctx, p, p.ldap.Read(ctx, subjects, func(subject string, groups []string) {
		list = append(list, accounts.Checked{ID: ids[subject], Groups: groups})
	}))
	if kept := s.confirm(list); kept != nil {
		return kept
	}
	for _, x := range list {
		if x.Groups != nil {
			for _, o := range s.sessionsOf(x.ID) {
				s.rt.Sessions.Extend(o.ID, s.Until())
			}
		}
	}
	return err
}

func (s *signOn) sessionsOf(user string) []session.Session {
	if s.rt.Sessions == nil {
		return nil
	}
	return s.rt.Sessions.List(access.Ref{Kind: access.KindUser, ID: user})
}

func (s *signOn) hasToken(user string) bool {
	now := s.rt.Clock.Now()
	for _, t := range s.rt.APITokens.Of(user) {
		if t.State(now) == access.TokenValid {
			return true
		}
	}
	return false
}

// checkSessions asks again for the groups of the sessions whose turn it is.
// It stops when the provider does not answer: the next turn goes on.
func (s *signOn) checkSessions(ctx context.Context, p *provider) {
	now := s.rt.Clock.Now()
	due := map[string]*followed{}
	p.mu.Lock()
	for id, x := range p.sessions {
		if s.rt.Sessions == nil || !s.rt.Sessions.Open(id) {
			delete(p.sessions, id)
		} else if !now.Before(x.next) {
			due[id] = x
		}
	}
	p.mu.Unlock()
	set := func(id string, r sso.Refresh, next time.Time) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if x := p.sessions[id]; x != nil {
			x.refresh, x.next = r, next
		}
	}
	var list []accounts.Checked
	var checked []string
	for id, x := range due {
		person, r, err := p.oidc.Again(ctx, x.subject, x.refresh)
		if s.said(ctx, p, err); errors.Is(err, sso.ErrRefused) {
			p.mu.Lock()
			delete(p.sessions, id)
			p.mu.Unlock()
			s.rt.Sessions.EndFor(id, session.Provider)
			continue
		}
		if err != nil {
			set(id, r, now.Add(min(s.every(), ssoRetry)))
			break
		}
		set(id, r, s.nextOf(r))
		list, checked = append(list, accounts.Checked{ID: x.owner, Groups: person.Groups}), append(checked, id)
	}
	if s.confirm(list) != nil {
		return
	}
	for _, id := range checked {
		s.rt.Sessions.Extend(id, s.Until())
	}
}
