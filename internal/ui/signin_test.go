// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/build"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui"
)

// site is the UI of a collector, asked without the network.
type site struct {
	*webrig.Rig
	t     *testing.T
	ui    *ui.Server
	build build.Info // of its pages
}

func open(t *testing.T, change ...func(*config.Config)) *site {
	t.Helper()
	r := webrig.Start(t, "", change...)
	s := &site{Rig: r, t: t}
	s.with()
	return s
}

// with uses a UI that has more pages.
func (s *site) with(more ...ui.Row) {
	s.t.Helper()
	pages := ui.Pages(more...)
	var err error
	if s.ui, err = ui.NewWith(ui.Options{API: s.API, Panels: s.Panels, Preferences: s.Preferences, SourceURL: s.Config().Server.SourceURL, Build: s.build, Clock: s.Clock, Metrics: s.Metrics, Log: s.Log}, pages...); err != nil {
		s.t.Fatal(err)
	}
}

type asked struct {
	method, path string
	cookie       string // name=value
	form         url.Values
	header       map[string]string
}

func (s *site) do(a asked) *http.Response {
	s.t.Helper()
	if a.method == "" {
		a.method = http.MethodGet
	}
	var body io.Reader
	if a.form != nil {
		body = strings.NewReader(a.form.Encode())
	}
	r := httptest.NewRequest(a.method, a.path, body)
	r.RemoteAddr = "192.0.2.1:40000"
	if a.form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if a.cookie != "" {
		r.Header.Set("Cookie", a.cookie)
	}
	for k, v := range a.header {
		r.Header.Set(k, v)
	}
	if strings.HasPrefix(a.path, "/live/panel") || strings.HasPrefix(a.path, "/alerts/live") { // a stream ends when the browser leaves
		ctx, leave := context.WithTimeout(s.t.Context(), 100*time.Millisecond)
		defer leave()
		r = r.WithContext(ctx)
	}
	w := httptest.NewRecorder()
	s.ui.ServeHTTP(w, r)
	return w.Result()
}

func text(r *http.Response) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

// signIn returns the cookie of a new session.
func (s *site) signIn(secret string, monitoring bool) string {
	s.t.Helper()
	form := url.Values{"token": {secret}}
	if monitoring {
		form.Set("monitoring", "1")
	}
	r := s.do(asked{method: "POST", path: "/sign-in", form: form})
	if r.StatusCode != http.StatusSeeOther || len(r.Cookies()) != 1 {
		s.t.Fatalf("not signed in: %d %s", r.StatusCode, text(r))
	}
	c := r.Cookies()[0]
	return c.Name + "=" + c.Value
}

// records returns the access record until now.
func (s *site) records() (out []accesslog.Record) {
	s.t.Helper()
	files, err := filepath.Glob(filepath.Join(s.Config().State.Dir, accesslog.Dir, "*.jsonl"))
	if err != nil {
		s.t.Fatal(err)
	}
	slices.Sort(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			s.t.Fatal(err)
		}
		for line := range strings.Lines(string(b)) {
			var r accesslog.Record
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				s.t.Fatal(err)
			}
			out = append(out, r)
		}
	}
	return out
}

// actions tells what was recorded since n records.
func (s *site) actions(n int) (out []string) {
	s.t.Helper()
	for _, r := range s.records()[n:] {
		x := string(r.Action)
		if r.Object != nil && r.Object.Session != "" {
			x += " " + r.Object.Session
			if r.Object.Reason != "" {
				x += " " + r.Object.Reason
			}
		}
		if r.Code != "" {
			x += " " + r.Code
		}
		out = append(out, x)
	}
	return out
}

var requestID = regexp.MustCompile(`[0-9A-HJKMNP-TV-Z]{26}`)

