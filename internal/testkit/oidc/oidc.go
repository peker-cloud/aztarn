// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package oidc is a provider of OpenID Connect for tests, which can also
// answer wrongly (spec 008 R-17).
package oidc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// ClientID and Secret are those of the only client.
const (
	ClientID = "aztarn"
	Secret   = "the secret of the client"
)

// Provider is one that is running.
type Provider struct {
	t   testing.TB
	srv *httptest.Server
	URL string // the issuer. Its host is localhost: another site than 127.0.0.1

	mu     sync.Mutex
	key    *ecdsa.PrivateKey
	kid    int
	person map[string]any // claims of who signs in next
	codes  map[string]code
	fresh  map[string]map[string]any // by refresh token
	n      int

	// Now is the time of its tokens. The rest is how it answers; tests change
	// it with Set.
	Now func() time.Time
	Faults
}

// Faults are the ways in which a provider can answer wrongly.
type Faults struct {
	Claims    func(map[string]any) // changes what the token of identity says
	Token     func(string) string  // changes the token of identity
	Answer    func(w http.ResponseWriter, path string) bool
	NoRefresh bool
	InInfo    bool // the groups are only in userinfo
	Info      func(map[string]any)
	Refused   bool // it does not renew
	LastsFor  int  // seconds of a refresh token, 0 does not say
	KeepKey   bool // signs with a key that it does not publish
	Denied    bool // the person says no
}

type code struct {
	claims           map[string]any
	nonce, challenge string
	redirect         string
}

// Start runs a provider until the test ends.
func Start(t testing.TB) *Provider {
	t.Helper()
	p := &Provider{t: t, codes: map[string]code{}, fresh: map[string]map[string]any{}, Now: time.Now}
	p.Rotate()
	p.srv = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.srv.Close)
	p.URL = strings.Replace(p.srv.URL, "127.0.0.1", "localhost", 1)
	return p
}

// Stop makes it not answer any more.
func (p *Provider) Stop() { p.srv.Close() }

// Set changes how it answers.
func (p *Provider) Set(f Faults) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Faults = f
}

// Clock gives it the time of the collector.
func (p *Provider) Clock(now func() time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Now = now
}

// Rotate gives it another key, and forgets the former one.
func (p *Provider) Rotate() {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		p.t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.key = k
	p.kid++
}

// Person chooses who signs in from now on. groups can be anything; nil
// leaves the claim out.
func (p *Provider) Person(name string, groups any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.person = map[string]any{"sub": "id-of-" + name, "preferred_username": name, "name": "Name of " + name}
	if groups != nil {
		p.person["groups"] = groups
	}
	for _, c := range p.fresh {
		if c["sub"] == p.person["sub"] {
			delete(c, "groups")
			maps.Copy(c, p.person)
		}
	}
}

func (p *Provider) next(kind string) string {
	p.n++
	return fmt.Sprintf("%s-%d-%s", kind, p.n, "secret")
}

func (p *Provider) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Answer != nil && p.Answer(w, r.URL.Path) {
		return
	}
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		write(w, 200, map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys", "userinfo_endpoint": p.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"ES256", "none", "HS256"}, "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	case "/keys":
		write(w, 200, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: p.key.Public(), KeyID: fmt.Sprint(p.kid), Algorithm: "ES256", Use: "sig"}}})
	case "/authorize":
		p.authorize(w, r)
	case "/token":
		p.token(w, r)
	case "/userinfo":
		c := p.fresh[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer access-of-")]
		if c == nil {
			write(w, 401, map[string]any{"error": "invalid_token"})
			return
		}
		c = maps.Clone(c)
		if p.Info != nil {
			p.Info(c)
		}
		write(w, 200, c)
	default:
		http.NotFound(w, r)
	}
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// authorize lets in whoever was chosen, without asking for a password.
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		http.Error(w, "the request is not whole", http.StatusBadRequest)
		return
	}
	back := url.Values{"state": {q.Get("state")}}
	if p.Denied {
		back.Set("error", "access_denied")
	} else {
		c := p.next("code")
		p.codes[c] = code{claims: maps.Clone(p.person), nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
		back.Set("code", c)
	}
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	} else if s, err := url.QueryUnescape(secret); err == nil {
		secret = s
	}
	refuse := func(what string) {
		write(w, 400, map[string]any{"error": what, "error_description": "about " + secret})
	}
	if id != ClientID || secret != Secret {
		refuse("invalid_client")
		return
	}
	var claims map[string]any
	nonce := ""
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		c, ok := p.codes[r.PostFormValue("code")]
		delete(p.codes, r.PostFormValue("code"))
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge || c.redirect != r.PostFormValue("redirect_uri") {
			refuse("invalid_grant")
			return
		}
		claims, nonce = c.claims, c.nonce
	case "refresh_token":
		was := r.PostFormValue("refresh_token")
		claims = p.fresh[was]
		delete(p.fresh, was)
		if claims == nil || p.Refused {
			refuse("invalid_grant")
			return
		}
	default:
		refuse("unsupported_grant_type")
		return
	}
	refresh := p.next("refresh")
	p.fresh[refresh] = claims
	out := map[string]any{"token_type": "Bearer", "access_token": "access-of-" + refresh, "expires_in": 300, "id_token": p.sign(claims, nonce)}
	if !p.NoRefresh {
		out["refresh_token"] = refresh
	}
	if p.LastsFor > 0 {
		out["refresh_expires_in"] = p.LastsFor
	}
	write(w, 200, out)
}

func (p *Provider) sign(person map[string]any, nonce string) string {
	now := p.Now()
	c := maps.Clone(person)
	maps.Copy(c, map[string]any{"iss": p.URL, "aud": ClientID, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()})
	if nonce != "" {
		c["nonce"] = nonce
	}
	if p.InInfo {
		delete(c, "groups")
	}
	if p.Claims != nil {
		p.Claims(c)
	}
	key := p.key
	if p.KeepKey {
		key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: key, KeyID: fmt.Sprint(p.kid)}}, nil)
	if err != nil {
		p.t.Error(err)
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		p.t.Error(err)
	}
	signed, err := s.Sign(b)
	if err != nil {
		p.t.Error(err)
		return ""
	}
	text, _ := signed.CompactSerialize()
	if p.Token != nil {
		text = p.Token(text)
	}
	return text
}
