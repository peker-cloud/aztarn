// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// typed is the text of a field with several lines.
func (x seen) typed(id string) string {
	found := all(x.Node, "id", id)
	if len(found) == 0 {
		return "no field"
	}
	if found[0].FirstChild == nil {
		return ""
	}
	return found[0].FirstChild.Data
}

func (x seen) trunk(name string) string {
	for _, n := range all(x.Node, "data-trunk", name) {
		return words(n)
	}
	return ""
}

func (x seen) previewed(name string) string {
	for _, n := range all(x.Node, "data-preview", name) {
		return words(n)
	}
	return ""
}

// Requirements: 006/FR-022, 006/FR-023, 006/FR-030, 006/FR-031, 006/FR-032, 006/FR-034
func TestTrunks(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("settings", []access.Permission{access.ViewCalls, access.ManageSettings})
	cookie := s.signIn(secret, false)
	_, only := s.Token("reader", []access.Permission{access.ViewCalls})
	reader := s.signIn(only, false)

	if x := s.see("/trunks", reader); x.status != http.StatusOK || strings.Contains(x.body, "/trunks/edit") || strings.Contains(x.body, `id="candidates-title"`) || !strings.Contains(x.body, "No trunk is defined") {
		t.Errorf("%d %s", x.status, x.body)
	}
	if x := s.see("/trunks/edit", reader); x.status != http.StatusForbidden {
		t.Errorf("a reader edits trunks: %d", x.status)
	}
	if x := s.see("/trunks/edit?network=192.0.2.77", cookie); x.typed("addresses") != "192.0.2.77" {
		t.Errorf("the address is %q", x.typed("addresses"))
	}

	form := func(more ...string) url.Values {
		v := url.Values{"version": {s.version()}, "of": {"trunk"}, "trunk": {""}, "name": {"carrier-a"}, "label": {"Carrier A"}, "priority": {"100"}, "enabled": {"on"}, "addresses": {"198.51.100.0/24"}, "numbers": {""}, "last": {"24h"}}
		for i := 0; i < len(more); i += 2 {
			v.Set(more[i], more[i+1])
		}
		return v
	}

	// A preview saves nothing.
	before := s.version()
	x, _ := s.send("/trunks/preview", cookie, form("numbers", "callee remove=1 add=99\r\ncaller remove=1"))
	if x.status != http.StatusOK || x.previewed("carrier-a") == "" || x.previewed("none") == "" || !strings.Contains(x.one("looked"), "Nothing is saved yet") {
		t.Fatalf("%d %q %q", x.status, x.previewed("carrier-a"), x.one("why"))
	}
	if s.version() != before || x.field("name") != "carrier-a" || x.typed("numbers") != "callee remove=1 add=99\ncaller remove=1" {
		t.Errorf("saved, or lost: %q %q", x.field("name"), x.typed("numbers"))
	}

	// Wrong lines keep what was typed and say where they are.
	x, _ = s.send("/trunks", cookie, form("addresses", "\n198.51.100.0/24 port=0\nnowhere", "priority", "9999"))
	if x.status != http.StatusBadRequest || !strings.Contains(x.one("not-accepted"), "addresses:2.ports[0]") || !strings.Contains(x.one("not-accepted"), "addresses:3.network") || !strings.Contains(x.one("not-accepted"), "priority") || x.field("priority") != "9999" {
		t.Errorf("%d %q", x.status, x.one("not-accepted"))
	}
	if x, _ = s.send("/trunks", cookie, form("addresses", "198.51.100.0/24 what=1")); !strings.Contains(x.one("not-accepted"), "addresses:1 what=1 is not one of the parts") {
		t.Errorf("%d %q", x.status, x.one("not-accepted"))
	}

	list := s.save("/trunks", cookie, form())
	if got := list.trunk("carrier-a"); !strings.Contains(got, "Carrier A") || !strings.Contains(got, "198.51.100.0/24") || !strings.Contains(got, "enabled") {
		t.Errorf("the row is %q", got)
	}
	if x := s.see("/trunks", reader); strings.Contains(x.trunk("carrier-a"), "198.51.100.0/24") {
		t.Error("a reader sees the networks")
	}

	// Two people: the second one does not write over the first.
	late := form("trunk", "carrier-a", "label", "Mine")
	s.save("/trunks", cookie, form("trunk", "carrier-a", "label", "Theirs"))
	x, _ = s.send("/trunks", cookie, late)
	if x.status != http.StatusPreconditionFailed || x.field("label") != "Mine" || x.one("label-now") != "Saved now: Theirs" || x.one("changed-by") == "" {
		t.Errorf("%d %q %q", x.status, x.field("label"), x.one("label-now"))
	}

	// Its own rules go with it.
	s.change(func(d *definitions.Document) {
		off := false
		d.Overrides = []definitions.Override{{Scope: definitions.Scope{Trunk: "carrier-a"}, Rules: map[string]definitions.RuleChange{"media.loss": {Enabled: &off}}}}
	})
	remove := url.Values{"version": {s.version()}, "of": {"trunk"}, "trunk": {"carrier-a"}, "remove": {"1"}}
	if x := s.see("/trunks/edit?trunk=carrier-a", cookie); x.one("remove-rules") == "" || strings.Contains(x.body, `name="remove"`) {
		t.Error("the rules of the trunk would go without the permission for them")
	}
	if x, _ := s.send("/trunks", cookie, remove); x.status != http.StatusForbidden {
		t.Errorf("they went: %d", x.status)
	}
	_, secret = s.Token("both", []access.Permission{access.ViewCalls, access.ManageSettings, access.ManageRules})
	s.save("/trunks", s.signIn(secret, false), remove)
	if d := s.Definitions.Current().Document(); len(d.Trunks) != 0 || len(d.Overrides) != 0 {
		t.Errorf("left: %+v %+v", d.Trunks, d.Overrides)
	}
	if x := s.see("/trunks/edit?trunk=carrier-a", cookie); x.status != http.StatusNotFound {
		t.Errorf("a trunk that is not there: %d", x.status)
	}
}

// Requirements: 006/FR-023, 006/FR-032
func TestNumbers(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("settings", []access.Permission{access.ManageSettings})
	cookie := s.signIn(secret, false)
	form := url.Values{"version": {s.version()}, "of": {"numbers"}, "numbers": {"callee remove=1 add=99"}, "destinations": {"national: 99, 54\nabroad: 00"}, "last": {"24h"}}
	x, _ := s.send("/trunks/preview", cookie, form)
	if x.status != http.StatusOK || !strings.Contains(x.one("groups"), "national") || !strings.Contains(x.body, "The numbers are not shown") {
		t.Fatalf("%d %q %s", x.status, x.one("groups"), x.one("why"))
	}
	page := s.save("/numbers", cookie, form)
	if page.typed("destinations") != "national: 99, 54\nabroad: 00" || page.typed("numbers") != "callee remove=1 add=99" {
		t.Errorf("%q %q", page.typed("destinations"), page.typed("numbers"))
	}
	form = url.Values{"version": {s.version()}, "of": {"numbers"}, "destinations": {"one: 5\ntwo: 5"}}
	if x, _ := s.send("/numbers", cookie, form); x.status != http.StatusBadRequest || !strings.Contains(x.one("not-accepted"), "destinations:2.prefixes[0]") {
		t.Errorf("%d %q", x.status, x.one("not-accepted"))
	}
}
