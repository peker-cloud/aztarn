// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search/saved"
)

// withAccounts gives a rig a store of accounts, and "ann", who administers
// them.
func withAccounts(t *testing.T) (*rig, *accounts.Store, *auditDouble) {
	t.Helper()
	r, a := newRig(t), &auditDouble{}
	users := accounts.Open(accounts.Options{State: openState(t), Config: func() config.SignIn { return config.Defaults().SignIn }, Clock: r.clk, Metrics: r.reg})
	users.OnEnd(access.EndedSessions, func(string, access.TokenState) int { return 2 })
	tokens, err := access.OpenTokens(openState(t), func() int { return 200 }, r.clk, r.reg)
	if err != nil {
		t.Fatal(err)
	}
	tokens.Owners(users.Owner)
	r.tokens = tokens
	server := admin.New(admin.Deps{Audit: a, Accounts: users, APITokens: tokens, Clock: r.clk, Log: r.s.o.Log})
	r.rebuild(func(o *Options) { o.Accounts, o.Admin = users, server })
	r.s.perIdentity, r.s.perAddress = unlimited(), unlimited()
	r.who["ann"] = &access.Identity{Kind: access.KindUser, ID: "ann", Name: "ann", Permissions: access.Permissions, Scope: access.Everything()}
	r.who["bob"] = &access.Identity{Kind: access.KindUser, ID: "bob", Name: "bob", Permissions: []access.Permission{access.ViewCalls, access.ManageUsers}, Scope: access.Everything()}
	return r, users, a
}

func (r *rig) send(method, path, token, body string) asked {
	return asked{method: method, path: path, token: token, body: body}
}

