// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Base is the path of this version of the API.
const Base = "/api/v1"

// endpoint is a row of the table that declares the API. The router, the
// access check, the metrics, the document and the authorization tests are
// made from it; nothing else can answer a path.
type endpoint struct {
	method string
	path   string // below Base, with {name} for a part that varies
	doc    string // one sentence for the reference
	rule   access.Rule
	params []param // of the query; every other one is refused
	body   any     // zero value of its type; nil when it takes none
	most   int64   // bytes of a body; maxBody when 0
	answer any     // zero value of its type
	text   string  // media type that it can have instead of JSON
	events []event // instead of an answer, those of a stream
	status int     // of an answer that is not an error; 200 when 0
	// records are the actions that it writes to the access record. Others
	// are refused.
	records []accesslog.Action
	serve   func(*call) error
}

// param is a parameter of the query.
type param struct {
	name string
	doc  string
	many bool   // may be repeated; the others are refused twice
	kind string // of its value in the document; string when empty
}

// routes finds the endpoint of a request.
type routes struct {
	table []*endpoint
	parts [][]string // of each path
}

// newRoutes checks the table: an endpoint that does not say who may use it
// does not start.
func newRoutes(table []endpoint) (*routes, error) {
	r := &routes{}
	seen := map[string]bool{}
	for i := range table {
		e := &table[i]
		name := e.method + " " + e.path
		shape := []string{e.method}
		for _, p := range split(e.path) {
			if variable(p) {
				p = "{}"
			}
			shape = append(shape, p)
		}
		key := strings.Join(shape, "/")
		switch {
		case !slices.Contains([]string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}, e.method):
			return nil, fmt.Errorf("api: %s: unknown method", name)
		case !strings.HasPrefix(e.path, "/") || slices.Contains(split(e.path), ""):
			return nil, fmt.Errorf("api: %s: not a path", name)
		case seen[key]:
			return nil, fmt.Errorf("api: %s: declared twice", name)
		case e.rule.Permission != "" && !slices.Contains(access.Permissions, e.rule.Permission):
			return nil, fmt.Errorf("api: %s: unknown permission %q", name, e.rule.Permission)
		case !e.rule.Says() || e.rule.Whole && e.rule.Permission == "":
			return nil, fmt.Errorf("api: %s: declares no permission, or is public with one", name)
		case slices.ContainsFunc(e.rule.Or, func(p access.Permission) bool { return !slices.Contains(access.Permissions, p) }):
			return nil, fmt.Errorf("api: %s: unknown permission %q", name, e.rule.Or)
		case e.body != nil && (e.method == http.MethodGet || reflect.TypeOf(e.body).Kind() != reflect.Struct):
			return nil, fmt.Errorf("api: %s: its body cannot be read", name)
		case e.serve == nil || e.doc == "" || (e.answer == nil) == (len(e.events) == 0) || slices.ContainsFunc(e.params, func(p param) bool { return p.name == "" || p.doc == "" }):
			return nil, fmt.Errorf("api: %s: not complete", name)
		}
		seen[key] = true
		r.table = append(r.table, e)
		r.parts = append(r.parts, split(e.path))
	}
	return r, nil
}

func split(path string) []string { return strings.Split(strings.TrimPrefix(path, "/"), "/") }

func variable(part string) bool { return strings.HasPrefix(part, "{") }

// find returns the endpoint of a request and the parts of its path that
// vary. Without one, allow has the methods that the path accepts. A path of
// fixed parts is preferred.
func (r *routes) find(method, escaped string) (found *endpoint, vars map[string]string, allow []string) {
	rest, ok := strings.CutPrefix(escaped, Base+"/")
	if !ok {
		return nil, nil, nil
	}
	parts := strings.Split(rest, "/")
	for i, p := range parts {
		var err error
		if parts[i], err = url.PathUnescape(p); err != nil || p == "" {
			return nil, nil, nil
		}
	}
	for i, e := range r.table {
		got, ok := match(r.parts[i], parts)
		if !ok {
			continue
		}
		if e.method != method {
			allow = append(allow, e.method)
			continue
		}
		if found == nil || len(got) < len(vars) {
			found, vars = e, got
		}
	}
	return found, vars, allow
}

func match(pattern, parts []string) (map[string]string, bool) {
	if len(pattern) != len(parts) {
		return nil, false
	}
	vars := map[string]string{}
	for i, p := range pattern {
		if variable(p) {
			vars[strings.Trim(p, "{}")] = parts[i]
		} else if p != parts[i] {
			return nil, false
		}
	}
	return vars, true
}

// query reads the parameters of a request. What the endpoint does not
// declare is refused, so that a misspelled filter never widens a result.
func (e *endpoint) query(raw string) (url.Values, error) {
	got, err := url.ParseQuery(raw)
	if err != nil {
		return nil, invalid("the query of the address is not encoded correctly")
	}
	names := make([]string, 0, len(got))
	for name := range got {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		i := slices.IndexFunc(e.params, func(p param) bool { return p.name == name })
		switch {
		case i < 0:
			return nil, invalid(fmt.Sprintf("unknown parameter %q%s", clip(name), e.accepted()))
		case !e.params[i].many && len(got[name]) > 1:
			return nil, invalid(fmt.Sprintf("the parameter %q is given twice", name))
		}
	}
	return got, nil
}

// number reads a parameter that is a whole number.
func (c *call) number(name string, def, least, most int) (int, error) {
	if !c.params.Has(name) {
		return def, nil
	}
	n, err := strconv.Atoi(c.params.Get(name))
	if err != nil || n < least || n > most {
		return 0, invalid(fmt.Sprintf("%s is not a number from %d to %d", name, least, most))
	}
	return n, nil
}

// flag reads a parameter that is true or false.
func (c *call) flag(name string, def bool) (bool, error) {
	if !c.params.Has(name) {
		return def, nil
	}
	switch c.params.Get(name) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, invalid(name + " is not true or false")
}

func (e *endpoint) accepted() string {
	if len(e.params) == 0 {
		return "; none is accepted here"
	}
	var names []string
	for _, p := range e.params {
		names = append(names, p.name)
	}
	return "; accepted: " + strings.Join(names, ", ")
}

// clip shortens a text of the requester that is repeated in an answer.
func clip(s string) string {
	if r := []rune(s); len(r) > 64 {
		return string(r[:64]) + "…"
	}
	return s
}

func invalid(why string) error { return errcode.New(errcode.APIRequestInvalid, why) }
