// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// kinds are endpoints of every kind of rule. The matrix also covers those
// of the API itself.
func kinds() []endpoint {
	var out []endpoint
	for _, whole := range []bool{false, true} {
		for _, p := range access.Permissions {
			e := get("/matrix/"+strings.NewReplacer(".", "-", "_", "-").Replace(string(p))+map[bool]string{true: "-whole"}[whole], ok)
			e.rule = access.Rule{Permission: p, Whole: whole}
			out = append(out, e)
		}
	}
	return out
}

// Requirements: 004/FR-012, 004/FR-026, 004/FR-030, 006/FR-037
func TestAuthorizationMatrix(t *testing.T) {
	o := Options{}
	served := map[string]bool{}
	endpoints := append(table(&o), kinds()...)
	r := newRig(t, kinds()...)
	for _, e := range r.s.routes.table {
		e.serve = func(c *call) error { served[c.id] = true; return ok(c) }
	}
	for _, e := range endpoints {
		var parts []string
		for _, p := range split(e.path) {
			if variable(p) {
				p = "x"
			}
			parts = append(parts, p)
		}
		check := func(name string, who *access.Identity, status int, code errcode.Code) {
			t.Helper()
			r.who = map[string]*access.Identity{"token": who}
			if who == nil {
				r.who = nil
			}
			r.s.perIdentity, r.s.perAddress, r.s.failures = unlimited(), unlimited(), unlimited()
			w := r.do(asked{method: e.method, path: "/" + strings.Join(parts, "/"), token: "token"})
			if served[w.Header().Get("X-Request-Id")] != (status == 200) {
				t.Errorf("%s %s, %s: served %t", e.method, e.path, name, status != 200)
			}
			if status == 200 {
				if w.Code != 200 {
					t.Errorf("%s %s, %s: %d", e.method, e.path, name, w.Code)
				}
				return
			}
			r.failed(w, status, code)
		}
		if e.rule.Public {
			check("without identity", nil, 200, errcode.Code{})
			continue
		}
		id := func(p []access.Permission, s access.Scope) *access.Identity {
			return &access.Identity{Kind: access.KindToken, ID: "1", Permissions: p, Scope: s}
		}
		// Expired and revoked tokens have no identity either (access.Tokens).
		check("without identity", nil, 401, errcode.APIUnauthenticated)
		if e.rule.Anyone || e.rule.Person {
			status, code := 200, errcode.Code{}
			if e.rule.Person {
				status, code = 403, errcode.NeedsPerson
			}
			check("a token without permissions", id(nil, access.Everything()), status, code)
			check("a token with all", id(access.Permissions, access.Everything()), status, code)
			owned := id(access.Permissions, access.Everything())
			if owned.Owner = (&access.Person{ID: "2", Name: "ann"}); e.rule.Reads {
				status, code = 200, errcode.Code{}
			}
			check("a token of a person", owned, status, code)
			check("a person", &access.Identity{Kind: access.KindUser, ID: "1"}, 200, errcode.Code{})
			continue
		}
		check("without permissions", id(nil, access.Everything()), 403, errcode.APIPermissionMissing)
		for _, p := range access.Missing(nil, e.rule.Permission) {
			rest := slices.DeleteFunc(slices.Clone(access.Permissions), func(x access.Permission) bool { return x == p || slices.Contains(e.rule.Or, x) })
			check("without "+string(p), id(rest, access.Everything()), 403, errcode.APIPermissionMissing)
		}
		check("allowed", id(access.Missing(nil, e.rule.Permission), access.Everything()), 200, errcode.Code{})
		for _, p := range e.rule.Or {
			check("allowed by "+string(p), id(access.Missing(nil, p), access.Everything()), 200, errcode.Code{})
		}
		if e.rule.Whole {
			check("limited to nodes", id(access.Permissions, limitedTo(t, "edge-a")), 403, errcode.APINotForNodeTokens)
		} else {
			check("limited to nodes", id(access.Permissions, limitedTo(t, "edge-a")), 200, errcode.Code{})
		}
	}
	if len(r.denied) == 0 {
		t.Error("refusals leave no record")
	}
}

// expected is a table of who may ask each row, written by hand: a row that is
// not in it, or that the code answers in another way, fails.
func expected(t *testing.T, path string) map[string][]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 2 && f[0] != "#" {
			out[f[0]+" "+f[1]] = f[2:]
		}
	}
	return out
}