// Requirements: 008/FR-006, 008/FR-008, 008/FR-012, 008/FR-019, 008/FR-027, 008/FR-029
func TestUserEndpoints(t *testing.T) {
	r, users, a := withAccounts(t)
	made := got[CreatedUser](r, r.send("POST", "/users", "ann", `{"name":"carl","display_name":"Carl","roles":["viewer"],"limits":{"nodes":["edge-a"]}}`), http.StatusCreated)
	if made.OneTimePassword == "" || made.User.Name != "carl" || *made.User.DisplayName != "Carl" || !made.User.SetupPending || made.User.State != "active" || made.User.Version != 1 ||
		!slices.Equal(made.User.Limits.Nodes, []string{"edge-a"}) || made.User.Limits.Tenants == nil || !made.PasswordUntil.Equal(r.clk.Now().Add(24*time.Hour)) {
		t.Errorf("%+v", made)
	}
	if x, err := users.SignIn(t.Context(), "carl", made.OneTimePassword); err != nil || x.Step != accounts.StepPassword {
		t.Errorf("%+v %v", x, err)
	}
	at := "/users/" + made.User.ID
	if l := answer[Users](r, asked{path: "/users", token: "ann"}).Users; len(l) != 1 || l[0].ID != made.User.ID {
		t.Errorf("%+v", l)
	}
	if u := answer[User](r, asked{path: at, token: "ann"}); u.Provider != nil || u.LastSignInAt != nil || u.Kind != "local" {
		t.Errorf("%+v", u)
	}
	change := func(version string, rest string) asked {
		return r.send("PUT", at, "ann", `{"name":"carl","roles":["viewer"],"version":`+version+rest+`}`)
	}
	r.failed(r.do(change("1", "")), http.StatusBadRequest, errcode.APIRequestInvalid) // without a state
	x := answer[ChangedUser](r, change("1", `,"state":"disabled"`))
	if x.User.State != "disabled" || x.User.Version != 2 || x.Ended.Sessions != 2 || len(x.User.Limits.Nodes) != 0 {
		t.Errorf("%+v", x)
	}
	r.failed(r.do(change("1", `,"state":"active"`)), http.StatusConflict, errcode.AccountChanged)
	answer[ChangedUser](r, change("2", `,"state":"active"`))
	r.failed(r.do(r.send("DELETE", at, "ann", "")), http.StatusConflict, errcode.DisableFirst)

	if p := answer[CreatedUser](r, r.send("POST", at+"/reset-password", "ann", "")); p.OneTimePassword == "" || p.OneTimePassword == made.OneTimePassword || p.Ended.Sessions != 2 {
		t.Errorf("%+v", p)
	}
	r.failed(r.do(r.send("POST", at+"/remove-second-factor", "ann", "")), http.StatusNotFound, errcode.APINotFound)
	answer[ChangedUser](r, r.send("POST", at+"/unlock", "ann", ""))
	answer[ChangedUser](r, r.send("POST", at+"/end-sessions", "ann", ""))

	// Nobody gives what they do not have, not even with a password.
	r.failed(r.do(r.send("POST", "/users", "bob", `{"name":"dan","roles":["operator"]}`)), http.StatusUnprocessableEntity, errcode.BeyondOwnRights)
	admins := got[CreatedUser](r, r.send("POST", "/users", "ann", `{"name":"root","roles":["admin"]}`), http.StatusCreated)
	r.failed(r.do(r.send("POST", "/users/"+admins.User.ID+"/reset-password", "bob", "")), http.StatusUnprocessableEntity, errcode.BeyondOwnRights)
	for body, code := range map[string]errcode.Code{
		`{"name":"CARL"}`: errcode.AccountNameInvalid, `{"name":"a b"}`: errcode.AccountNameInvalid,
		`{"name":"dan","roles":["admin"],"limits":{"nodes":["edge-a"]}}`: errcode.PermissionWithLimit,
	} {
		r.failed(r.do(r.send("POST", "/users", "ann", body)), http.StatusUnprocessableEntity, code)
	}
	for _, path := range []string{"/users/unknown", "/users/" + strings.Repeat("0", 16)} {
		r.failed(r.do(asked{path: path, token: "ann"}), http.StatusNotFound, errcode.APINotFound)
	}

	carl := &access.Identity{Kind: access.KindUser, ID: made.User.ID, Name: "carl", Permissions: []access.Permission{access.ViewCalls}, Scope: access.Everything(), Roles: []string{"viewer"}}
	r.who["carl"] = carl
	if _, err := r.s.o.Saved.Create(carl, saved.Values{Name: "ours", Range: query.RangeText{Last: "24h"}, Roles: []string{"viewer"}}); err != nil {
		t.Fatal(err)
	}
	answer[ChangedUser](r, change("4", `,"state":"disabled"`))
	if x := answer[ChangedUser](r, r.send("DELETE", at, "ann", "")); x.User.Name != "carl" || users.Exists(made.User.ID) || x.Ended.PassedOn != 1 {
		t.Errorf("%+v", x)
	}

	var actions []string
	b, _ := json.Marshal(a.records)
	for _, x := range a.records {
		if x.Actor.Kind != state.ActorUser || x.Actor.ID != "ann" {
			t.Errorf("who: %+v", x.Actor)
		}
		actions = append(actions, x.Action)
	}
	if want := []string{"user.create", "user.disable", "user.enable", "user.password", "user.sessions_end", "user.create", "user.disable", "user.delete"}; !slices.Equal(actions, want) {
		t.Errorf("%q", actions)
	}
	if bytes.Contains(b, []byte(made.OneTimePassword)) || strings.Contains(r.logged(), made.OneTimePassword) || !bytes.Contains(b, []byte("limits.nodes: unset -\\u003e edge-a")) {
		t.Errorf("%s", b)
	}

	// Without its record nothing changes.
	a.fail = errcode.New(errcode.CollectorAuditUnwritable, "disk full")
	n := users.Count()
	r.failed(r.do(r.send("POST", "/users", "ann", `{"name":"eve"}`)), http.StatusServiceUnavailable, errcode.CollectorAuditUnwritable)
	r.failed(r.do(r.send("POST", "/users/"+admins.User.ID+"/end-sessions", "ann", "")), http.StatusServiceUnavailable, errcode.CollectorAuditUnwritable)
	r.failed(r.do(r.send("PUT", "/sign-in/tokens", "ann", `{"state":"always"}`)), http.StatusServiceUnavailable, errcode.CollectorAuditUnwritable)
	if users.Count() != n || users.TokenSignIn() != accounts.UntilFirstAdmin {
		t.Error("something changed without its record")
	}
	a.fail = nil
	if x := answer[SignInTokens](r, r.send("PUT", "/sign-in/tokens", "ann", `{"state":"always"}`)); x.State != "always" || answer[SignInTokens](r, asked{path: "/sign-in/tokens", token: "ann"}) != x {
		t.Errorf("%+v", x)
	}
	r.failed(r.do(r.send("PUT", "/sign-in/tokens", "ann", `{"state":"never"}`)), http.StatusBadRequest, errcode.APIRequestInvalid)
}

