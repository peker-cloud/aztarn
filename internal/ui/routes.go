// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// page is a row of the table that declares the UI (data-model.md Page). The
// router, the navigation, the metrics and the access tests are made from
// it; nothing else can answer a path.
type page struct {
	method, path string // {name} is a part that varies
	// rule says who may open it. With Anyone, whoever is signed in: such a
	// page shows nothing that a permission protects.
	rule       access.Rule
	monitoring bool // a monitoring screen may ask for it
	setup      bool // a step of a sign-in: only a session of that kind opens it
	passive    bool // it does not count as use of the session
	records    []accesslog.Action
	params     []string // of the address; every other one is refused
	foreign    bool     // another site makes its address: what is not in params is left aside
	several    string   // the one of params that can be given more than once
	form       []string // fields of the body of a POST; every other one is refused
	many       []string // those of form that can be given more than once
	most       int64    // bytes of the body; 64 KiB when 0
	title      string   // catalog key
	file       bool     // it answers something that is not a page: a file, data or a stream
	wide       bool     // it uses the full width
	navigation *entry
	group      string // of pages that lead to each other, with tabs
	serve      func(*request) error
}

// entry is a place in the navigation.
type entry struct {
	order int
	icon  string
	keys  string // its shortcut, such as "g l"
	title string // catalog key, when it is not that of the page
}

// pages is the table.
type pages struct {
	rows  []*page
	paths *html.Paths
}

// newPages checks the table: a row that does not say who may open it does
// not start.
func newPages(rows []page) (*pages, error) {
	p := &pages{}
	seen, patterns := map[string]bool{}, []string{}
	for i := range rows {
		r := &rows[i]
		name := r.method + " " + r.path
		shape := r.method
		for _, part := range strings.Split(r.path, "/") {
			if strings.HasPrefix(part, "{") {
				part = "{}"
			}
			shape += "/" + part
		}
		switch {
		case r.method != http.MethodGet && r.method != http.MethodPost:
			return nil, fmt.Errorf("ui: %s: unknown method", name)
		case !strings.HasPrefix(r.path, "/") || strings.HasPrefix(r.path+"/", api.Base+"/") || r.path != "/" && slices.Contains(strings.Split(r.path, "/")[1:], ""):
			return nil, fmt.Errorf("ui: %s: not a path of the UI", name)
		case seen[shape]:
			return nil, fmt.Errorf("ui: %s: declared twice", name)
		case r.rule.Permission != "" && !slices.Contains(access.Permissions, r.rule.Permission):
			return nil, fmt.Errorf("ui: %s: unknown permission %q", name, r.rule.Permission)
		case !r.rule.Says():
			return nil, fmt.Errorf("ui: %s: does not say who may open it, or says it twice", name)
		case r.rule.Whole && r.rule.Permission == "":
			return nil, fmt.Errorf("ui: %s: only a permission can be about the whole installation", name)
		case r.serve == nil || r.title == "" && !r.file:
			return nil, fmt.Errorf("ui: %s: without title or code", name)
		case r.setup && (!r.rule.Person || r.monitoring || r.file || r.navigation != nil):
			return nil, fmt.Errorf("ui: %s: is not a step of a sign-in", name)
		case r.foreign && (!r.rule.Public || r.navigation != nil):
			return nil, fmt.Errorf("ui: %s: is not where another site returns to", name)
		case r.file && (r.wide || r.title != ""):
			return nil, fmt.Errorf("ui: %s: is not a page, and has a title or width of one", name)
		case len(r.form) > 0 && r.method != http.MethodPost:
			return nil, fmt.Errorf("ui: %s: only a POST has a form", name)
		case r.navigation != nil && (r.navigation.icon == "" || r.method != http.MethodGet || r.file || strings.Contains(r.path, "{")):
			return nil, fmt.Errorf("ui: %s: cannot be in the navigation", name)
		}
		seen[shape] = true
		p.rows = append(p.rows, r)
		if !slices.Contains(patterns, r.path) {
			patterns = append(patterns, r.path)
		}
	}
	p.paths = html.NewPaths(patterns...)
	return p, nil
}

// find returns the page of a request and the parts of its path that vary.
// Without one, allow has the methods that the path accepts.
func (p *pages) find(method, escaped string) (found *page, vars map[string]string, allow []string) {
	pattern, values, ok := p.paths.Match(escaped)
	if !ok {
		return nil, nil, nil
	}
	for _, r := range p.rows {
		if r.path != pattern {
			continue
		}
		if r.method != method {
			allow = append(allow, r.method)
			continue
		}
		vars = map[string]string{}
		for _, part := range strings.Split(pattern, "/") {
			if strings.HasPrefix(part, "{") {
				vars[strings.Trim(part, "{}")], values = values[0], values[1:]
			}
		}
		return r, vars, nil
	}
	return nil, nil, allow
}

// query reads the parameters of an address. One that is misspelled is
// refused, so that it never widens a result.
func (r *page) query(raw string) (url.Values, error) {
	got, err := url.ParseQuery(raw)
	if err != nil {
		return nil, errcode.New(errcode.APIRequestInvalid, "the query of the address is not encoded correctly")
	}
	if r.foreign {
		return onlyKnown(got, r.params), nil
	}
	for name, values := range got {
		if !slices.Contains(r.params, name) || len(values) > 1 && name != r.several {
			return nil, errcode.New(errcode.APIRequestInvalid, fmt.Sprintf("unknown parameter %q, or given twice", name))
		}
	}
	return got, nil
}

// next returns the address of a page that somebody asked for before they
// signed in. It is never one of another server, nor one that only answers
// to a form or a script.
func (p *pages) next(raw string) (html.Address, bool) {
	a, ok := p.paths.Parse(raw)
	if !ok {
		return html.Address{}, false
	}
	_, query, _ := strings.Cut(a.String(), "?")
	r, _, _ := p.find(http.MethodGet, a.Path())
	if r == nil || r.file || r.setup || r.rule.Public {
		return html.Address{}, false
	}
	if _, err := r.query(query); err != nil {
		return html.Address{}, false
	}
	return a, true
}

// open tells whether somebody may open a page. It is only for what is
// shown; the decision about a request is that of the API.
func (r *page) open(who *access.Identity, monitoring bool) bool {
	if monitoring && !r.monitoring {
		return false
	}
	_, err := access.Decide(who, r.rule)
	return err == nil
}

// navigation are the pages that somebody may open, in their order.
func (p *pages) navigation(who *access.Identity, monitoring bool) []*page {
	var out []*page
	for _, r := range p.rows {
		if r.navigation != nil && r.open(who, monitoring) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b *page) int { return cmp.Compare(a.navigation.order, b.navigation.order) })
	return out
}
