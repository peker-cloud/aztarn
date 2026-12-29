// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// member gives a person an account that is ready, with a role of these
// permissions, and lets them ask as "name".
func member(t *testing.T, r *rig, users *accounts.Store, name string, l access.Limits, permissions ...access.Permission) string {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"name": "role of " + name, "permissions": permissions})
	role := got[Role](r, r.send("POST", "/roles", "ann", string(b)), http.StatusCreated)
	b, _ = json.Marshal(map[string]any{"name": name, "roles": []string{role.ID}, "limits": map[string]any{"tenants": l.Tenants, "trunks": l.Trunks, "nodes": l.Nodes}})
	made := got[CreatedUser](r, r.send("POST", "/users", "ann", string(b)), http.StatusCreated)
	if err := users.ChoosePassword(t.Context(), made.User.ID, "a long enough phrase of "+name, nil); err != nil {
		t.Fatal(err)
	}
	r.refresh(name, made.User.ID, users)
	return made.User.ID
}

// refresh is what the sessions of a person do at each request.
func (r *rig) refresh(name, id string, users *accounts.Store) {
	who, ok := users.Identity(id)
	if !ok {
		delete(r.who, name)
		return
	}
	r.who[name] = who
}

// through lets a token ask as itself.
func (r *rig) through(name, id string) {
	r.t.Helper()
	who, ok := r.tokens.Identity(id)
	if !ok {
		delete(r.who, name)
		return
	}
	r.who[name] = who
}

// Requirements: 008/FR-011, 008/FR-012, 008/FR-019, 008/FR-027
func TestOwnTokens(t *testing.T) {
	r, users, a := withAccounts(t)
	id := member(t, r, users, "maria", access.Limits{Trunks: []string{"carrier-1"}}, access.ViewCalls, access.ViewRaw)
	a.records = nil
	made := got[CreatedToken](r, r.send("POST", "/me/tokens", "maria", `{"name":"report","permissions":["calls.view"],"ttl":"30d"}`), http.StatusCreated)
	x := made.APIToken
	if !strings.HasPrefix(made.Token, "aztapi_"+x.ID) || x.Owner == nil || x.Owner.ID != id || *x.Owner.Name != "maria" || x.State != "valid" || x.CreatedBy != "maria" || !x.ExpiresAt.Equal(r.clk.Now().Truncate(time.Second).Add(30*24*time.Hour)) ||
		x.Effective == nil || !slices.Equal(x.Effective.Permissions, []access.Permission{access.ViewCalls}) || len(x.Effective.Limits) != 1 || !slices.Equal(x.Effective.Limits[0].Trunks, []string{"carrier-1"}) || x.Stopped != nil || x.StopsAt != nil {
		t.Errorf("%+v %+v", x, x.Effective)
	}
	for body, code := range map[string]errcode.Code{
		`{"name":"a","permissions":["calls.view","rules.manage"]}`:                      errcode.BeyondOwnRights,
		`{"name":"b","limits":{"trunks":["carrier-2"]}}`:                                errcode.BeyondOwnRights,
		`{"name":"c","limits":{"tenants":["customer-b"],"trunks":["carrier-1"]}}`:       errcode.BeyondOwnRights,
		`{"name":"d","permissions":["nodes.manage"],"limits":{"trunks":["carrier-1"]}}`: errcode.BeyondOwnRights,
	} {
		r.failed(r.do(r.send("POST", "/me/tokens", "maria", body)), http.StatusUnprocessableEntity, code)
	}
	for _, body := range []string{`{"name":""}`, `{"name":"report"}`, `{"name":"x","ttl":"5m"}`, `{"name":"x","ttl":"soon"}`, `{"name":"x","permissions":["calls.view_raw"]}`, `{"name":"x","owner":"` + id + `"}`} {
		r.failed(r.do(r.send("POST", "/me/tokens", "maria", body)), http.StatusBadRequest, errcode.APIRequestInvalid)
	}

	// Somebody else does not see it, and the token itself only reads.
	member(t, r, users, "pedro", access.Limits{}, access.ViewCalls)
	at := "/me/tokens/" + x.ID
	if l := answer[APITokens](r, asked{path: "/me/tokens", token: "pedro"}).Tokens; len(l) != 0 {
		t.Errorf("%+v", l)
	}
	r.failed(r.do(r.send("POST", at+"/renew", "pedro", `{}`)), http.StatusNotFound, errcode.APINotFound)
	r.failed(r.do(r.send("DELETE", at, "pedro", "")), http.StatusNotFound, errcode.APINotFound)
	r.through("script", x.ID)
	if l := answer[APITokens](r, asked{path: "/me/tokens", token: "script"}).Tokens; len(l) != 1 || l[0].ID != x.ID {
		t.Errorf("%+v", l)
	}
	me := answer[Me](r, asked{path: "/me", token: "script"})
	if me.Kind != "token" || me.Owner == nil || *me.Owner.Name != "maria" || len(me.Limits.Trunks) != 0 || len(me.Effective.Limits) != 1 {
		t.Errorf("%+v", me)
	}
	r.failed(r.do(r.send("POST", "/me/tokens", "script", `{"name":"another"}`)), http.StatusForbidden, errcode.NeedsPerson)
	r.failed(r.do(r.send("POST", at+"/renew", "script", `{}`)), http.StatusForbidden, errcode.NeedsPerson)
	r.failed(r.do(r.send("DELETE", at, "script", "")), http.StatusForbidden, errcode.NeedsPerson)

	renewed := answer[CreatedToken](r, r.send("POST", at+"/renew", "maria", `{}`))
	if renewed.Token == made.Token || renewed.APIToken.ID != x.ID || renewed.APIToken.RenewedAt == nil {
		t.Errorf("%+v", renewed)
	}
	if d := answer[ChangedToken](r, r.send("DELETE", at, "maria", "")); d.APIToken.State != "revoked" || d.APIToken.Effective != nil {
		t.Errorf("%+v", d)
	}
	r.failed(r.do(r.send("POST", at+"/renew", "maria", `{}`)), http.StatusConflict, errcode.APITokenNoRenewal)

	var actions []string
	for _, rec := range a.records {
		if rec.Actor.ID == id {
			actions = append(actions, rec.Action)
			if rec.Target != x.ID || rec.APIToken.Owner != id {
				t.Errorf("%+v", rec)
			}
		}
	}
	if !slices.Equal(actions, []string{"api_token.create", "api_token.renew", "api_token.revoke"}) {
		t.Errorf("%q", actions)
	}
	if b, _ := json.Marshal(a.records); strings.Contains(string(b), made.Token[24:]) || strings.Contains(r.logged(), made.Token[24:]) {
		t.Error("a secret is in the records")
	}
}

