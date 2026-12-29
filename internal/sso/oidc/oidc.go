// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package oidc

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	upstream "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/sso"
)

const (
	// StateFor is how long somebody can take at the provider.
	StateFor = 10 * time.Minute
	// maxPending are the sign-ins at the provider at once; the oldest one
	// gives its place.
	maxPending = 1000
	// discoverEvery is how old the addresses of the provider can be.
	discoverEvery = 24 * time.Hour
	maxRedirects  = 5
)

// signatures that are accepted, whatever the provider offers: never "none",
// nor those with the secret of the client.
var signatures = []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA"}

// Options of a provider.
type Options struct {
	Config   config.OIDC // with its defaults
	Secret   func() (string, error)
	Callback string // address to which the provider returns people
	Clock    clock.Clock
}

// Provider is a provider of OpenID Connect.
type Provider struct {
	o      Options
	client *http.Client

	mu      sync.Mutex
	found   *upstream.Provider // nil until it answered
	foundAt time.Time
	pending map[string]*pending // by state
}

type pending struct {
	nonce, verifier string
	at              time.Time
	begun           sso.Begun
}

// New prepares a provider. It does not ask it anything yet.
func New(o Options) (*Provider, error) {
	t, err := sso.TLS(o.Config.CAFile, "")
	if err != nil {
		return nil, err
	}
	base := &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: sso.Dialer().DialContext, TLSClientConfig: t, TLSHandshakeTimeout: sso.Timeout, MaxIdleConns: 2, IdleConnTimeout: time.Minute, ForceAttemptHTTP2: true}
	return &Provider{o: o, pending: map[string]*pending{}, client: &http.Client{
		Timeout: sso.Timeout, Transport: &bounded{base, sso.NewGate()},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirections")
			}
			return nil // bounded looks at where it goes
		},
	}}, nil
}

// bounded is the only way to a provider: encrypted, few requests at once, and
// answers of a limited size.
type bounded struct {
	next http.RoundTripper
	gate sso.Gate
}

func safe(u *url.URL) bool {
	return u.Scheme == "https" && u.Host != "" || u.Scheme == "http" && sso.ThisHost(u.Hostname())
}

func (b *bounded) RoundTrip(r *http.Request) (*http.Response, error) {
	if !safe(r.URL) {
		return nil, errors.New("the provider leads to an address without encryption")
	}
	select {
	case b.gate <- struct{}{}:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	defer func() { <-b.gate }()
	resp, err := b.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	all, err := io.ReadAll(io.LimitReader(resp.Body, sso.MaxAnswer+1))
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if len(all) > sso.MaxAnswer {
		return nil, fmt.Errorf("the answer of the provider has more than %d bytes", sso.MaxAnswer)
	}
	resp.Body = io.NopCloser(strings.NewReader(string(all)))
	return resp, nil
}

func (p *Provider) with(ctx context.Context) context.Context {
	return upstream.ClientContext(ctx, p.client)
}

// discover returns the addresses of the provider. Those that are known stay
// while it does not answer.
func (p *Provider) discover(ctx context.Context) (*upstream.Provider, error) {
	p.mu.Lock()
	found, at := p.found, p.foundAt
	p.mu.Unlock()
	if found != nil && p.o.Clock.Now().Sub(at) < discoverEvery {
		return found, nil
	}
	next, err := upstream.NewProvider(p.with(ctx), p.o.Config.Issuer)
	if err == nil {
		e := next.Endpoint()
		for _, s := range []string{e.AuthURL, e.TokenURL} {
			if u, bad := url.Parse(s); bad != nil || !safe(u) {
				err = errors.New("the provider gives an address without encryption")
			}
		}
	}
	if err != nil {
		if found != nil {
			return found, nil
		}
		return nil, err
	}
	p.mu.Lock()
	p.found, p.foundAt = next, p.o.Clock.Now()
	p.mu.Unlock()
	return next, nil
}

func (p *Provider) oauth(found *upstream.Provider) (*oauth2.Config, error) {
	secret, err := p.o.Secret()
	if err != nil {
		return nil, err
	}
	return &oauth2.Config{ClientID: p.o.Config.ClientID, ClientSecret: secret, Endpoint: found.Endpoint(), RedirectURL: p.o.Callback, Scopes: p.o.Config.Scopes}, nil
}

// Test asks the provider for its addresses and its keys, now.
func (p *Provider) Test(ctx context.Context) error {
	p.mu.Lock()
	p.foundAt = time.Time{}
	was := p.found
	p.found = nil
	p.mu.Unlock()
	found, err := p.discover(ctx)
	if err != nil {
		p.mu.Lock()
		if p.found == nil {
			p.found = was
		}
		p.mu.Unlock()
		return err
	}
	var about struct {
		Keys string `json:"jwks_uri"`
	}
	if err := found.Claims(&about); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, about.Keys, nil)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil || resp.StatusCode != http.StatusOK || len(set.Keys) == 0 {
		return fmt.Errorf("the provider gives no keys: status %d", resp.StatusCode)
	}
	if _, err := p.o.Secret(); err != nil {
		return err
	}
	return nil
}