// Requirements: 008/FR-002, 008/FR-007, 008/FR-008, 008/FR-027
func TestRoleEndpoints(t *testing.T) {
	r, _, a := withAccounts(t)
	l := answer[Roles](r, asked{path: "/roles", token: "ann"}).Roles
	if len(l) != 4 || !l[0].BuiltIn || l[3].ID != "admin" || !l[3].SecondFactor {
		t.Errorf("%+v", l)
	}
	made := got[Role](r, r.send("POST", "/roles", "ann", `{"name":"quality","permissions":["rules.manage","calls.view"]}`), http.StatusCreated)
	if made.ID == "" || made.BuiltIn || made.Version != 1 || len(made.Permissions) != 2 {
		t.Errorf("%+v", made)
	}
	for body, code := range map[string]errcode.Code{
		`{"name":"x","permissions":["rules.manage"]}`:            errcode.APIRequestInvalid,
		`{"name":"x","permissions":[]}`:                          errcode.APIRequestInvalid,
		`{"name":"x","permissions":["calls.all"]}`:               errcode.APIRequestInvalid,
		`{"name":"Quality","permissions":["calls.view"]}`:        errcode.APIRequestInvalid,
		`{"name":"x","permissions":["calls.view"],"built_in":1}`: errcode.APIRequestInvalid,
	} {
		r.failed(r.do(r.send("POST", "/roles", "ann", body)), http.StatusBadRequest, code)
	}
	r.failed(r.do(r.send("POST", "/roles", "bob", `{"name":"x","permissions":["calls.view","calls.view_raw"]}`)), http.StatusUnprocessableEntity, errcode.BeyondOwnRights)
	u := got[CreatedUser](r, r.send("POST", "/users", "ann", `{"name":"carl","roles":["`+made.ID+`"]}`), http.StatusCreated)
	at := "/roles/" + made.ID
	x := answer[ChangedRole](r, r.send("PUT", at, "ann", `{"name":"quality","permissions":["calls.view"],"second_factor":true,"version":1}`))
	if x.Role.Version != 2 || !x.Role.SecondFactor || x.Role.Users != 1 {
		t.Errorf("%+v", x)
	}
	r.failed(r.do(r.send("PUT", at, "ann", `{"name":"quality","permissions":["calls.view"],"version":1}`)), http.StatusConflict, errcode.AccountChanged)
	r.failed(r.do(r.send("PUT", "/roles/viewer", "ann", `{"name":"v","permissions":["calls.view"],"version":1}`)), http.StatusBadRequest, errcode.APIRequestInvalid)
	r.failed(r.do(r.send("DELETE", at, "ann", "")), http.StatusBadRequest, errcode.APIRequestInvalid) // carl has it
	r.failed(r.do(r.send("DELETE", "/roles/unknown", "ann", "")), http.StatusNotFound, errcode.APINotFound)
	answer[ChangedUser](r, r.send("PUT", "/users/"+u.User.ID, "ann", `{"name":"carl","state":"active","version":1}`))
	answer[Role](r, r.send("DELETE", at, "ann", ""))
	var actions []string
	for _, x := range a.records {
		actions = append(actions, x.Action)
	}
	if want := []string{"role.create", "user.create", "role.change", "user.change", "role.delete"}; !slices.Equal(actions, want) {
		t.Errorf("%q", actions)
	}
}

// Requirements: 008/FR-007, 008/FR-027
func TestMeEndpoints(t *testing.T) {
	r, users, _ := withAccounts(t)
	if m := answer[Me](r, asked{path: "/me", token: "calls"}); m.Kind != "token" || m.ID != "calls" || !slices.Equal(m.Limits.Nodes, []string{"edge-a"}) || len(m.Permissions) != 1 || m.Roles == nil {
		t.Errorf("%+v", m)
	}
	u, _, err := users.CreateUser(t.Context(), accounts.By{}, accounts.UserValues{Name: "carl", Roles: []string{"viewer"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.who["carl"], _ = users.Setup(u.ID)
	if m := answer[Me](r, asked{path: "/me", token: "carl"}); m.Kind != "user" || m.Name != "carl" || !slices.Equal(m.Roles, []string{"viewer"}) || m.ExpiresAt != nil {
		t.Errorf("%+v", m)
	}
	if l := answer[Sessions](r, asked{path: "/me/sessions", token: "carl"}); l.Sessions == nil {
		t.Errorf("%+v", l)
	}
	r.failed(r.do(asked{path: "/me/sessions", token: "all"}), http.StatusForbidden, errcode.NeedsPerson)
	r.failed(r.do(r.send("DELETE", "/me/sessions/0000", "carl", "")), http.StatusNotFound, errcode.APINotFound)
}
