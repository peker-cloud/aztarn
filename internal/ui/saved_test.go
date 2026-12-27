// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

// send posts a form and returns the answer as a page, and where it leads.
func (s *site) send(path, cookie string, form url.Values) (seen, string) {
	s.t.Helper()
	s.Clock.Forward(time.Second)
	r := s.do(asked{method: http.MethodPost, path: path, cookie: cookie, form: form})
	x := seen{status: r.StatusCode, body: text(r)}
	x.Node = parsed(s.t, x.body)
	return x, r.Header.Get("Location")
}

// saved are those that a token has through the API.
func (s *site) saved(secret string) (out api.SavedSearches) {
	s.t.Helper()
	s.get(secret, "/saved-searches", &out)
	return out
}

func (s *site) get(secret, path string, v any) {
	s.t.Helper()
	s.Clock.Forward(time.Second)
	r, _ := http.NewRequestWithContext(s.t.Context(), http.MethodGet, s.URL+api.Base+path, nil)
	r.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil || resp.StatusCode != http.StatusOK {
		s.t.Fatal(path, resp.Status, err)
	}
}

func names(x seen) (out []string) {
	for _, list := range all(x.Node, "id", "saved") {
		for _, a := range all(list, "href", "") {
			out = append(out, words(a))
		}
	}
	return out
}

func has(x seen, id string) bool { return len(all(x.Node, "id", id)) == 1 }

const savedFrom, savedTo = "2026-12-01T10:00:00Z", "2026-12-02T10:00:00Z"

// Requirements: 005/FR-012, 005/FR-022
func TestSavedSearch(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	_, other := s.Token("colleague", []access.Permission{access.ViewCalls})
	mine, theirs := s.signIn(secret, false), s.signIn(other, false)

	page := s.see(find("code:486", "from", savedFrom, "to", savedTo), mine)
	if !has(page, "save") || len(names(page)) != 0 || has(page, "saved-search") {
		t.Fatalf("before saving: %q", names(page))
	}
	form := url.Values{"name": {" Busy "}, "q": {"code:486"}, "from": {savedFrom}, "to": {savedTo}, "last": {"24h"}}
	_, to := s.send("/saved-searches", mine, form)
	list := s.saved(secret).SavedSearches
	if len(list) != 1 || list[0].Name != "Busy" || list[0].Query != "code:486" || list[0].Range.Last == nil || *list[0].Range.Last != "24h" || list[0].Shared {
		t.Fatalf("saved %+v", list)
	}
	id := list[0].ID
	if !sameAddress(to, find("code:486", "from", savedFrom, "to", savedTo, "saved", id)) {
		t.Errorf("after saving, to %s", to)
	}
	page = s.see(to, mine)
	if page.status != 200 || !slices.Equal(names(page), []string{"Busy"}) || !has(page, "change-saved") || !has(page, "delete-saved") || has(page, "not-saved") {
		t.Errorf("%d %q\n%s", page.status, names(page), page.one("saved-search"))
	}
	// It counts from the moment in which it is opened.
	r := s.do(asked{path: "/search?saved=" + id, cookie: mine})
	u, _ := url.Parse(r.Header.Get("Location"))
	from, _ := time.Parse(time.RFC3339, u.Query().Get("from"))
	until, _ := time.Parse(time.RFC3339, u.Query().Get("to"))
	if v := u.Query(); v.Get("q") != "code:486" || v.Get("saved") != id || until.Sub(from) != 24*time.Hour || s.Clock.Now().Sub(until).Abs() > time.Minute {
		t.Errorf("opens %s", u)
	}
	// Private: nobody else sees it, also with its address.
	if r := s.do(asked{path: "/search?saved=" + id, cookie: theirs}); r.StatusCode != http.StatusNotFound {
		t.Errorf("a private one: %d", r.StatusCode)
	}
	if page := s.see(to, theirs); page.status != 200 || len(names(page)) != 0 || has(page, "saved-search") || strings.Contains(page.body, "Busy") {
		t.Errorf("%d, somebody else sees a private one", page.status)
	}

	// Another query on the screen is not what is saved, until it is.
	changed := find("code:603", "from", savedFrom, "to", savedTo, "saved", id)
	if page = s.see(changed, mine); !has(page, "not-saved") {
		t.Error("the page does not say that the query is another one")
	}
	form = url.Values{"name": {"Declined"}, "q": {"code:603"}, "from": {savedFrom}, "to": {savedTo}, "last": {""}, "shared": {"1"}, "version": {"1"}}
	s.send("/saved-searches/"+id, mine, form)
	x := s.saved(secret).SavedSearches[0]
	if x.Name != "Declined" || x.Query != "code:603" || x.Range.Last != nil || x.Range.From.Format(time.RFC3339) != savedFrom || !x.Shared || x.Version != 2 {
		t.Errorf("changed to %+v", x)
	}
	if page = s.see(changed, mine); has(page, "not-saved") {
		t.Error("what is on the screen is saved")
	}
	// Shared: others see whose it is and run it, and cannot change it.
	page = s.see(changed, theirs)
	if got := names(page); len(got) != 1 || got[0] != "Declinedby person" || !has(page, "saved-search") || has(page, "change-saved") || has(page, "delete-saved") {
		t.Errorf("a shared one: %q", got)
	}
	for _, path := range []string{"/saved-searches/" + id, "/saved-searches/" + id + "/delete"} {
		f := form
		if strings.HasSuffix(path, "delete") {
			f = url.Values{}
		}
		if page, _ := s.send(path, theirs, f); page.status != http.StatusForbidden || !strings.Contains(page.body, "only its owner") {
			t.Errorf("%s of somebody else: %d", path, page.status)
		}
	}

	// The version that was read is old: the page says how it is now, keeps
	// what was typed, and can replace it.
	form.Set("name", "Mine")
	page, _ = s.send("/saved-searches/"+id, mine, form)
	if page.status != http.StatusConflict || !strings.Contains(page.body, "AZ-1333") || !strings.Contains(page.one("now"), "Declined") || page.value("sent-name") != "Mine" {
		t.Errorf("an old version: %d %q %q", page.status, page.one("now"), page.value("sent-name"))
	}
	version := all(page.Node, "name", "version")
	if v, _ := attr(version[0], "value"); v != "2" {
		t.Errorf("the form sends version %s", v)
	}
	form.Set("version", "2")
	if _, to = s.send("/saved-searches/"+id, mine, form); to == "" || s.saved(secret).SavedSearches[0].Name != "Mine" {
		t.Error("not replaced")
	}

	// Everything is in the empty search.
	if page = s.see("/search", mine); !strings.Contains(page.one("all-saved"), "Mine") || !strings.Contains(page.one("all-saved"), "code:603") {
		t.Errorf("%q", page.one("all-saved"))
	}
	if _, to = s.send("/saved-searches/"+id+"/delete", mine, url.Values{}); to != "/search" || len(s.saved(secret).SavedSearches) != 0 {
		t.Errorf("not deleted, to %q", to)
	}
	if page, _ := s.send("/saved-searches/"+id, mine, form); page.status != http.StatusNotFound {
		t.Errorf("one that was deleted: %d", page.status)
	}
}

