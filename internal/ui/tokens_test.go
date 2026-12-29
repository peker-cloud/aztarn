// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
)

var secretOf = regexp.MustCompile(`aztapi_[0-9a-f]{16}_[A-Za-z0-9_-]+`)

// once is the token that an answer shows, and no page again.
func (s *site) once(r *http.Response) (id, secret string) {
	s.t.Helper()
	page := text(r)
	secret = secretOf.FindString(page)
	if r.StatusCode != http.StatusOK || secret == "" || !strings.Contains(page, "data-once") || !strings.Contains(page, `data-copy="token-text"`) || r.Header.Get("Cache-Control") != "no-store" {
		s.t.Fatalf("%d %q %s", r.StatusCode, r.Header.Get("Cache-Control"), page)
	}
	return secret[7:23], secret
}

// Requirements: 008/FR-011, 008/FR-012, 008/FR-019, 008/FR-027
func TestOwnTokenPages(t *testing.T) {
	s := open(t)
	maria := s.enter(s.Person("maria", accounts.Limits{Trunks: []string{"carrier-1"}}, accounts.RoleViewer))
	pedro := s.enter(s.Person("pedro", accounts.Limits{}, accounts.RoleViewer))
	page := s.follow("/account", maria).body
	if !strings.Contains(page, `id="new-token"`) || strings.Contains(page, `value="nodes.manage"`) || strings.Contains(page, `id="owner"`) {
		t.Error("the form of a token offers what the person does not have")
	}
	n := len(s.audited())
	id, secret := s.once(s.post("/account/tokens", maria, url.Values{"name": {"nightly <b>report</b>"}, "ttl": {"30d"}, "permission": {"calls.view"}}))
	at := "/account/tokens/" + id
	for _, path := range []string{"/account", at} {
		if page := s.follow(path, maria).body; strings.Contains(page, secret) || !strings.Contains(page, "nightly &lt;b&gt;report") {
			t.Errorf("%s: %s", path, page)
		}
	}
	if page := s.follow(at, maria).body; !strings.Contains(page, "carrier-1") || strings.Contains(page, `id="owner-card"`) {
		t.Errorf("its limits: %s", page)
	}
	for _, x := range []struct {
		form   url.Values
		status int
		code   string
	}{
		{url.Values{"name": {"x"}, "permission": {"nodes.manage"}}, http.StatusUnprocessableEntity, "AZ-1710"},
		{url.Values{"name": {"x"}, "trunk": {"carrier-2"}}, http.StatusUnprocessableEntity, "AZ-1710"},
		{url.Values{"name": {"nightly <b>report</b>"}}, http.StatusBadRequest, "AZ-1308"},
	} {
		r := s.post("/account/tokens", maria, x.form)
		if page := text(r); r.StatusCode != x.status || !strings.Contains(page, x.code) || !strings.Contains(page, `<details id="add-token" open`) {
			t.Errorf("%v: %d %s", x.form, r.StatusCode, page)
		}
	}
	// Those of somebody else do not exist.
	if r := s.do(asked{path: at, cookie: pedro}); r.StatusCode != http.StatusNotFound {
		t.Errorf("%d", r.StatusCode)
	}
	for _, do := range []string{"renew", "revoke"} {
		if r := s.post(at+"/action", pedro, url.Values{"do": {do}}); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", do, r.StatusCode)
		}
	}
	if _, again := s.once(s.post(at+"/action", maria, url.Values{"do": {"renew"}, "ttl": {"90d"}})); again == secret || again[7:23] != id {
		t.Error("not renewed")
	}
	if r := s.post(at+"/action", maria, url.Values{"do": {"revoke"}}); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != at+"?saved=1" {
		t.Errorf("%d to %s", r.StatusCode, r.Header.Get("Location"))
	}
	if page := s.follow(at, maria).body; strings.Contains(page, `id="renew"`) || strings.Contains(page, `id="revoke"`) {
		t.Error("a revoked token can still change")
	}
	if page := s.follow("/account", maria).body; !strings.Contains(page, `id="ended-tokens"`) {
		t.Error("it is not among those that ended")
	}
	if l := s.audited()[n:]; len(l) != 3 || l[0].Action != "api_token.create" || l[1].Action != "api_token.renew" || l[2].Action != "api_token.revoke" || l[0].Actor.User != "maria" {
		t.Errorf("%+v", l)
	}
	if strings.Contains(s.audit(), secret[24:]) {
		t.Error("the secret is in the record")
	}
}

