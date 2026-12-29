// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
)

func nothing(*request) error { return nil }

var calls = access.Rule{Permission: access.ViewCalls}

// example is a table with a page of every kind.
func example(t *testing.T) *pages {
	t.Helper()
	p, err := newPages([]page{
		{method: "GET", path: "/", rule: access.Rule{Anyone: true}, monitoring: true, title: "a", serve: nothing},
		{method: "GET", path: "/sign-in", rule: access.Rule{Public: true}, params: []string{"next"}, title: "a", serve: nothing},
		{method: "GET", path: "/system", rule: access.Rule{Permission: access.ManageSettings, Whole: true}, title: "a", navigation: &entry{order: 9, icon: "system"}, serve: nothing},
		{method: "GET", path: "/search", rule: calls, params: []string{"q", "from"}, title: "a", navigation: &entry{order: 2, icon: "search"}, serve: nothing},
		{method: "GET", path: "/live", rule: calls, monitoring: true, title: "a", navigation: &entry{order: 1, icon: "live"}, serve: nothing},
		{method: "GET", path: "/live/panel", rule: calls, monitoring: true, passive: true, file: true, serve: nothing},
		{method: "GET", path: "/nodes/hep-source", rule: calls, title: "a", serve: nothing},
		{method: "GET", path: "/nodes/{id}", rule: calls, title: "a", serve: nothing},
		{method: "POST", path: "/nodes/{id}", rule: calls, title: "a", serve: nothing},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Requirements: 005/FR-022
func TestTableIsChecked(t *testing.T) {
	good := page{method: "GET", path: "/x/{id}", rule: calls, title: "a", serve: nothing}
	if _, err := newPages([]page{good}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*page){
		"nobody said who":         func(p *page) { p.rule = access.Rule{} },
		"unknown permission":      func(p *page) { p.rule.Permission = "calls.all" },
		"public and a permission": func(p *page) { p.rule.Public = true },
		"anyone and a permission": func(p *page) { p.rule.Anyone = true },
		"public and whole":        func(p *page) { p.rule = access.Rule{Public: true, Whole: true} },
		"no title":                func(p *page) { p.title = "" },
		"a file with a title":     func(p *page) { p.file = true },
		"no code":                 func(p *page) { p.serve = nil },
		"method":                  func(p *page) { p.method = "PUT" },
		"path of the API":         func(p *page) { p.path = "/api/v1/x" },
		"path":                    func(p *page) { p.path = "/x//y" },
		"navigation to a part":    func(p *page) { p.navigation = &entry{icon: "live"} },
		"navigation, no icon":     func(p *page) { p.path, p.navigation = "/x", &entry{} },
		"a form to read":          func(p *page) { p.form = []string{"a"} },
	} {
		p := good
		change(&p)
		if _, err := newPages([]page{p}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	twice := good
	twice.path = "/x/{other}"
	if _, err := newPages([]page{good, twice}); err == nil {
		t.Error("two pages for a path")
	}
}

// Requirements: 005/FR-021, 005/FR-022
func TestFindAndNavigation(t *testing.T) {
	p := example(t)
	for _, x := range []struct{ method, path, want, id, allow string }{
		{"GET", "/", "/", "", ""},
		{"GET", "/live", "/live", "", ""},
		{"GET", "/nodes/hep-source", "/nodes/hep-source", "", ""},
		{"GET", "/nodes/a%2Fb", "/nodes/{id}", "a/b", ""},
		{"POST", "/nodes/a", "/nodes/{id}", "a", ""},
		{"POST", "/live", "", "", "GET"},
		{"HEAD", "/nodes/a", "", "", "GET,POST"},
		{"GET", "/live/", "", "", ""},
		{"GET", "//live", "", "", ""},
		{"GET", "/other", "", "", ""},
		{"GET", "/nodes/%zz", "", "", ""},
		{"GET", "", "", "", ""},
	} {
		got, vars, allow := p.find(x.method, x.path)
		path := ""
		if got != nil {
			path = got.path
		}
		if path != x.want || vars["id"] != x.id || strings.Join(allow, ",") != x.allow {
			t.Errorf("%s %s: %q %v %v", x.method, x.path, path, vars, allow)
		}
	}
	nodes, err := access.Nodes("edge-a")
	if err != nil {
		t.Fatal(err)
	}
	for name, x := range map[string]struct {
		who        *access.Identity
		monitoring bool
		want       string
	}{
		"nobody":            {nil, false, ""},
		"without a right":   {&access.Identity{Scope: access.Everything()}, false, ""},
		"calls":             {&access.Identity{Permissions: []access.Permission{access.ViewCalls}, Scope: access.Everything()}, false, "/live /search"},
		"everything":        {&access.Identity{Permissions: access.Permissions, Scope: access.Everything()}, false, "/live /search /system"},
		"limited to a node": {&access.Identity{Permissions: access.Permissions, Scope: nodes}, false, "/live /search"},
		"monitoring screen": {&access.Identity{Permissions: access.Permissions, Scope: access.Everything()}, true, "/live"},
	} {
		var got []string
		for _, r := range p.navigation(x.who, x.monitoring) {
			got = append(got, r.path)
		}
		if strings.Join(got, " ") != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

// Requirements: 005/FR-018
func TestParametersAndNext(t *testing.T) {
	p := example(t)
	search, _, _ := p.find("GET", "/search")
	for raw, ok := range map[string]bool{"": true, "q=a&from=b": true, "querry=a": false, "q=a&q=b": false, "q=%zz": false} {
		if _, err := search.query(raw); (err == nil) != ok {
			t.Errorf("%q: %v", raw, err)
		}
	}
	for raw, want := range map[string]string{
		"/search?q=to:5550002&from=1": "/search?from=1&q=to%3A5550002", "/nodes/a": "/nodes/a", "/": "/",
		"/search?querry=1": "", "/sign-in": "", "/live/panel": "", "//example.com": "", "https://example.com/search": "", "/api/v1/calls": "", `/\example.com`: "", "": "",
	} {
		if a, ok := p.next(raw); a.String() != want || ok != (want != "") {
			t.Errorf("%q: %q", raw, a)
		}
	}
}

// Every page is in contracts/pages.md, equal to its row there.
//
// Requirements: 005/FR-021, 005/FR-022
func TestTableIsTheContract(t *testing.T) {
	raw, err := os.ReadFile("../../specs/005-web-ui/contracts/pages.md")
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ permission, whole, monitoring, passive, records string }
	declared := map[string]row{}
	code := regexp.MustCompile("`([^`]+)`")
	for line := range strings.Lines(string(raw)) {
		cells := strings.Split(strings.TrimSpace(line), " | ")
		if len(cells) < 6 || !strings.HasPrefix(line, "| `") {
			continue
		}
		var records []string
		for _, m := range code.FindAllStringSubmatch(cells[5], -1) {
			records = append(records, m[1])
		}
		slices.Sort(records)
		for _, m := range code.FindAllStringSubmatch(cells[0], -1) {
			declared[m[1]] = row{strings.Trim(cells[1], "`"), cells[2], cells[3], cells[4], strings.Join(records, " ")}
		}
	}
	// Those of 006 to 009 have no column for the monitoring screens: none is
	// for them.
	var later []byte
	for _, name := range []string{"006-quality-analytics", "007-leg-correlation", "008-users-access-audit", "009-alerts-integrations"} {
		b, err := os.ReadFile("../../specs/" + name + "/contracts/pages.md")
		if err != nil {
			t.Fatal(err)
		}
		later = append(later, b...)
	}
	for line := range strings.Lines(string(later)) {
		cells := strings.Split(strings.TrimSpace(line), " | ")
		if len(cells) != 5 || !strings.HasPrefix(line, "| `GET ") && !strings.HasPrefix(line, "| `POST ") {
			continue
		}
		var records []string
		for _, m := range code.FindAllStringSubmatch(cells[3], -1) {
			records = append(records, m[1])
		}
		slices.Sort(records)
		for _, m := range code.FindAllStringSubmatch(cells[0], -1) {
			passive := "no"
			if cells[1] == "public" {
				passive = "–"
			} else if strings.Contains(cells[4], "Passive:") {
				passive = "yes"
			}
			declared[m[1]] = row{strings.Trim(cells[1], "`"), cells[2], "no", passive, strings.Join(records, " ")}
		}
	}
	if len(declared) < 25 {
		t.Fatalf("only %d rows read", len(declared))
	}
	p, err := newPages(table())
	if err != nil {
		t.Fatal(err)
	}
	yes := func(b bool) string { return map[bool]string{true: "yes", false: "no"}[b] }
	for _, r := range p.rows {
		want, ok := declared[r.method+" "+r.path]
		if !ok {
			t.Errorf("%s %s is not in the contract", r.method, r.path)
			continue
		}
		got := row{string(r.rule.Permission), yes(r.rule.Whole), yes(r.monitoring), yes(r.passive), ""}
		switch {
		case r.rule.Public:
			got.permission, got.whole, got.passive = "public", "–", "–"
		case r.rule.Anyone:
			got.permission = "– (session)"
		case r.rule.Person:
			got.permission = "– (user)"
		}
		var records []string
		for _, a := range r.records {
			records = append(records, string(a))
		}
		slices.Sort(records)
		got.records = strings.Join(records, " ")
		if got != want {
			t.Errorf("%s %s: %+v, the contract says %+v", r.method, r.path, got, want)
		}
		delete(declared, r.method+" "+r.path)
	}
	// The rest of the contract is served as well.
	for name := range declared {
		method, path, _ := strings.Cut(name, " ")
		path = strings.NewReplacer("{hash}", "x", "{file}", "app.css").Replace(path)
		if r, _, _ := p.find(method, path); r == nil || strings.Contains(path, "{") {
			t.Errorf("%s of the contract is not served", name)
		}
	}
}