// Requirements: 005/FR-009, 005/FR-022
func TestSignInRefusesEveryTokenAlike(t *testing.T) {
	s := open(t)
	by := state.Actor{User: "root"}
	revoked, revokedText := s.Token("revoked", nil)
	if _, _, err := s.APITokens.Revoke(revoked, by, nil); err != nil {
		t.Fatal(err)
	}
	old, oldText := s.Token("renewed", nil)
	if _, _, _, err := s.APITokens.Renew(old, 0, by, nil); err != nil {
		t.Fatal(err)
	}
	short := access.NewToken{Name: "expired", Permissions: access.Permissions, TTL: time.Hour, By: by}
	_, expiredText, err := s.APITokens.Create(short, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, good := s.Token("good", nil)
	s.Clock.Forward(2 * time.Hour)

	first := ""
	for name, token := range map[string]string{
		"unknown": good[:len(good)-4] + "0000", "not a token": "x", "empty": "", "revoked": revokedText, "expired": expiredText, "renewed": oldText,
	} {
		r := s.do(asked{method: "POST", path: "/sign-in", form: url.Values{"token": {token}, "next": {"/"}}})
		body := text(r)
		if r.StatusCode != http.StatusUnauthorized || len(r.Cookies()) != 0 || !strings.Contains(body, "AZ-1400") {
			t.Errorf("%s: %d %v", name, r.StatusCode, r.Cookies())
		}
		if len(token) > 1 && strings.Contains(body, token) {
			t.Errorf("%s: the page has the token", name)
		}
		body = requestID.ReplaceAllString(body, "ID")
		if first == "" {
			first = body
		}
		if body != first {
			t.Errorf("%s: another answer:\n%s\n%s", name, body, first)
		}
	}

	// The limit of failures is of who fails: a session goes on, and so does a
	// valid token.
	cookie := s.signIn(good, false)
	limited := false
	for range 100 {
		r := s.do(asked{method: "POST", path: "/sign-in", form: url.Values{"token": {"x"}}})
		if r.StatusCode == http.StatusTooManyRequests {
			limited = r.Header.Get("Retry-After") != ""
			break
		}
		s.Clock.Forward(20 * time.Millisecond) // below the limit of the address
	}
	if !limited {
		t.Error("no limit of failures")
	}
	s.Clock.Forward(time.Second)
	if r := s.do(asked{path: "/search", cookie: cookie}); r.StatusCode != http.StatusOK {
		t.Errorf("the session: %d", r.StatusCode)
	}
	s.signIn(good, false)

	// No secret is anywhere.
	kept := s.Logs()
	for _, r := range s.records() {
		b, _ := json.Marshal(r)
		kept += string(b)
	}
	for _, secret := range []string{good, oldText, revokedText, expiredText, cookie, cookie[strings.Index(cookie, ".")+1:]} {
		if strings.Contains(kept, secret) {
			t.Error("a secret is in the log or the access record")
		}
	}
}

// Requirements: 005/FR-009, 005/FR-023
func TestCookieOfASession(t *testing.T) {
	s := open(t, func(c *config.Config) { c.API.TrustedProxies = []string{"198.51.100.1"} })
	_, secret := s.Token("person", nil)
	proxy := map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "192.0.2.9"}
	sign := func(kind, from string, header map[string]string) *http.Response {
		r := httptest.NewRequest("POST", "/sign-in", strings.NewReader(url.Values{"token": {secret}, "monitoring": {kind}}.Encode()))
		r.RemoteAddr = from
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ui.ServeHTTP(w, r)
		return w.Result()
	}
	for name, x := range map[string]struct {
		from, kind string
		header     map[string]string
		want       string
		secure     bool
		age        int
	}{
		"on this host":         {"127.0.0.1:1", "", nil, api.CookieLocal, false, 0},
		"declared proxy":       {"198.51.100.1:1", "", proxy, api.CookieSecure, true, 0},
		"who says to be one":   {"127.0.0.1:1", "", proxy, api.CookieLocal, false, 0},
		"a monitoring screen":  {"127.0.0.1:1", "1", nil, api.CookieLocal, false, 365 * 24 * 3600},
		"proxy and monitoring": {"198.51.100.1:1", "1", proxy, api.CookieSecure, true, 365 * 24 * 3600},
	} {
		r := sign(x.kind, x.from, x.header)
		if r.StatusCode != http.StatusSeeOther || len(r.Cookies()) != 1 {
			t.Errorf("%s: %d", name, r.StatusCode)
			continue
		}
		c := r.Cookies()[0]
		if c.Name != x.want || c.Secure != x.secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.MaxAge != x.age {
			t.Errorf("%s: %s", name, c)
		}
	}
	// A proxy that does not say HTTPS is not answered.
	if r := sign("", "198.51.100.1:1", map[string]string{"X-Forwarded-For": "192.0.2.9"}); r.StatusCode == http.StatusSeeOther {
		t.Error("signed in without encryption through a proxy")
	}
}