// From a token to an account: what it had is there, and it stops with them.
//
// Requirements: 008/FR-011, 008/FR-016, 008/FR-022, 008/FR-024
func TestTokensPage(t *testing.T) {
	s := open(t)
	wall, secret := s.Token("wall", []access.Permission{access.ViewCalls, access.ManageNodes})
	s.Person("maria", accounts.Limits{}, accounts.RoleViewer)
	ann := s.enter(s.Person("ann", accounts.Limits{}, accounts.RoleAdmin))
	maria, err := s.Accounts.Named("maria")
	if err != nil {
		t.Fatal(err)
	}
	s.once(s.post("/tokens", ann, url.Values{"name": {"alpha"}, "permission": {"calls.view"}, "owner": {maria.ID}}))
	page := s.follow("/tokens", ann).body
	if i, j := strings.Index(page, "/tokens/"+wall), strings.Index(page, ">alpha<"); i < 0 || j < i || !strings.Contains(page, `id="without-owner"`) {
		t.Errorf("without an owner is not first: %d %d", i, j)
	}
	at := "/tokens/" + wall
	if page := s.follow(at, ann).body; strings.Contains(page, `id="would-lose"`) || strings.Contains(page, `id="give"`) {
		t.Error("it changes something without a choice")
	}
	page = s.follow(at+"?owner="+maria.ID, ann).body
	if i := strings.Index(page, `id="would-lose"`); i < 0 || !strings.Contains(page[i:], "nodes.manage") || !strings.Contains(page[i:], `id="give"`) {
		t.Errorf("what it would lose: %s", page)
	}
	if r := s.post(at+"/owner", ann, url.Values{"user": {maria.ID}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d %s", r.StatusCode, text(r))
	}
	if x, _ := s.APITokens.Get(wall); x.Owner != maria.ID {
		t.Errorf("%+v", x)
	}
	if page := s.follow("/users/"+maria.ID, ann).body; !strings.Contains(page, at) {
		t.Error("the page of the person does not have their tokens")
	}
	if page := s.follow("/users/"+maria.ID, ann).body; !strings.Contains(page, `id="tokens"`) {
		t.Error("no list")
	}
	if _, _, err := s.Accounts.SetState(root, maria.ID, accounts.Disabled, nothing); err != nil {
		t.Fatal(err)
	}
	if page := s.follow("/tokens", ann).body; !strings.Contains(page, "its owner is disabled") {
		t.Error("it does not say why it stopped")
	}
	if r := s.post(at+"/action", ann, url.Values{"do": {"explode"}}); r.StatusCode != http.StatusBadRequest {
		t.Errorf("%d", r.StatusCode)
	}
	if r := s.do(asked{path: "/tokens/0000000000000000", cookie: ann}); r.StatusCode != http.StatusNotFound {
		t.Errorf("%d", r.StatusCode)
	}
	if _, again := s.once(s.post(at+"/action", ann, url.Values{"do": {"renew"}, "ttl": {"30d"}})); again == secret {
		t.Error("not renewed")
	}

	// Two weeks before it ends, the list says it.
	s.Clock.Forward(17 * 24 * time.Hour)
	ann = s.enter(s.Person("bea", accounts.Limits{}, accounts.RoleAdmin))
	if _, _, err := s.Accounts.SetState(root, maria.ID, accounts.Active, nothing); err != nil {
		t.Fatal(err)
	}
	if page := s.follow(at, ann).body; !strings.Contains(page, "It expires in 14 days or less.") {
		t.Errorf("%s", page)
	}
}
