// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

package security

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// client is a browser without a page: its cookies, and nothing followed.
type client struct {
	t      *testing.T
	url    string
	cookie string
	header http.Header
}

func (c *client) ask(method, path string, form url.Values) (*http.Response, string) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.url+path, strings.NewReader(form.Encode()))
	if err != nil {
		c.t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range c.header {
		req.Header[k] = v
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	r, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, x := range r.Cookies() {
		if c.cookie = x.Name + "=" + x.Value; x.MaxAge < 0 {
			c.cookie = ""
		}
	}
	return r, string(b)
}

func (c *client) enter(name, password string) (*http.Response, string) {
	c.t.Helper()
	return c.ask("POST", "/sign-in", url.Values{"name": {name}, "password": {password}})
}

// Whether there is an account, whether it is disabled, whether it has a
// second factor, and which of the two was wrong: neither the answer nor its
// time says it.
//
// Requirements: 008/FR-001, 008/FR-005
func TestSignInRevealsNothing(t *testing.T) {
	r := webrig.Start(t, "", func(c *config.Config) { c.SignIn.LockMax = config.Duration(time.Minute) })
	r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
	r.Person("bob", accounts.Limits{}, accounts.RoleViewer)
	off := r.Person("off", accounts.Limits{}, accounts.RoleViewer)
	by := accounts.By{Actor: state.Actor{User: "root"}}
	if _, _, err := r.Accounts.SetState(by, off.ID, accounts.Disabled, nil); err != nil {
		t.Fatal(err)
	}
	id := regexp.MustCompile(`[0-9A-HJKMNP-TV-Z]{26}`)
	names := []string{"ann", "bob", "off", "nobody", "not a name!"}
	first, took := "", map[string][]time.Duration{}
	for round := range 9 {
		for i := range names {
			name := names[(i+round)%len(names)]
			c := client{t: t, url: r.URL}
			at := time.Now()
			a, body := c.enter(name, "not the password")
			took[name] = append(took[name], time.Since(at))
			if body = id.ReplaceAllString(body, "ID"); first == "" {
				first = body
			}
			if a.StatusCode != http.StatusUnauthorized || body != first || c.cookie != "" {
				t.Errorf("%s: %d, or another answer", name, a.StatusCode)
			}
			r.Clock.Forward(2 * time.Minute) // after the wait, and below the rate
		}
	}
	median := func(l []time.Duration) time.Duration { slices.Sort(l); return l[len(l)/2] }
	base := median(took["bob"])
	for name, l := range took {
		if m := median(l); m > base*3/2 || m < base*2/3 {
			t.Errorf("%s takes %s, and bob %s", name, m, base)
		}
	}
}

// Requirements: 008/FR-002, 008/FR-004, 008/FR-005
func TestStolenPassword(t *testing.T) {
	r := webrig.Start(t, "")
	ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
	hers := client{t: t, url: r.URL}
	hers.enter("ann", webrig.Password)
	before := hers.cookie
	code := r.Next(ann.Key)
	if a, _ := hers.ask("POST", "/sign-in/code", url.Values{"code": {code}}); a.StatusCode != http.StatusSeeOther || hers.cookie == before {
		t.Fatalf("%d, the secret has to change at the sign-in", a.StatusCode)
	}

	// Somebody who has her password has nothing without the code: no page, no
	// endpoint, and not her code again.
	thief := client{t: t, url: r.URL}
	if a, _ := thief.enter("ann", webrig.Password); a.Header.Get("Location") != "/sign-in/code" {
		t.Fatal("the code is not asked for")
	}
	for _, path := range []string{"/", "/live", "/users", "/account", "/account/second-factor", "/preferences", "/sign-in/password", "/sign-in/enroll", "/about"} {
		if a, body := thief.ask("GET", path, nil); a.Header.Get("Location") != "/sign-in/code" && !strings.HasPrefix(a.Header.Get("Location"), "/sign-in/code?next=") || body != "" {
			t.Errorf("%s: %d", path, a.StatusCode)
		}
	}
	for _, path := range []string{"/api/v1/me", "/api/v1/calls", "/api/v1/users", "/live/panel"} {
		if a, _ := thief.ask("GET", path, nil); a.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d", path, a.StatusCode)
		}
	}
	if a, _ := thief.ask("POST", "/users", url.Values{"name": {"mallory"}, "role": {"admin"}}); a.StatusCode != http.StatusSeeOther || r.Accounts.Count() != 1 {
		t.Errorf("made an account: %d", a.StatusCode)
	}
	if a, _ := thief.ask("POST", "/sign-in/code", url.Values{"code": {code}}); a.StatusCode != http.StatusUnauthorized {
		t.Errorf("her code again: %d", a.StatusCode)
	}
	for i := range 20 {
		if a, _ := thief.ask("POST", "/sign-in/code", url.Values{"code": {fmt.Sprintf("%06d", i)}}); a.StatusCode == http.StatusSeeOther {
			t.Error("a code was found")
		}
		r.Clock.Forward(time.Second)
	}
	// The wait is of new sign-ins: hers goes on.
	if a, _ := thief.ask("POST", "/sign-in/code", url.Values{"code": {r.Next(ann.Key)}}); a.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a wait: %d", a.StatusCode)
	}
	if a, _ := hers.ask("GET", "/users", nil); a.StatusCode != http.StatusOK {
		t.Errorf("her session: %d", a.StatusCode)
	}
	// Many attempts of the thief to sign in do not end it either.
	for range 10 {
		other := client{t: t, url: r.URL}
		other.enter("ann", webrig.Password)
		r.Clock.Forward(time.Second)
	}
	if a, _ := hers.ask("GET", "/users", nil); a.StatusCode != http.StatusOK {
		t.Errorf("her session, after others began: %d", a.StatusCode)
	}
	// Nobody can give her a session: hers was made for her.
	r.Clock.Forward(20 * time.Minute) // after the wait
	thief = client{t: t, url: r.URL}
	thief.enter("ann", webrig.Password)
	fixed := client{t: t, url: r.URL, cookie: thief.cookie}
	if a, _ := fixed.enter("ann", webrig.Password); a.StatusCode != http.StatusSeeOther || thief.cookie == "" || fixed.cookie == thief.cookie {
		t.Errorf("%d, or the session that was there before goes on", a.StatusCode)
	}
	if a, _ := thief.ask("GET", "/sign-in/code", nil); a.StatusCode == http.StatusOK {
		t.Error("the session that was there before still opens its step")
	}
}