func sameAddress(a, b string) bool {
	x, e1 := url.Parse(a)
	y, e2 := url.Parse(b)
	return e1 == nil && e2 == nil && x.Path == y.Path && x.Query().Encode() == y.Query().Encode()
}

// Requirements: 005/FR-012, 005/FR-013
func TestSavedSearchRefused(t *testing.T) {
	s := open(t, func(c *config.Config) { c.SavedSearches.MaxPerOwner = 1 })
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	good := url.Values{"name": {"First"}, "q": {"to:*0142"}, "from": {savedFrom}, "to": {savedTo}, "last": {"24h"}}
	s.send("/saved-searches", cookie, good)
	for name, x := range map[string]struct {
		change     url.Values
		status     int
		code, says string
	}{
		"without a name":  {url.Values{"name": {"  "}}, 400, "AZ-1308", "1 to 100 printable characters"},
		"a repeated name": {url.Values{}, 400, "AZ-1308", "has this name"},
		"a wrong query":   {url.Values{"name": {"Other"}, "q": {"too:1"}}, 400, "AZ-1301", "too"},
		"without a range": {url.Values{"name": {"Other"}, "from": {""}, "to": {""}, "last": {""}}, 400, "AZ-1308", "last, or both"},
		"one too many":    {url.Values{"name": {"Other"}}, 409, "AZ-1334", ""},
	} {
		form := url.Values{}
		for k, v := range good {
			form[k] = v
		}
		for k, v := range x.change {
			form[k] = v
		}
		page, _ := s.send("/saved-searches", cookie, form)
		if page.status != x.status || !strings.Contains(page.one("why"), x.code) || !strings.Contains(page.one("why"), x.says) || page.value("sent-name") != strings.TrimSpace(form.Get("name")) {
			t.Errorf("%s: %d %q, name %q", name, page.status, page.one("why"), page.value("sent-name"))
		}
	}
	// In the language of the person, the reason too.
	good.Set("name", "")
	r := s.do(asked{method: "POST", path: "/saved-searches", cookie: cookie, form: good, header: map[string]string{"Accept-Language": "es"}})
	if body := text(r); !strings.Contains(body, "el nombre debe tener de 1 a 100 caracteres visibles") {
		t.Error("the reason is not in Spanish")
	}
}

