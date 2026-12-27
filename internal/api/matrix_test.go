// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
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

// Requirements: 004/FR-012, 004/FR-026, 004/FR-030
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
		check("without permissions", id(nil, access.Everything()), 403, errcode.APIPermissionMissing)
		for _, p := range access.Missing(nil, e.rule.Permission) {
			rest := slices.DeleteFunc(slices.Clone(access.Permissions), func(x access.Permission) bool { return x == p || x == e.rule.Or })
			check("without "+string(p), id(rest, access.Everything()), 403, errcode.APIPermissionMissing)
		}
		check("allowed", id(access.Missing(nil, e.rule.Permission), access.Everything()), 200, errcode.Code{})
		if e.rule.Or != "" {
			check("allowed by the other permission", id(access.Missing(nil, e.rule.Or), access.Everything()), 200, errcode.Code{})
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