func random() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Begin starts a sign-in. It returns the address at the provider, and the
// state that the browser has to keep to prove that it was the one.
func (p *Provider) Begin(ctx context.Context, begun sso.Begun) (address, state string, err error) {
	found, err := p.discover(ctx)
	if err != nil {
		return "", "", err
	}
	c, err := p.oauth(found)
	if err != nil {
		return "", "", err
	}
	now := p.o.Clock.Now()
	x := &pending{nonce: random(), verifier: oauth2.GenerateVerifier(), at: now, begun: begun}
	state = random()
	p.mu.Lock()
	defer p.mu.Unlock()
	oldest := ""
	for s, o := range p.pending {
		if now.Sub(o.at) >= StateFor {
			delete(p.pending, s)
		} else if oldest == "" || o.at.Before(p.pending[oldest].at) {
			oldest = s
		}
	}
	if len(p.pending) >= maxPending {
		delete(p.pending, oldest)
	}
	p.pending[state] = x
	return c.AuthCodeURL(state, upstream.Nonce(x.nonce), oauth2.S256ChallengeOption(x.verifier)), state, nil
}

// take returns the sign-in of a state, which can be used only once.
func (p *Provider) take(state string) *pending {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.pending[state]
	delete(p.pending, state)
	if x == nil || p.o.Clock.Now().Sub(x.at) >= StateFor {
		return nil
	}
	return x
}

// Finish returns who came back. kept is the state that their browser kept,
// and q what the provider put in the address.
func (p *Provider) Finish(ctx context.Context, kept string, q url.Values) (sso.Back, error) {
	if kept == "" || subtle.ConstantTimeCompare([]byte(kept), []byte(q.Get("state"))) != 1 {
		return sso.Back{}, sso.ErrOver
	}
	x := p.take(kept)
	if x == nil {
		return sso.Back{}, sso.ErrOver
	}
	out := sso.Back{Begun: x.begun}
	if said := q.Get("error"); said != "" {
		if said == "access_denied" {
			return out, sso.ErrRefused
		}
		return out, fmt.Errorf("the provider answered %q", short(said))
	}
	found, err := p.discover(ctx)
	if err != nil {
		return out, err
	}
	c, err := p.oauth(found)
	if err != nil {
		return out, err
	}
	t, err := c.Exchange(p.with(ctx), q.Get("code"), oauth2.VerifierOption(x.verifier))
	if err != nil {
		return out, plain(err)
	}
	raw, _ := t.Extra("id_token").(string)
	if raw == "" {
		return out, errors.New("the provider gave no token of identity")
	}
	id, err := p.verify(ctx, found, raw)
	if err != nil {
		return out, err
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(x.nonce)) != 1 {
		return out, errors.New("the token of identity is of another sign-in")
	}
	out.Person, err = p.person(ctx, found, id, t)
	out.Refresh = refreshOf(t)
	return out, err
}

func refreshOf(t *oauth2.Token) sso.Refresh {
	r := sso.Refresh{Token: t.RefreshToken}
	if n, ok := t.Extra("refresh_expires_in").(float64); ok && n > 0 && n < 1e9 {
		r.For = time.Duration(n) * time.Second
	}
	return r
}

// verify checks a token of identity: who signed it, for whom and until when.
func (p *Provider) verify(ctx context.Context, found *upstream.Provider, raw string) (*upstream.IDToken, error) {
	id, err := found.VerifierContext(p.with(ctx), &upstream.Config{ClientID: p.o.Config.ClientID, SupportedSigningAlgs: signatures, Now: p.o.Clock.Now}).Verify(p.with(ctx), raw)
	if err != nil {
		return nil, fmt.Errorf("the token of identity is not valid: %w", err)
	}
	var to struct {
		Party string `json:"azp"`
	}
	if err := id.Claims(&to); err != nil {
		return nil, errors.New("the token of identity is not valid")
	}
	if to.Party != "" && to.Party != p.o.Config.ClientID || to.Party == "" && len(id.Audience) > 1 {
		return nil, errors.New("the token of identity is for another program")
	}
	if id.Subject == "" {
		return nil, errors.New("the token of identity says of nobody")
	}
	return id, nil
}