// One of another version: it stays, and its page explains it.
//
// Requirements: 005/FR-012
func TestSavedSearchThatCannotBeRead(t *testing.T) {
	const id = "0198c0de-0000-7000-8000-000000000001"
	s := open(t, func(c *config.Config) {
		file := `[{"id":"` + id + `","name":"Later","query":"to:*0142 mood:calm","range":{"last":"24h"},"owner":{"kind":"token","id":"0198c0de00","name":"gone"},"shared":true,"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z","version":1}]`
		if err := os.WriteFile(filepath.Join(c.State.Dir, state.FileSavedSearches), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	_, secret := s.Token("person", []access.Permission{access.ViewCalls})
	cookie := s.signIn(secret, false)
	if page := s.see("/search", cookie); !strings.Contains(page.one("all-saved"), "Cannot be run now: AZ-1301") {
		t.Errorf("%q", page.one("all-saved"))
	}
	r := s.do(asked{path: "/search?saved=" + id, cookie: cookie})
	page := s.see(r.Header.Get("Location"), cookie)
	if page.status != 400 || page.one("mistake") != "mood" || !strings.Contains(page.one("saved-search"), "Later") || has(page, "delete-saved") || has(page, "change-saved") {
		t.Errorf("%d, mistake %q, %q", page.status, page.one("mistake"), page.one("saved-search"))
	}
}

// The shared one of somebody whose token ended can be deleted by whoever
// manages the installation.
//
// Requirements: 005/FR-012, 005/FR-022
func TestSavedSearchWithoutItsOwner(t *testing.T) {
	s := open(t)
	id, secret := s.Token("person", nil)
	_, other := s.Token("admin", nil)
	form := url.Values{"name": {"Later"}, "q": {"to:*0142"}, "from": {savedFrom}, "to": {savedTo}, "last": {"24h"}, "shared": {"1"}}
	s.send("/saved-searches", s.signIn(secret, false), form)
	x := s.saved(secret).SavedSearches[0]
	admin := s.signIn(other, false)
	path := find("", "from", savedFrom, "to", savedTo, "saved", x.ID)
	if page := s.see(path, admin); !has(page, "saved-search") || has(page, "delete-saved") {
		t.Error("its owner is still there")
	}
	if _, _, err := s.APITokens.Revoke(id, state.Actor{User: "root"}, nil); err != nil {
		t.Fatal(err)
	}
	if page := s.see(path, admin); !has(page, "delete-saved") || has(page, "change-saved") {
		t.Error("nobody can delete one whose owner has ended")
	}
	if _, to := s.send("/saved-searches/"+x.ID+"/delete", admin, url.Values{}); to != "/search" {
		t.Errorf("not deleted, to %q", to)
	}
}

// Requirements: 005/FR-012
func TestSavedSearchesOfTheSidebar(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	_, other := s.Token("colleague", nil)
	cookie := s.signIn(secret, false)
	theirs := s.signIn(other, false)
	form := func(name string) url.Values {
		return url.Values{"name": {name}, "q": {""}, "from": {savedFrom}, "to": {savedTo}, "last": {"1h"}, "shared": {"1"}}
	}
	for i := range 21 {
		s.send("/saved-searches", theirs, form(fmt.Sprintf("a%02d", i)))
	}
	s.send("/saved-searches", cookie, form("zeta"))
	page := s.see("/live", cookie)
	if got := names(page); len(got) != 20 || got[0] != "zeta" || got[1] != "a00by colleague" || !strings.Contains(page.body, "All 22") {
		t.Errorf("%q", got)
	}
	if screen := s.see("/live", s.signIn(secret, true)); len(names(screen)) != 0 {
		t.Error("a monitoring screen lists saved searches")
	}
}