// Requirements: 005/FR-009, 005/FR-024, 005/FR-025
func TestSignInLeadsToThePage(t *testing.T) {
	s := open(t)
	s.with(ui.Row{Method: "GET", Path: "/find", Rule: access.Rule{Permission: access.ViewCalls}, Params: []string{"q", "from"}},
		ui.Row{Method: "GET", Path: "/screen", Rule: access.Rule{Permission: access.ViewCalls}, Monitoring: true})
	_, secret := s.Token("person", nil)
	const page = "/find?from=2026-12-24T10%3A00%3A00Z&q=from%3A555+code%3A486"
	r := s.do(asked{path: page})
	to, err := url.Parse(r.Header.Get("Location"))
	if err != nil || r.StatusCode != http.StatusSeeOther || to.Path != "/sign-in" || to.Query().Get("next") != page {
		t.Fatalf("%d %s", r.StatusCode, to)
	}
	if body := text(s.do(asked{path: to.String()})); !strings.Contains(body, `name="next"`) || !strings.Contains(body, "from%3A555") {
		t.Errorf("the form lost the page: %s", body)
	}
	for next, want := range map[string]string{
		page: page, "/screen": "/screen", "": "/", "https://example.org/": "/", "//example.org/find": "/", "/\\example.org": "/", "/find?other=1": "/", "/sign-in": "/", "/api/v1/version": "/",
	} {
		r := s.do(asked{method: "POST", path: "/sign-in", form: url.Values{"token": {secret}, "next": {next}}})
		if got := r.Header.Get("Location"); r.StatusCode != http.StatusSeeOther || got != want {
			t.Errorf("next %q: %d to %q, want %q", next, r.StatusCode, got, want)
		}
	}
	for next, want := range map[string]string{"/screen": "/screen", page: "/"} {
		r := s.do(asked{method: "POST", path: "/sign-in", form: url.Values{"token": {secret}, "monitoring": {"1"}, "next": {next}}})
		if got := r.Header.Get("Location"); got != want {
			t.Errorf("a monitoring screen, next %q: to %q", next, got)
		}
	}

	// A link of another site: the browser held the cookie back, so the page
	// loads itself again, and only once.
	r = s.do(asked{path: page, header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
	if body := text(r); r.StatusCode != http.StatusOK || !strings.Contains(body, `http-equiv="refresh"`) || !strings.Contains(body, "from%3A555") {
		t.Errorf("%d %s", r.StatusCode, body)
	}
	if r = s.do(asked{path: page, header: map[string]string{"Sec-Fetch-Site": "same-origin"}}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("the second time: %d", r.StatusCode)
	}

	// Another site cannot sign somebody in, nor out.
	cookie := s.signIn(secret, false)
	n := len(s.records())
	for _, path := range []string{"/sign-in", "/sign-out"} {
		r := s.do(asked{method: "POST", path: path, cookie: cookie, form: url.Values{"token": {secret}}, header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
		if r.StatusCode != http.StatusForbidden || len(r.Cookies()) != 0 || !strings.Contains(text(r), "AZ-1401") {
			t.Errorf("%s from another site: %d", path, r.StatusCode)
		}
	}
	if r := s.do(asked{path: "/search", cookie: cookie}); r.StatusCode != http.StatusOK {
		t.Errorf("signed out by another site: %d", r.StatusCode)
	}
	// The second one of the same address and minute is only counted.
	if got := s.actions(n); !slices.Equal(got, []string{"access.denied AZ-1401"}) {
		t.Errorf("%q", got)
	}
	// A form with a field that is not of it, or too long.
	for name, form := range map[string]url.Values{"field": {"token": {secret}, "x": {"1"}}, "twice": {"token": {secret, secret}}, "long": {"token": {strings.Repeat("x", 70000)}}} {
		if r := s.do(asked{method: "POST", path: "/sign-in", form: form}); r.StatusCode != 400 && r.StatusCode != 413 {
			t.Errorf("%s: %d", name, r.StatusCode)
		}
	}
}

// Requirements: 005/FR-009, 005/FR-023
func TestSessionRecords(t *testing.T) {
	s := open(t)
	id, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	r := s.do(asked{method: "POST", path: "/sign-out", cookie: cookie})
	if c := r.Cookies(); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/sign-in" || len(c) != 1 || c[0].Value != "" || c[0].MaxAge >= 0 {
		t.Errorf("signing out: %d %v", r.StatusCode, c)
	}
	if r := s.do(asked{path: "/search", cookie: cookie}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("after signing out: %d", r.StatusCode)
	}
	// A second sign-in in the same browser ends the first session.
	first := s.signIn(secret, true)
	r = s.do(asked{method: "POST", path: "/sign-in", cookie: first, form: url.Values{"token": {secret}}})
	if r := s.do(asked{path: "/search", cookie: first}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("the session before: %d", r.StatusCode)
	}
	second := r.Cookies()[0].Name + "=" + r.Cookies()[0].Value
	if _, ended, err := s.APITokens.Revoke(id, state.Actor{User: "root"}, nil); err != nil || ended[access.EndedSessions] != 1 {
		t.Errorf("%v %v", ended, err)
	}
	if r := s.do(asked{path: "/search", cookie: second}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("after the revocation: %d", r.StatusCode)
	}
	want := []string{
		"session.begin normal", "session.end normal sign_out", "session.begin monitoring", "session.begin normal", "session.end monitoring sign_out", "session.end normal token",
	}
	if got := s.actions(0); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	// The session of this browser is the one that the limit ends: once.
	_, many := s.Token("many", nil)
	mine := s.signIn(many, false)
	for range session.MaxPerIdentity - 1 {
		s.Clock.Forward(2 * time.Second)
		s.signIn(many, false)
	}
	n := len(s.records())
	s.do(asked{method: "POST", path: "/sign-in", cookie: mine, form: url.Values{"token": {many}}, header: map[string]string{api.HeaderPassive: "1"}})
	if got := s.actions(n); !slices.Equal(got, []string{"session.begin normal", "session.end normal limit"}) {
		t.Errorf("over the limit: %q", got)
	}
	for _, r := range s.records()[:len(want)] {
		if r.Who == nil || r.Who.ID != id {
			t.Errorf("%s of %+v", r.Action, r.Who)
		}
	}
}

// Requirements: 005/FR-017a, 005/FR-021, 005/FR-033
func TestFrameAndNotices(t *testing.T) {
	s := open(t)
	by := state.Actor{User: "root"}
	soon := func(ttl time.Duration, name string) string {
		_, secret, err := s.APITokens.Create(access.NewToken{Name: name, Permissions: access.Permissions, TTL: ttl, By: by}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s.signIn(secret, false)
	}
	source := s.Config().Server.SourceURL
	for lang, x := range map[string]struct{ expires, out string }{"en": {"expires on", "Sign out"}, "es-AR,es;q=0.9,en;q=0.5": {"vence el", "Cerrar sesión"}} {
		h := map[string]string{"Accept-Language": lang}
		body := text(s.do(asked{path: "/search", cookie: soon(13*24*time.Hour, "soon "+lang[:2]), header: h}))
		for _, want := range []string{x.expires, x.out, source, `<html lang="` + lang[:2] + `"`, "soon " + lang[:2]} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: no %q in %s", lang, want, body)
			}
		}
		if strings.Contains(text(s.do(asked{path: "/search", cookie: soon(20*24*time.Hour, "later "+lang[:2]), header: h})), x.expires) {
			t.Errorf("%s: a notice 20 days before", lang)
		}
		if body := text(s.do(asked{path: "/sign-in", header: h})); !strings.Contains(body, source) {
			t.Errorf("%s: no link to the source code before signing in", lang)
		}
	}
	r := s.do(asked{path: "/license"})
	license, err := os.ReadFile("../../LICENSE")
	if err != nil || r.StatusCode != http.StatusOK || text(r) != string(license) {
		t.Errorf("the license: %d %v", r.StatusCode, err)
	}
	h := s.do(asked{path: "/sign-in"}).Header
	if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "same-origin" ||
		!strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'; script-src 'self'; style-src 'self';") || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("%v", h)
	}
}
