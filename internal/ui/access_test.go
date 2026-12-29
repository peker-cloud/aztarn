// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/ui"
)

var varies = regexp.MustCompile(`\{[^}]*\}`)

// Every page and action, asked by everybody who may not open it. The rows
// that are added here have every kind of rule, also before a page uses it.
//
// Requirements: 005/FR-022, 005/FR-024, 006/FR-037, 007/FR-027
func TestAccessMatrix(t *testing.T) {
	s := open(t, func(c *config.Config) { c.UI.SessionIdle = c.UI.SessionMax }) // each request takes a minute
	var more []ui.Row
	for _, p := range access.Permissions {
		for _, whole := range []bool{false, true} {
			for _, file := range []bool{false, true} {
				path := "/matrix/" + strings.ReplaceAll(string(p), ".", "-")
				if whole {
					path += "/whole"
				}
				if file {
					path += "/file"
				}
				rule := access.Rule{Permission: p, Whole: whole}
				more = append(more, ui.Row{Method: "GET", Path: path, Rule: rule, File: file, Monitoring: p == access.ViewCalls && !whole},
					ui.Row{Method: "POST", Path: path, Rule: rule, File: file})
			}
		}
	}
	s.with(more...)
	_, all := s.Token("all", nil)
	_, limited := s.Token("limited", nil, "edge-a")
	account := s.Person("account", accounts.Limits{}, accounts.RoleViewer)
	open := s.enter(account)
	person, screen, node := s.signIn(all, false), s.signIn(all, true), s.signIn(limited, false)
	// Somebody with every permission except one, and what those that need it
	// have to have too.
	without := map[access.Permission]string{}
	for _, p := range access.Permissions {
		have := []access.Permission{access.ViewCalls}
		switch p {
		case access.ViewCalls:
			have = []access.Permission{access.ManageNodes, access.ManageSettings}
		case access.ViewRaw:
			have = append(have, access.ManageNodes, access.ManageSettings)
		default:
			for _, x := range access.Permissions {
				if x != p && x != access.ViewCalls {
					have = append(have, x)
				}
			}
		}
		_, secret := s.Token("without "+string(p), have)
		without[p] = s.signIn(secret, false)
	}

	ask := func(r ui.Row, cookie, site string) (*http.Response, []string) {
		t.Helper()
		s.Clock.Forward(time.Minute) // the rate and the summary of failures are for others
		n := len(s.records())
		a := asked{method: r.Method, path: varies.ReplaceAllString(r.Path, "0"), cookie: cookie}
		if r.Method == http.MethodPost {
			a.form = url.Values{}
		}
		if site != "" {
			a.header = map[string]string{"Sec-Fetch-Site": site}
		}
		resp := s.do(a)
		// That of the person whose password has to change ends by itself.
		return resp, slices.DeleteFunc(s.actions(n), func(x string) bool { return x == "session.end setup max" })
	}
	once, since := s.setup("one-time"), s.Clock.Now() // whose password has to change
	rows := s.ui.Rows()
	if len(rows) < len(more)+6 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, r := range rows {
		name := r.Method + " " + r.Path
		refused := func(who, cookie, site string, status int, code string) {
			t.Helper()
			resp, records := ask(r, cookie, site)
			body := text(resp)
			if resp.StatusCode != status || !strings.Contains(body, code) || !slices.Equal(records, []string{"access.denied " + code}) {
				t.Errorf("%s, %s: %d, records %q, want %d %s", name, who, resp.StatusCode, records, status, code)
			}
			if isPage := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html"); isPage == r.File {
				t.Errorf("%s, %s: %s", name, who, resp.Header.Get("Content-Type"))
			}
		}
		answers := func(who, cookie string) {
			t.Helper()
			resp, records := ask(r, cookie, "")
			if resp.StatusCode == http.StatusForbidden || slices.ContainsFunc(records, func(x string) bool {
				return strings.HasPrefix(x, string(accesslog.AccessDenied)) && r.Path != "/sign-in" && !strings.HasSuffix(x, "AZ-1701") // which asks for the password
			}) {
				t.Errorf("%s, %s: %d, records %q", name, who, resp.StatusCode, records)
			}
			for _, x := range records {
				action, _, _ := strings.Cut(x, " ")
				if action != string(accesslog.AccessDenied) && !slices.Contains(r.Records, accesslog.Action(action)) {
					t.Errorf("%s, %s: record %q, not declared", name, who, x)
				}
			}
		}
		if r.Method == http.MethodPost {
			for _, site := range []string{"cross-site", "same-site"} {
				refused("from another site", person, site, http.StatusForbidden, "AZ-1401")
			}
		}
		if r.Rule.Public {
			answers("nobody", "")
			answers("a person", person)
			person = s.signIn(all, false)
			continue
		}
		for who, cookie := range map[string]string{"nobody": "", "an unknown session": "aztarn-local=0000000000000000." + strings.Repeat("0", 64)} {
			if r.File {
				refused(who, cookie, "", http.StatusUnauthorized, "AZ-1320")
				continue
			}
			resp, records := ask(r, cookie, "")
			if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/sign-in") || len(records) != 0 {
				t.Errorf("%s, %s: %d to %q, records %q", name, who, resp.StatusCode, resp.Header.Get("Location"), records)
			}
		}
		if s.Clock.Now().Sub(since) > session.SetupFor/2 {
			once, since = s.setup("one-time"), s.Clock.Now()
		}
		// A step of a sign-in is for who is signing in, who can open nothing
		// else.
		if resp, records := ask(r, once, ""); r.File {
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s, signing in: %d", name, resp.StatusCode)
			}
		} else if to := resp.Header.Get("Location"); !r.Setup && (resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(to, "/sign-in/password") || len(records) != 0) || r.Setup && resp.StatusCode == http.StatusForbidden {
			t.Errorf("%s, signing in: %d to %q, records %q", name, resp.StatusCode, to, records)
		}
		if r.Path == "/sign-in/cancel" {
			once = s.setup("one-time")
		}
		if r.Rule.Person {
			refused("a token", person, "", http.StatusForbidden, "AZ-1716")
			answers("somebody with an account", open)
			if r.Setup {
				if resp, _ := ask(r, open, ""); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
					t.Errorf("%s, signed in: %d to %q", name, resp.StatusCode, resp.Header.Get("Location"))
				}
			}
			continue
		}
		if r.Monitoring {
			answers("a monitoring screen", screen)
		} else {
			refused("a monitoring screen", screen, "", http.StatusForbidden, "AZ-1402")
		}
		if r.Rule.Anyone {
			answers("limited to a node", node)
			if r.Path == "/sign-out" { // it ended them
				screen, node = s.signIn(all, true), s.signIn(limited, false)
			}
			continue
		}
		refused("without its permission", without[r.Rule.Permission], "", http.StatusForbidden, "AZ-1321")
		if r.Rule.Whole {
			refused("limited to a node", node, "", http.StatusForbidden, "AZ-1322")
		} else {
			answers("limited to a node", node)
		}
		answers("a person", person)
	}
	for _, path := range []string{"/unknown", "/sign-in/", "/assets", "/matrix/%2e%2e/sign-in", "/.git/config"} {
		if r := s.do(asked{path: path, cookie: person}); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
	if r := s.do(asked{method: "DELETE", path: "/sign-in", cookie: person}); r.StatusCode != http.StatusMethodNotAllowed || r.Header.Get("Allow") != "GET, POST" {
		t.Errorf("DELETE: %d %q", r.StatusCode, r.Header.Get("Allow"))
	}
}