// One identity for each permission, with nothing else than what that one
// needs, asks every endpoint.
//
// Requirements: 008/FR-007, 008/FR-027
func TestEachPermissionAlone(t *testing.T) {
	want := expected(t, "testdata/access.txt")
	r := newRig(t)
	for _, e := range r.s.routes.table {
		e.serve = ok
		name := e.method + " " + e.path
		who, found := want[name]
		if !found {
			t.Errorf("%s is not in testdata/access.txt", name)
			continue
		}
		delete(want, name)
		ask := func(i *access.Identity) int {
			r.who = map[string]*access.Identity{"x": i}
			r.s.perIdentity, r.s.perAddress, r.s.failures = unlimited(), unlimited(), unlimited()
			return r.do(asked{method: e.method, path: regexp.MustCompile(`{[^}]*}`).ReplaceAllString(e.path, "x"), token: "x"}).Code
		}
		for _, kind := range []access.Kind{access.KindToken, access.KindUser} {
			for _, p := range access.Permissions {
				have := access.Missing(nil, p)
				may := slices.Contains(who, "public") || slices.Contains(who, "anyone") || slices.Contains(who, "person") && kind == access.KindUser ||
					slices.ContainsFunc(have, func(p access.Permission) bool { return slices.Contains(who, string(p)) })
				for _, limited := range []bool{false, true} {
					i := &access.Identity{Kind: kind, ID: "1", Permissions: have, Scope: access.Everything()}
					if limited {
						i.Scope = limitedTo(t, "edge-a")
					}
					status := http.StatusForbidden
					if may && !(limited && slices.Contains(who, "whole")) {
						status = http.StatusOK
					}
					if got := ask(i); got != status {
						t.Errorf("%s: a %s with %s, limited %t: %d, want %d", name, kind, p, limited, got, status)
					}
				}
			}
		}
	}
	for name := range want {
		t.Errorf("%s does not exist", name)
	}
}

// Every endpoint of the contracts of 006 and 007 exists with the access that
// it names, and so TestAuthorizationMatrix asks it.
//
// Requirements: 006/FR-037, 007/FR-027
func TestEndpointsAsInContract(t *testing.T) {
	asInContract(t, "006-quality-analytics", 17)
	asInContract(t, "007-leg-correlation", 8)
	asInContract(t, "009-alerts-integrations", 17)
}

func asInContract(t *testing.T, spec string, least int) {
	t.Helper()
	b, err := os.ReadFile("../../specs/" + spec + "/contracts/rest-api.md")
	if err != nil {
		t.Fatal(err)
	}
	text, _, _ := strings.Cut(string(b), "\n## ")
	have := map[string]access.Rule{}
	for _, e := range table(&Options{}) {
		have[e.method+" "+e.path] = e.rule
	}
	n := 0
	for l := range strings.Lines(text) {
		cells := strings.Split(l, "|")
		if len(cells) < 5 || !strings.Contains(cells[1], "`") || strings.Contains(cells[1], "Method") {
			continue
		}
		names := regexp.MustCompile("`([a-z.]+)`").FindAllStringSubmatch(cells[2], -1)
		for _, m := range regexp.MustCompile("`([A-Z]+ /[^`]+)`").FindAllStringSubmatch(cells[1], -1) {
			n++
			rule, ok := have[m[1]]
			if !ok {
				t.Errorf("%s does not exist", m[1])
				continue
			}
			if whole := strings.TrimSpace(cells[3]) == "no"; rule.Whole != whole {
				t.Errorf("%s: for the whole installation %t, want %t", m[1], rule.Whole, whole)
			}
			for _, p := range names {
				if p := access.Permission(p[1]); p != rule.Permission && !slices.Contains(rule.Or, p) {
					t.Errorf("%s: not with %s, but %+v", m[1], p, rule)
				}
			}
			if len(names) == 1 && len(rule.Or) > 0 {
				t.Errorf("%s: also with %s", m[1], rule.Or)
			}
		}
	}
	if n < least {
		t.Errorf("%s: only %d endpoints in the contract", spec, n)
	}
}

func unlimited() *rate {
	return newRate(clock.NewFake(t0), func() (float64, float64) { return 1e9, 1e9 })
}

// Requirements: 004/FR-026
func TestEndpointThatDeclaresNoAccess(t *testing.T) {
	good := get("/x/{id}", ok)
	for name, change := range map[string]func(*endpoint){
		"no permission":         func(e *endpoint) { e.rule = access.Rule{} },
		"unknown permission":    func(e *endpoint) { e.rule.Permission = "calls.all" },
		"public and permission": func(e *endpoint) { e.rule.Public = true },
		"method":                func(e *endpoint) { e.method = "PATCH" },
		"path":                  func(e *endpoint) { e.path = "/x//y" },
		"no code":               func(e *endpoint) { e.serve = nil },
		"no answer":             func(e *endpoint) { e.answer = nil },
		"parameter":             func(e *endpoint) { e.params = []param{{name: "limit"}} },
		"body of a read":        func(e *endpoint) { e.body = struct{}{} },
	} {
		e := good
		change(&e)
		if _, err := newRoutes([]endpoint{e}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	twice := good
	twice.path = "/x/{other}"
	if _, err := newRoutes([]endpoint{good, twice}); err == nil {
		t.Error("two endpoints for a path")
	}
	twice.method = http.MethodDelete
	if _, err := newRoutes([]endpoint{good, twice}); err != nil {
		t.Error(err)
	}
}