// Requirements: 008/FR-004, 008/FR-005, 008/FR-012
func TestManyAttempts(t *testing.T) {
	r := webrig.Start(t, "")
	r.Person("ann", accounts.Limits{}, accounts.RoleViewer)
	hers := client{t: t, url: r.URL}
	hers.enter("ann", webrig.Password)

	let, refused, limited := 0, 0, 0
	var hashed, turned time.Duration // what the answers of each kind took
	for i := range 1000 {
		c := client{t: t, url: r.URL}
		password := fmt.Sprintf("password-attempt-%d", i)
		if i == 900 {
			password = webrig.Password // the right one, while she has to wait
		}
		at := time.Now()
		a, _ := c.enter("ann", password)
		took := time.Since(at)
		switch a.StatusCode {
		case http.StatusSeeOther:
			let++
		case http.StatusUnauthorized:
			refused++
			hashed += took
		case http.StatusTooManyRequests:
			limited++
			turned += took
		default:
			t.Fatalf("%d", a.StatusCode)
		}
	}
	if let != 0 || limited == 0 || refused == 0 {
		t.Fatalf("%d signed in, %d refused, %d limited", let, refused, limited)
	}
	// Who tries too much does not keep the processor busy with hashes.
	if h, l := hashed/time.Duration(refused), turned/time.Duration(limited); l > h/3 {
		t.Errorf("%d refused in %s each, and %d limited in %s each", refused, h, limited, l)
	}
	r.Clock.Forward(2 * time.Second)
	if a, _ := hers.ask("GET", "/live", nil); a.StatusCode != http.StatusOK {
		t.Errorf("her session: %d", a.StatusCode)
	}

	// A password in the field of the name is not kept.
	r.Clock.Forward(time.Hour)
	c := client{t: t, url: r.URL}
	c.enter("My-Secret-Sentence", "ann")
	files, _ := filepath.Glob(filepath.Join(r.Config().State.Dir, "a*", "*.jsonl"))
	kept := r.Logs()
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		kept += string(b)
	}
	if len(files) < 1 || strings.Contains(strings.ToLower(kept), "my-secret-sentence") || strings.Contains(kept, "password-attempt") {
		t.Errorf("what was typed is in %d files or in the log", len(files))
	}
}

// Another site cannot make a browser sign in, choose a password or change an
// account.
//
// Requirements: 008/FR-004
func TestFormsOfAnotherSite(t *testing.T) {
	r := webrig.Start(t, "")
	ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
	c := client{t: t, url: r.URL}
	c.enter("ann", webrig.Password)
	c.ask("POST", "/sign-in/code", url.Values{"code": {r.Next(ann.Key)}})
	c.header = http.Header{"Sec-Fetch-Site": {"cross-site"}, "Origin": {"https://example.org"}}
	for path, form := range map[string]url.Values{
		"/sign-in":                      {"name": {"ann"}, "password": {webrig.Password}},
		"/sign-in/code":                 {"code": {"000000"}},
		"/sign-in/password":             {"new": {"x"}, "again": {"x"}},
		"/account/password":             {"current": {webrig.Password}, "new": {"chosen by somebody else"}, "again": {"chosen by somebody else"}},
		"/account/second-factor/remove": {"current": {webrig.Password}},
		"/account/sessions/end":         {},
		"/users":                        {"name": {"mallory"}, "role": {"admin"}},
		"/users/" + ann.ID + "/action":  {"do": {"disable"}},
		"/users/" + ann.ID + "/delete":  {},
		"/users/sign-in-tokens":         {"state": {"always"}},
		"/users/" + ann.ID:              {"name": {"ann"}, "version": {"1"}},
	} {
		if a, body := c.ask("POST", path, form); a.StatusCode != http.StatusForbidden || !strings.Contains(body, "AZ-1401") || len(a.Cookies()) != 0 {
			t.Errorf("%s: %d", path, a.StatusCode)
		}
	}
	if r.Accounts.Count() != 1 || r.Accounts.TokensOpenAll() {
		t.Error("something changed")
	}
}