// person reads who somebody is and their groups, from the token of identity
// or, when it does not say them, from the provider.
func (p *Provider) person(ctx context.Context, found *upstream.Provider, id *upstream.IDToken, t *oauth2.Token) (sso.Person, error) {
	claims := map[string]json.RawMessage{}
	if err := id.Claims(&claims); err != nil {
		return sso.Person{}, errors.New("the token of identity is not valid")
	}
	if claims[p.o.Config.GroupsClaim] == nil && found.UserInfoEndpoint() != "" {
		more, err := p.userInfo(ctx, found, id.Subject, t)
		if err != nil {
			return sso.Person{}, err
		}
		for k, v := range more {
			if claims[k] == nil {
				claims[k] = v
			}
		}
	}
	return p.read(id.Subject, claims)
}

func (p *Provider) read(subject string, claims map[string]json.RawMessage) (sso.Person, error) {
	groups, err := Groups(claims[p.o.Config.GroupsClaim])
	if err != nil {
		return sso.Person{}, err
	}
	text := func(name string) (s string) {
		_ = json.Unmarshal(claims[name], &s) // it is only shown
		return s
	}
	return sso.Person{Subject: subject, Name: text(p.o.Config.NameClaim), Display: text("name"), Groups: groups}, nil
}

func (p *Provider) userInfo(ctx context.Context, found *upstream.Provider, subject string, t *oauth2.Token) (map[string]json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, found.UserInfoEndpoint(), nil)
	if err != nil {
		return nil, err
	}
	t.SetAuthHeader(req)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, plain(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, sso.ErrRefused
	default:
		return nil, fmt.Errorf("the provider answered %d about somebody", resp.StatusCode)
	}
	claims := map[string]json.RawMessage{}
	if err := json.NewDecoder(resp.Body).Decode(&claims); err != nil {
		return nil, errors.New("the provider gives an answer about somebody that is not valid")
	}
	var of string
	if json.Unmarshal(claims["sub"], &of) != nil || of != subject {
		return nil, errors.New("the provider answered about somebody else")
	}
	return claims, nil
}

// Again asks for the groups of somebody who signed in before. ErrRefused
// tells that their sign-in at the provider is over.
func (p *Provider) Again(ctx context.Context, subject string, r sso.Refresh) (sso.Person, sso.Refresh, error) {
	found, err := p.discover(ctx)
	if err != nil {
		return sso.Person{}, r, err
	}
	c, err := p.oauth(found)
	if err != nil {
		return sso.Person{}, r, err
	}
	t, err := c.TokenSource(p.with(ctx), &oauth2.Token{RefreshToken: r.Token}).Token()
	if err != nil {
		return sso.Person{}, r, plain(err)
	}
	next := refreshOf(t) // it keeps the former one when there is no other
	claims := map[string]json.RawMessage{}
	if raw, _ := t.Extra("id_token").(string); raw != "" {
		id, err := p.verify(ctx, found, raw)
		if err != nil {
			return sso.Person{}, next, err
		}
		if id.Subject != subject {
			return sso.Person{}, next, errors.New("the provider answered about somebody else")
		}
		if err := id.Claims(&claims); err != nil {
			return sso.Person{}, next, errors.New("the token of identity is not valid")
		}
	}
	if claims[p.o.Config.GroupsClaim] == nil {
		if found.UserInfoEndpoint() == "" {
			if len(claims) == 0 {
				return sso.Person{}, next, errors.New("the provider does not say the groups again")
			}
		} else {
			more, err := p.userInfo(ctx, found, subject, t)
			if err != nil {
				return sso.Person{}, next, err
			}
			claims[p.o.Config.GroupsClaim] = more[p.o.Config.GroupsClaim]
		}
	}
	x, err := p.read(subject, claims)
	return x, next, err
}

// plain is an error without what the provider wrote in its answer, which can
// have a secret. A refusal of the code or of the refresh token is ErrRefused.
func plain(err error) error {
	var r *oauth2.RetrieveError
	if !errors.As(err, &r) {
		var u *url.Error
		if errors.As(err, &u) {
			return u.Err // its address can have a secret
		}
		return err
	}
	if r.ErrorCode == "invalid_grant" {
		return sso.ErrRefused
	}
	status := 0
	if r.Response != nil {
		status = r.Response.StatusCode
	}
	return fmt.Errorf("the provider answered %d %q", status, short(r.ErrorCode))
}

func short(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// Groups reads the groups that a provider says: a list of texts, or one text.
// Without them there are none; anything else is an error, because it could
// mean anything.
func Groups(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []string{}, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return sso.Known([]string{one}), nil
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("the groups are not a list")
	}
	groups := make([]string, 0, min(len(list), sso.MaxGroups))
	for _, x := range list {
		var g *string
		if json.Unmarshal(x, &g) != nil || g == nil {
			return nil, errors.New("a group is not a text")
		}
		groups = append(groups, *g)
	}
	return sso.Known(groups), nil
}
