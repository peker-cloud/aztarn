// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/sso"
)

// providers are those of a configuration, without a network.
type providers struct{ people map[string][]string }

func (p *providers) Providers() []Provider {
	return []Provider{{Name: "corp", Label: "Example ID", Kind: ProviderOIDC, State: ProviderUnknown}, {Name: "directory", Label: "Example directory", Kind: ProviderLDAP, State: ProviderSilent, Error: new("it does not answer")}}
}

func (p *providers) Begin(context.Context, string, sso.Begun) (address, state string, err error) {
	return "", "", errors.New("not here")
}

func (p *providers) Finish(context.Context, string, string, url.Values) (sso.Back, error) {
	return sso.Back{}, errors.New("not here")
}

func (p *providers) SignIn(context.Context, string, string, string) (sso.Person, error) {
	return sso.Person{}, sso.ErrRefused
}

func (p *providers) Look(_ context.Context, _, name string) (sso.Person, error) {
	groups, ok := p.people[name]
	if !ok {
		return sso.Person{}, sso.ErrRefused
	}
	return sso.Person{Subject: name, Name: name, Groups: groups}, nil
}

func (p *providers) Test(_ context.Context, name string) error {
	if name == "directory" {
		return errors.New("it does not answer")
	}
	return nil
}

func (p *providers) Until() time.Time                                   { return time.Time{} }
func (p *providers) Began(session.Session, string, string, sso.Refresh) {}

// Requirements: 008/FR-017, 008/FR-018, 008/FR-019, 008/FR-027
func TestMappingEndpoints(t *testing.T) {
	r, users, a := withAccounts(t)
	r.rebuild(func(o *Options) { o.SSO = &providers{people: map[string][]string{"carla": {"ops", "sales"}}} })
	r.s.perIdentity, r.s.perAddress = unlimited(), unlimited()
	if l := answer[Providers](r, asked{path: "/sso/providers", token: "ann"}).Providers; len(l) != 2 || l[1].Error == nil {
		t.Errorf("%+v", l)
	}
	if l := answer[Mappings](r, asked{path: "/sso/mappings", token: "ann"}).Mappings; l == nil || len(l) != 0 {
		t.Errorf("%+v", l)
	}
	m := got[Mapping](r, r.send("POST", "/sso/mappings", "ann", `{"provider":"directory","group":"ops","roles":["viewer"],"limits":{"trunks":["carrier-1"]}}`), http.StatusCreated)
	if m.Group != "ops" || m.Version != 1 || !slices.Equal(m.Limits.Trunks, []string{"carrier-1"}) || m.Limits.Nodes == nil {
		t.Errorf("%+v", m)
	}
	for body, code := range map[string]errcode.Code{
		`{"provider":"other","group":"x","roles":["viewer"]}`:       errcode.APIRequestInvalid,
		`{"provider":"directory","group":"","roles":["viewer"]}`:    errcode.APIRequestInvalid,
		`{"provider":"directory","group":"x","roles":[]}`:           errcode.APIRequestInvalid,
		`{"provider":"directory","group":"x","roles":["nothing"]}`:  errcode.APIRequestInvalid,
		`{"provider":"directory","group":"ops","roles":["viewer"]}`: errcode.APIRequestInvalid,
	} {
		w := r.do(r.send("POST", "/sso/mappings", "ann", body))
		if w.Code < 400 {
			t.Errorf("%s: %d", body, w.Code)
			continue
		}
		r.failed(w, w.Code, code)
	}
	// Nobody gives through a group what they do not have.
	r.failed(r.do(r.send("POST", "/sso/mappings", "bob", `{"provider":"directory","group":"bosses","roles":["admin"]}`)), http.StatusUnprocessableEntity, errcode.BeyondOwnRights)

	at := "/sso/mappings/" + m.ID
	x := got[ChangedMapping](r, r.send("PUT", at, "ann", `{"roles":["operator"],"limits":{},"version":1}`), http.StatusOK)
	if x.Mapping.Version != 2 || !slices.Equal(x.Mapping.Roles, []string{accounts.RoleOperator}) {
		t.Errorf("%+v", x)
	}
	r.failed(r.do(r.send("PUT", at, "ann", `{"roles":["viewer"],"limits":{},"version":1}`)), http.StatusConflict, errcode.AccountChanged)

	// What somebody would get creates nothing, and is in the access record.
	test := got[ProviderTest](r, r.send("POST", "/sso/providers/directory/test", "ann", `{"name":"carla"}`), http.StatusOK)
	if !test.Answers || test.Person == nil || !*test.Found || !slices.Equal(test.Person.Roles, []string{accounts.RoleOperator}) || !slices.Equal(test.Person.Groups, []string{"ops", "sales"}) {
		t.Errorf("%+v", test)
	}
	if test := got[ProviderTest](r, r.send("POST", "/sso/providers/directory/test", "ann", `{"name":"dan"}`), http.StatusOK); *test.Found || !test.Answers || test.Person != nil {
		t.Errorf("%+v", test)
	}
	seen := 0
	for _, x := range r.recorded() {
		if x.Action == accesslog.SSOTest {
			seen++
		}
	}
	if seen != 2 || len(users.Users()) != 0 {
		t.Errorf("%d records, %d accounts", seen, len(users.Users()))
	}
	if test := got[ProviderTest](r, r.send("POST", "/sso/providers/directory/test", "ann", `{}`), http.StatusOK); test.Answers || test.Error == nil || test.Found != nil {
		t.Errorf("%+v", test)
	}
	if test := got[ProviderTest](r, r.send("POST", "/sso/providers/corp/test", "ann", `{}`), http.StatusOK); !test.Answers {
		t.Errorf("%+v", test)
	}
	r.failed(r.do(r.send("POST", "/sso/providers/corp/test", "ann", `{"name":"carla"}`)), http.StatusBadRequest, errcode.APIRequestInvalid)
	r.failed(r.do(r.send("POST", "/sso/providers/other/test", "ann", `{}`)), http.StatusNotFound, errcode.APINotFound)

	got[ChangedMapping](r, r.send("DELETE", at, "ann", ""), http.StatusOK)
	r.failed(r.do(r.send("DELETE", at, "ann", "")), http.StatusNotFound, errcode.APINotFound)
	if n := len(a.records); n != 3 {
		t.Errorf("%d records of the changes", n)
	}
}
