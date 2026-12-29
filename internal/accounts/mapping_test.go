// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

func (r *rig) mapping(group string, l Limits, roles ...string) Mapping {
	r.t.Helper()
	m, err := r.CreateMapping(By{}, MappingValues{Provider: "corp", Group: group, Roles: roles, Limits: l}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

// enter is a sign-in of somebody of the provider, with what was recorded.
func (r *rig) enter(name string, groups ...string) (Signed, []string, error) {
	r.t.Helper()
	var said []string
	x, err := r.Enter(Proven{Provider: "corp", Subject: "id of " + name, Name: name, Groups: groups}, state.Actor{From: "192.0.2.1"}, func(c Change) Recorder {
		return func(x Changed) error {
			said = append(said, fmt.Sprintf("%t %s", c, x.After.Name))
			return nil
		}
	})
	return x, said, err
}

func (r *rig) let(name string, groups ...string) Entry {
	r.t.Helper()
	x, _, err := r.enter(name, groups...)
	if err != nil {
		r.t.Fatal(err)
	}
	u, err := r.User(x.User.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

// Requirements: 008/FR-003, 008/FR-019
func TestMappings(t *testing.T) {
	r := newRig(t)
	long, wide := strings.Repeat("g", maxGroup+1), make([]string, MaxLimits+1)
	for i := range wide {
		wide[i] = fmt.Sprint("tenant-", i)
	}
	for name, x := range map[string]struct {
		v    MappingValues
		code errcode.Code
	}{
		"no roles":            {MappingValues{"corp", "ops", nil, Limits{}}, errcode.APIRequestInvalid},
		"too many roles":      {MappingValues{"corp", "ops", make([]string, MaxRolesOf+1), Limits{}}, errcode.APIRequestInvalid},
		"an unknown role":     {MappingValues{"corp", "ops", []string{"nobody"}, Limits{}}, errcode.APIRequestInvalid},
		"no group":            {MappingValues{"corp", "", []string{RoleViewer}, Limits{}}, errcode.APIRequestInvalid},
		"a long group":        {MappingValues{"corp", long, []string{RoleViewer}, Limits{}}, errcode.APIRequestInvalid},
		"a group of 2 lines":  {MappingValues{"corp", "a\nb", []string{RoleViewer}, Limits{}}, errcode.APIRequestInvalid},
		"too many limits":     {MappingValues{"corp", "ops", []string{RoleViewer}, Limits{Tenants: wide}}, errcode.APIRequestInvalid},
		"all and a limit":     {MappingValues{"corp", "ops", []string{RoleAdmin}, Limits{Tenants: []string{"a"}}}, errcode.PermissionWithLimit},
		"more than they have": {MappingValues{"corp", "ops", []string{RoleAdmin}, Limits{}}, errcode.BeyondOwnRights},
	} {
		by := By{}
		if x.code == errcode.BeyondOwnRights {
			by.Who = &access.Identity{Permissions: []access.Permission{access.ViewCalls, access.ManageUsers}, Scope: access.Everything()}
		}
		_, err := r.CreateMapping(by, x.v, nil)
		is(t, name, err, x.code)
	}
	r.mapping("CN=Ops, DC=example", Limits{}, RoleOperator, RoleViewer, RoleOperator)
	_, err := r.CreateMapping(By{}, MappingValues{Provider: "corp", Group: "CN=Ops, DC=example", Roles: []string{RoleViewer}}, nil)
	is(t, "twice", err, errcode.APIRequestInvalid)
	r.open()
	l := r.Mappings()
	if len(l) != 1 || !slices.Equal(l[0].Roles, []string{RoleOperator, RoleViewer}) || l[0].Version != 1 {
		t.Fatalf("%+v", l)
	}
	_, _, err = r.ChangeMapping(By{}, l[0].ID, 7, MappingValues{Roles: []string{RoleViewer}}, nil)
	is(t, "an old version", err, errcode.AccountChanged)
	_, _, err = r.ChangeMapping(By{}, "0000000000000000", 1, MappingValues{Roles: []string{RoleViewer}}, nil)
	is(t, "an unknown one", err, errcode.APINotFound)
	is(t, "a role in use", r.DeleteRole(RoleOperator, nil), errcode.APIRequestInvalid)
	refuse := errors.New("no record")
	if _, err := r.DeleteMapping(l[0].ID, func(c ChangedMapping) error { return refuse }); !errors.Is(err, refuse) || len(r.Mappings()) != 1 {
		t.Errorf("without its record: %v", err)
	}
}

// Requirements: 008/FR-003, 008/FR-017, 008/FR-019
func TestPeopleOfAProvider(t *testing.T) {
	r := newRig(t)
	local := r.person("maria", RoleViewer)
	if _, said, err := r.enter("maria", "ops"); !errcode.Is(err, errcode.NoMappedGroup) || len(said) != 0 || r.Count() != 1 {
		t.Errorf("without a mapping: %v %q, %d accounts", err, said, r.Count())
	}
	r.mapping("ops", Limits{Trunks: []string{"carrier-1"}}, RoleViewer)
	r.mapping("night", Limits{Tenants: []string{"customer-a"}, Trunks: []string{"carrier-2"}}, RoleOperator)
	r.mapping("all", Limits{}, RoleViewer)
	r.mapping("bosses", Limits{}, RoleAdmin)
	if _, err := r.CreateMapping(By{}, MappingValues{Provider: "other", Group: "ops", Roles: []string{RoleAdmin}}, nil); err != nil {
		t.Fatal(err)
	}

	x, said, err := r.enter("maria", "ops", "nothing", "OPS")
	if err != nil || !slices.Equal(said, []string{"true maria"}) || x.Step != "" {
		t.Fatalf("%v %q %+v", err, said, x)
	}
	m, _ := r.User(x.User.ID)
	if m.ID == local.ID || m.Kind != Provider || m.CreatedBy.ID != m.ID || !slices.Equal(m.Roles, []string{RoleViewer}) || !m.Limits.equal(&Limits{Trunks: []string{"carrier-1"}}) {
		t.Errorf("%+v", m)
	}
	if u, _ := r.Named("maria"); u.ID != local.ID {
		t.Error("the name leads to that of the provider")
	}
	if _, err := r.SignIn(t.Context(), "maria", ""); !errcode.Is(err, errcode.AccountRefused) {
		t.Errorf("without a password: %v", err)
	}
	if _, said, err := r.enter("maria", "ops"); err != nil || len(said) != 0 || r.Count() != 2 {
		t.Errorf("again: %v %q, %d accounts", err, said, r.Count())
	}

	// Several add up; one without limits is enough to have none.
	m = r.let("maria", "ops", "night")
	if !slices.Equal(m.Roles, []string{RoleOperator, RoleViewer}) || !m.Limits.equal(&Limits{Tenants: []string{"customer-a"}, Trunks: []string{"carrier-1", "carrier-2"}}) {
		t.Errorf("two: %+v", m)
	}
	if m = r.let("maria", "ops", "night", "all"); !m.Limits.None() || len(m.Roles) != 2 {
		t.Errorf("three: %+v", m)
	}

	// Only the groups change what they have.
	_, _, err = r.ChangeUser(By{}, m.ID, m.Version, UserValues{Name: m.Name, Roles: []string{RoleAdmin}}, Active, nil)
	is(t, "roles by hand", err, errcode.FromProvider)

	// An administrator by group is not the last local one.
	if boss := r.let("boss", "bosses"); !slices.Contains(boss.Permissions, access.ManageUsers) || r.now.Load().admins != 0 {
		t.Error("an administrator of a provider counts as a local one")
	}

	// Another person with the same name is another account, whatever they are
	// called; and the name of an account follows the provider.
	if _, err := r.Enter(Proven{Provider: "corp", Subject: "another", Name: "maria", Groups: []string{"ops"}}, state.Actor{}, func(Change) Recorder { return nil }); err != nil {
		t.Error(err)
	}
	y, err := r.Enter(Proven{Provider: "corp", Subject: "another", Name: " María Pérez <x> ", Display: "María\x00 Pérez", Groups: []string{"ops"}}, state.Actor{}, func(Change) Recorder { return nil })
	if err != nil || y.User.Name != "María-Pérez--x-" || y.User.DisplayName != "María Pérez" {
		t.Errorf("%+v %v", y.User, err)
	}
	for _, n := range []string{"", "***", "\xff"} {
		if got := named(n, "a:b"); got != "a-b" {
			t.Errorf("%q: %q", n, got)
		}
	}
	if _, err := r.Enter(Proven{Provider: "corp", Subject: "", Groups: []string{"ops"}}, state.Actor{}, nil); !errcode.Is(err, errcode.ProviderFailed) {
		t.Errorf("without an identifier: %v", err)
	}
	if u, _ := r.User(m.ID); u.Kind == Provider {
		if _, _, err := r.SetState(By{}, m.ID, Disabled, nil); err != nil {
			t.Fatal(err)
		}
		if x, _, err := r.enter("maria", "ops"); !errcode.Is(err, errcode.AccountRefused) || x.User.ID != m.ID {
			t.Errorf("disabled: %v", err)
		}
	}
}

// Requirements: 008/FR-011, 008/FR-017, 008/FR-019
func TestWithdrawnByTheProvider(t *testing.T) {
	r := newRig(t)
	r.o.MaxUnchecked = func() time.Duration { return 30 * 24 * time.Hour }
	ops, night := r.mapping("ops", Limits{}, RoleOperator), r.mapping("night", Limits{}, RoleViewer)
	m := r.let("maria", "ops", "night")
	stopped := func(what, why string) {
		t.Helper()
		o := r.Owner(m.ID)
		if _, in := r.Identity(m.ID); o.Stopped != why || (o.Who == nil) != (why != "") || in != (why == "" || why == access.OwnerUnconfirmed) {
			t.Errorf("%s: %q %v, signed in: %t", what, o.Stopped, o.Who, in)
		}
	}
	confirm := func(groups []string) (records int) {
		t.Helper()
		if _, err := r.Confirm([]Checked{{m.ID, groups}, {"0000000000000000", groups}}, func(Changed) error { records++; return nil }); err != nil {
			t.Fatal(err)
		}
		return records
	}
	stopped("signed in", "")

	// Tokens stop when nothing confirms the groups for 30 days.
	r.clk.Advance(29 * 24 * time.Hour)
	stopped("29 days", "")
	r.clk.Advance(24 * time.Hour)
	stopped("30 days", access.OwnerUnconfirmed)
	if n := confirm([]string{"ops", "night"}); n != 0 {
		t.Errorf("%d records without a change", n)
	}
	stopped("confirmed", "")
	r.ended("confirmed")

	// A role that the groups do not give any more.
	if n := confirm([]string{"night"}); n != 1 {
		t.Errorf("%d records", n)
	}
	r.ended("a role less", "maria deep_searches permissions_changed")
	confirm([]string{"ops", "night"})
	r.ends = nil

	// A change or the end of a mapping is for now, not for the next check.
	if _, ended, err := r.ChangeMapping(By{}, ops.ID, ops.Version, MappingValues{Roles: []string{RoleViewer}, Limits: Limits{}}, nil); err != nil || ended[access.EndedDeepSearches] != 1 {
		t.Errorf("%v %v", ended, err)
	}
	r.ended("another role", "maria deep_searches permissions_changed")
	if _, err := r.DeleteMapping(ops.ID, nil); err != nil {
		t.Fatal(err)
	}
	stopped("one mapping is left", "")
	r.ended("one mapping is left")
	all := func(why access.TokenState) (out []string) {
		for _, kind := range []string{access.EndedStreams, access.EndedDeepSearches, access.EndedSessions, access.EndedSaved} {
			out = append(out, "maria "+kind+" "+string(why))
		}
		return out
	}
	if _, err := r.DeleteMapping(night.ID, nil); err != nil {
		t.Fatal(err)
	}
	stopped("no mapping", access.OwnerWithdrawn)
	r.ended("no mapping", all(access.UserWithdrawn)...)
	r.open()
	r.o.MaxUnchecked = func() time.Duration { return 30 * 24 * time.Hour }
	stopped("after a restart", access.OwnerWithdrawn)
	if n := confirm([]string{"ops"}); n != 0 || !r.withdrawn(m.ID) {
		t.Error("a check brings back what only a sign-in does")
	}

	// A sign-in brings it back, and another check takes it.
	r.mapping("ops", Limits{}, RoleViewer)
	if again := r.let("maria", "ops"); again.ID != m.ID {
		t.Error("another account")
	}
	stopped("back", "")
	r.ends = nil
	if n := confirm(nil); n != 1 {
		t.Errorf("%d records", n)
	}
	stopped("not in the directory", access.OwnerWithdrawn)
	r.ended("not in the directory", all(access.UserWithdrawn)...)
	r.let("maria", "ops")
	r.ends = nil
	if _, said, err := r.enter("maria"); !errcode.Is(err, errcode.NoMappedGroup) || !slices.Equal(said, []string{"false maria"}) {
		t.Errorf("a sign-in without groups: %v %q", err, said)
	}
	r.ended("a sign-in without groups", all(access.UserWithdrawn)...)
	if len(r.OfProvider("corp")) != 0 {
		t.Error("it is still looked at")
	}
}

func (r *rig) withdrawn(id string) bool { u, _ := r.User(id); return u.Withdrawn() }