// Requirements: 008/FR-011, 008/FR-012, 008/FR-019, 008/FR-022, 008/FR-024, 008/FR-029
func TestTokensOfEverybody(t *testing.T) {
	r, users, a := withAccounts(t)
	id := member(t, r, users, "maria", access.Limits{}, access.ViewCalls, access.ViewRaw)
	program := got[CreatedToken](r, r.send("POST", "/tokens", "ann", `{"name":"wall","permissions":["calls.view","nodes.manage"]}`), http.StatusCreated).APIToken
	if program.Owner != nil || len(program.Effective.Permissions) != 2 || len(program.Effective.Limits) != 0 {
		t.Errorf("%+v", program)
	}
	at := "/tokens/" + program.ID
	r.failed(r.do(r.send("POST", "/tokens", "ann", `{"name":"x","permissions":["nodes.manage"],"limits":{"nodes":["edge-a"]}}`)), http.StatusUnprocessableEntity, errcode.PermissionWithLimit)
	r.failed(r.do(r.send("POST", "/tokens", "ann", `{"name":"x","owner":"0000000000000000"}`)), http.StatusNotFound, errcode.AccountUnknown)
	// bob manages users and does not have more than calls.view.
	for _, x := range []asked{
		r.send("POST", "/tokens", "bob", `{"name":"x","permissions":["nodes.manage"]}`), r.send("POST", at+"/renew", "bob", `{}`), r.send("PUT", at+"/owner", "bob", `{"user":"`+id+`"}`),
	} {
		r.failed(r.do(x), http.StatusUnprocessableEntity, errcode.BeyondOwnRights)
	}

	n := len(a.records)
	x := answer[ChangedToken](r, r.send("PUT", at+"/owner", "ann", `{"user":"`+id+`"}`)).APIToken
	if *x.Owner.Name != "maria" || !slices.Equal(x.Effective.Permissions, []access.Permission{access.ViewCalls}) || len(x.Permissions) != 2 {
		t.Errorf("%+v", x)
	}
	if rec := a.records[n]; len(a.records) != n+1 || rec.Action != "api_token.owner" || !slices.Equal(rec.Changes, []string{"owner: - -> maria (" + id + ")"}) {
		t.Errorf("%+v", a.records[n:])
	}

	// With the right to manage users, a token still gets nothing for its
	// own owner.
	admin := member(t, r, users, "root", access.Limits{}, access.Permissions...)
	own := got[CreatedToken](r, r.send("POST", "/tokens", "ann", `{"name":"provisioning","permissions":["calls.view","users.manage"],"owner":"`+admin+`"}`), http.StatusCreated).APIToken
	r.through("provisioning", own.ID)
	for _, x := range []asked{
		r.send("POST", "/tokens", "provisioning", `{"name":"another","owner":"`+admin+`"}`), r.send("POST", "/tokens/"+own.ID+"/renew", "provisioning", `{}`),
		r.send("PUT", "/tokens/"+own.ID+"/owner", "provisioning", `{"user":null}`), r.send("PUT", at+"/owner", "provisioning", `{"user":"`+admin+`"}`),
	} {
		if e := r.failed(r.do(x), http.StatusForbidden, errcode.NeedsPerson); e.Code == "" {
			t.Error(x)
		}
	}
	n = len(a.records)
	got[CreatedToken](r, r.send("POST", "/tokens", "provisioning", `{"name":"another"}`), http.StatusCreated)
	if w := a.records[n].Actor; w.Kind != state.ActorUser || w.ID != admin || w.User != "root" || w.Token != own.ID {
		t.Errorf("who acted: %+v", w)
	}

	// Who is disabled stops their tokens; deleting revokes them.
	if _, _, err := users.SetState(accounts.By{}, id, accounts.Disabled, nil); err != nil {
		t.Fatal(err)
	}
	l := answer[APITokens](r, asked{path: "/tokens", token: "ann"}).Tokens
	if i := slices.IndexFunc(l, func(x APIToken) bool { return x.ID == program.ID }); l[i].State != "valid" || l[i].Stopped == nil || *l[i].Stopped != access.OwnerDisabled || l[i].Effective != nil {
		t.Errorf("%+v", l[i])
	}
	if x := answer[ChangedUser](r, r.send("DELETE", "/users/"+id, "ann", "")); x.Ended.Tokens != 1 {
		t.Errorf("%+v", x)
	}
	l = answer[APITokens](r, asked{path: "/tokens", token: "ann"}).Tokens
	if i := slices.IndexFunc(l, func(x APIToken) bool { return x.ID == program.ID }); l[i].State != "revoked" || l[i].Owner.Name != nil {
		t.Errorf("%+v", l[i])
	}
	if rec := a.records[len(a.records)-1]; rec.Action != "api_token.revoke" || rec.Actor.ID != "ann" {
		t.Errorf("%+v", rec)
	}
	r.failed(r.do(r.send("DELETE", "/tokens/0000000000000000", "ann", "")), http.StatusNotFound, errcode.APINotFound)

	a.fail = errcode.New(errcode.CollectorAuditUnwritable, "disk full")
	r.failed(r.do(r.send("DELETE", "/tokens/"+own.ID, "ann", "")), http.StatusServiceUnavailable, errcode.CollectorAuditUnwritable)
	if _, ok := r.tokens.Identity(own.ID); !ok {
		t.Error("revoked without its record")
	}
}

// The records of what a token does name its owner, and the token.
//
// Requirements: 008/FR-012
func TestWhoActsThroughAToken(t *testing.T) {
	who := accesslog.WhoIs(&access.Identity{Kind: access.KindToken, ID: "t1", Name: "report", Owner: &access.Person{ID: "u1", Name: "maria"}})
	if *who != (accesslog.Who{Kind: access.KindUser, ID: "u1", Name: "maria", Token: "t1"}) {
		t.Errorf("%+v", who)
	}
	if who := accesslog.WhoIs(&access.Identity{Kind: access.KindToken, ID: "t1", Name: "report"}); *who != (accesslog.Who{Kind: access.KindToken, ID: "t1", Name: "report"}) {
		t.Errorf("%+v", who)
	}
}
