// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package oidc

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/sso"
	testkit "github.com/peker-cloud/aztarn/internal/testkit/oidc"
)

type rig struct {
	*testkit.Provider
	p   *Provider
	clk *clock.Fake
	t   *testing.T
}

func start(t *testing.T) *rig {
	r := &rig{Provider: testkit.Start(t), clk: clock.NewFake(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)), t: t}
	r.Now = r.clk.Now
	r.p = r.open(testkit.Secret)
	r.Person("maria", []string{"ops", "night"})
	return r
}

func (r *rig) open(secret string) *Provider {
	r.t.Helper()
	p, err := New(Options{
		Config: config.OIDC{Name: "corp", Issuer: r.URL, ClientID: testkit.ClientID}.WithDefaults(), Clock: r.clk,
		Secret: func() (string, error) { return secret, nil }, Callback: "https://aztarn.example.com/sso/corp/callback",
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

// visit goes to the provider and returns what it puts in the address.
func (r *rig) visit(address string) url.Values {
	r.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(address)
	if err != nil {
		r.t.Fatal(err)
	}
	_ = resp.Body.Close()
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != http.StatusFound || !strings.HasPrefix(u.String(), "https://aztarn.example.com/sso/corp/callback?") {
		r.t.Fatalf("%d to %q", resp.StatusCode, u)
	}
	return u.Query()
}

func (r *rig) signIn() (sso.Back, error) {
	r.t.Helper()
	address, state, err := r.p.Begin(r.t.Context(), sso.Begun{Next: "/search", Zone: "Europe/Madrid"})
	if err != nil {
		r.t.Fatal(err)
	}
	return r.p.Finish(r.t.Context(), state, r.visit(address))
}

// Requirements: 008/FR-003, 008/FR-017
func TestSignIn(t *testing.T) {
	r := start(t)
	x, err := r.signIn()
	if err != nil || x.Next != "/search" || x.Zone != "Europe/Madrid" || x.Person.Subject != "id-of-maria" || x.Person.Name != "maria" || x.Person.Display != "Name of maria" || !slices.Equal(x.Person.Groups, []string{"ops", "night"}) || x.Refresh.Token == "" {
		t.Fatalf("%+v %v", x, err)
	}
	if err := r.p.Test(t.Context()); err != nil {
		t.Error(err)
	}

	// Later, without the person.
	r.Person("maria", []string{"night"})
	p, next, err := r.p.Again(t.Context(), x.Person.Subject, x.Refresh)
	if err != nil || !slices.Equal(p.Groups, []string{"night"}) || next.Token == x.Refresh.Token {
		t.Errorf("%+v %v", p, err)
	}
	if _, _, err := r.p.Again(t.Context(), "somebody else", next); err == nil {
		t.Error("the answer about another person is accepted")
	}

	// Another key of the provider.
	r.Rotate()
	if _, err := r.signIn(); err != nil {
		t.Errorf("after a change of its keys: %v", err)
	}

	// Groups that only its other address says.
	r.Set(testkit.Faults{InInfo: true, LastsFor: 1800})
	x, err = r.signIn()
	if err != nil || !slices.Equal(x.Person.Groups, []string{"night"}) || x.Refresh.For != 30*time.Minute {
		t.Errorf("%+v %v", x, err)
	}
	r.Person("maria", nil)
	if p, next, err = r.p.Again(t.Context(), x.Person.Subject, x.Refresh); err != nil || len(p.Groups) != 0 {
		t.Errorf("without groups: %+v %v", p, err)
	}
	r.Set(testkit.Faults{Refused: true})
	if _, _, err := r.p.Again(t.Context(), x.Person.Subject, next); !errors.Is(err, sso.ErrRefused) {
		t.Errorf("refused: %v", err)
	}
	r.Set(testkit.Faults{NoRefresh: true})
	if x, err := r.signIn(); err != nil || x.Refresh.Token != "" {
		t.Errorf("without a refresh token: %+v %v", x, err)
	}
	r.Set(testkit.Faults{Denied: true})
	if _, err := r.signIn(); !errors.Is(err, sso.ErrRefused) {
		t.Errorf("they said no: %v", err)
	}
}

// Requirements: 008/FR-003
func TestWhoReturns(t *testing.T) {
	r := start(t)
	begin := func() (string, url.Values) {
		address, state, err := r.p.Begin(t.Context(), sso.Begun{})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(address, testkit.Secret) || !strings.Contains(address, "code_challenge_method=S256") {
			t.Errorf("%s", address)
		}
		return state, r.visit(address)
	}
	over := func(what, kept string, q url.Values) {
		t.Helper()
		if _, err := r.p.Finish(t.Context(), kept, q); !errors.Is(err, sso.ErrOver) {
			t.Errorf("%s: %v", what, err)
		}
	}
	state, q := begin()
	over("another browser", "", q)
	other, _ := begin()
	over("the state of another sign-in", other, q)
	over("an invented state", "x", url.Values{"state": {"x"}, "code": q["code"]})
	if _, err := r.p.Finish(t.Context(), state, q); err != nil {
		t.Fatal(err)
	}
	over("twice", state, q)
	state, q = begin()
	r.clk.Advance(StateFor)
	over("ten minutes later", state, q)

	// The code of a sign-in in the state of another one.
	state, q = begin()
	_, stolen := begin()
	q.Set("code", stolen.Get("code"))
	if _, err := r.p.Finish(t.Context(), state, q); err == nil {
		t.Error("the code of another sign-in is accepted")
	}

	first, q := begin()
	r.clk.Advance(time.Millisecond)
	for range maxPending {
		if _, _, err := r.p.Begin(t.Context(), sso.Begun{}); err != nil {
			t.Fatal(err)
		}
		r.clk.Advance(time.Millisecond)
	}
	if n := len(r.p.pending); n != maxPending {
		t.Errorf("%d in memory", n)
	}
	over("the oldest of too many", first, q)
}

// Requirements: 008/FR-003, 008/FR-018
func TestWrongAnswers(t *testing.T) {
	set := func(k string, v any) testkit.Faults {
		return testkit.Faults{Claims: func(c map[string]any) { c[k] = v }}
	}
	header := func(alg string) testkit.Faults {
		return testkit.Faults{Token: func(s string) string {
			p := strings.Split(s, ".")
			return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"`+alg+`"}`)) + "." + p[1] + "."
		}}
	}
	many := make([]any, 3000)
	for i := range many {
		many[i] = fmt.Sprint("group ", i)
	}
	for name, f := range map[string]testkit.Faults{
		"another issuer": set("iss", "https://other.example.com"), "another audience": set("aud", "other"), "two audiences": set("aud", []string{"other", testkit.ClientID}),
		"another party": set("azp", "other"), "expired": set("exp", 1), "no subject": set("sub", ""), "another nonce": set("nonce", "x"), "no nonce": set("nonce", nil),
		"another key": {KeepKey: true}, "algorithm none": header("none"), "signed with the secret": header("HS256"), "no token": {Token: func(string) string { return "" }},
		"cut":               {Token: func(s string) string { return s[:len(s)/2] }},
		"groups as numbers": set("groups", []int{1}), "groups as an object": set("groups", map[string]any{"ops": true}), "groups with null": set("groups", []any{nil}),
		"somebody else": {InInfo: true, Info: func(c map[string]any) { c["sub"] = "other" }},
		"huge": {Answer: func(w http.ResponseWriter, path string) bool {
			if path != "/token" {
				return false
			}
			_, _ = w.Write([]byte(`{"access_token":"` + strings.Repeat("x", sso.MaxAnswer) + `"}`))
			return true
		}},
		"error 500": {Answer: func(w http.ResponseWriter, path string) bool {
			if path == "/token" {
				w.WriteHeader(500)
				_, _ = w.Write([]byte("about " + testkit.Secret))
			}
			return path == "/token"
		}},
		"to another place without encryption": {Answer: func(w http.ResponseWriter, path string) bool {
			if path == "/token" {
				w.Header().Set("Location", "http://192.0.2.1/token")
				w.WriteHeader(307)
			}
			return path == "/token"
		}},
	} {
		r := start(t)
		r.Set(f)
		x, err := r.signIn()
		if err == nil {
			t.Errorf("%s: accepted %+v", name, x)
		} else if s := err.Error(); strings.Contains(s, testkit.Secret) || strings.Contains(s, "secret") {
			t.Errorf("%s: the error has a secret: %s", name, s)
		}
	}
	r := start(t)
	r.Set(set("groups", many))
	if x, err := r.signIn(); err != nil || len(x.Person.Groups) != sso.MaxGroups {
		t.Errorf("many groups: %d %v", len(x.Person.Groups), err)
	}
	r.Set(set("groups", "ops"))
	if x, err := r.signIn(); err != nil || !slices.Equal(x.Person.Groups, []string{"ops"}) {
		t.Errorf("one group as text: %+v %v", x.Person, err)
	}
	r.p = r.open("another secret")
	if _, err := r.signIn(); err == nil {
		t.Error("another secret is accepted")
	}

	for name, answer := range map[string]map[string]any{
		"another issuer":     {"issuer": "https://other.example.com"},
		"without encryption": {"issuer": r.URL, "authorization_endpoint": r.URL + "/authorize", "token_endpoint": "http://192.0.2.1/token", "jwks_uri": r.URL + "/keys"},
	} {
		r := start(t)
		if name == "without encryption" {
			answer["issuer"], answer["authorization_endpoint"], answer["jwks_uri"] = r.URL, r.URL+"/authorize", r.URL+"/keys"
		}
		r.Set(testkit.Faults{Answer: func(w http.ResponseWriter, path string) bool {
			if !strings.HasPrefix(path, "/.well-known") {
				return false
			}
			_ = json.NewEncoder(w).Encode(answer)
			return true
		}})
		if _, _, err := r.p.Begin(t.Context(), sso.Begun{}); err == nil {
			t.Errorf("addresses of %s: accepted", name)
		}
	}
	r = start(t)
	if err := r.p.Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.Stop()
	if err := r.p.Test(t.Context()); err == nil {
		t.Error("the test passes with a provider that does not answer")
	}
}

func FuzzGroups(f *testing.F) {
	for _, s := range []string{`["ops","night"]`, `"ops"`, `null`, ``, `[1]`, `[null]`, `{"a":1}`, `["\ud800"]`, `[["ops"]]`, `["ops","ops",""]`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := Groups(b)
		if err != nil && l != nil {
			t.Error("groups with an error")
		}
		if len(l) > sso.MaxGroups || slices.Contains(l, "") {
			t.Errorf("%q", l)
		}
		for i, g := range l {
			if slices.Contains(l[:i], g) || len(g) > 4*512 {
				t.Errorf("%q", g)
			}
		}
	})
}
