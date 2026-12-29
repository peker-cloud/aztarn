// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

func okRole(ChangedRole) error { return nil }

// Requirements: 008/FR-007, 008/FR-008, 009/FR-023
func TestBuiltInRoles(t *testing.T) {
	r := newRig(t)
	have := func(id string, want ...access.Permission) {
		t.Helper()
		x, err := r.Role(id)
		if err != nil || !x.BuiltIn || !slices.Equal(x.Permissions, access.Ordered(want)) || x.SecondFactor != (id == RoleAdmin) {
			t.Errorf("%s: %+v %v", id, x, err)
		}
	}
	have(RoleViewer, access.ViewCalls)
	have(RoleOperator, access.ViewCalls, access.ViewRaw, access.DeepSearch, access.Acknowledge, access.SilenceAlerts)
	have(RoleListener, access.ViewCalls, access.ViewRaw, access.DeepSearch, access.Acknowledge, access.SilenceAlerts, access.ListenAudio)
	have(RoleAdmin, access.Permissions...)
	for _, b := range BuiltIn {
		_, _, err := r.ChangeRole(By{}, b.ID, 1, RoleValues{Name: "x", Permissions: b.Permissions}, okRole)
		if err == nil || r.DeleteRole(b.ID, okRole) == nil {
			t.Errorf("%s was changed", b.ID)
		}
		clone, err := r.CreateRole(By{}, RoleValues{Name: b.Name + " 2", Permissions: b.Permissions, SecondFactor: b.SecondFactor}, okRole)
		if err != nil || !slices.Equal(clone.Permissions, b.Permissions) || clone.BuiltIn {
			t.Errorf("clone of %s: %+v %v", b.ID, clone, err)
		}
		if _, err := r.CreateRole(By{}, RoleValues{Name: strings.ToUpper(b.Name), Permissions: b.Permissions}, okRole); err == nil {
			t.Errorf("another role is named %s", b.Name)
		}
	}
}

// Requirements: 008/FR-007
func TestPermissionWithoutWhatItNeeds(t *testing.T) {
	r := newRig(t)
	for _, p := range access.Permissions {
		need := access.Missing(nil, p)
		_, err := r.CreateRole(By{}, RoleValues{Name: "only " + string(p), Permissions: []access.Permission{p}}, okRole)
		if (err == nil) != (len(need) == 1) {
			t.Errorf("%s alone: %v", p, err)
		}
		if err != nil && !strings.Contains(err.Error(), string(need[0])) {
			t.Errorf("%s: the message does not name %s: %v", p, need[0], err)
		}
		if _, err := r.CreateRole(By{}, RoleValues{Name: "whole " + string(p), Permissions: need}, okRole); err != nil {
			t.Errorf("%s with what it needs: %v", p, err)
		}
	}
	for _, set := range [][]access.Permission{nil, {"calls.listen"}} {
		if _, err := r.CreateRole(By{}, RoleValues{Name: "x", Permissions: set}, okRole); err == nil {
			t.Errorf("%v was accepted", set)
		}
	}
}

// The last administrator that is ready cannot be lost, by any way. Only the
// command of the server can.
//
// Requirements: 008/FR-019
func TestLastAdministrator(t *testing.T) {
	r := newRig(t)
	plain, err := r.CreateRole(By{}, RoleValues{Name: "keys", Permissions: []access.Permission{access.ManageUsers}}, okRole)
	if err != nil {
		t.Fatal(err)
	}
	ann := r.person("ann", plain.ID)
	unfinished := r.person("carl", RoleAdmin) // without the second factor
	r.addProvider("remote")
	by := By{Who: &access.Identity{Kind: access.KindUser, ID: "x", Permissions: access.Permissions, Scope: access.Everything()}}
	refused := func(name string, err error) {
		t.Helper()
		is(t, name, err, errcode.LastAdministrator)
		if r.now.Load().admins != 1 {
			t.Fatalf("%s: %d are left", name, r.now.Load().admins)
		}
	}
	change := func(u Entry, v UserValues, to State) error {
		_, _, err := r.ChangeUser(by, u.ID, 0, v, to, nil)
		return err
	}
	refused("disable", change(ann, UserValues{Name: "ann", Roles: ann.Roles}, Disabled))
	refused("role removed", change(ann, UserValues{Name: "ann"}, Active))
	refused("a role that needs a second factor", change(ann, UserValues{Name: "ann", Roles: []string{RoleAdmin}}, Active))
	is(t, "limit", change(ann, UserValues{Name: "ann", Roles: ann.Roles, Limits: Limits{Nodes: []string{"edge-1"}}}, Active), errcode.PermissionWithLimit)
	_, _, err = r.ChangeRole(by, plain.ID, 1, RoleValues{Name: "keys", Permissions: []access.Permission{access.ViewCalls}}, okRole)
	refused("role changed", err)
	_, _, err = r.ChangeRole(by, plain.ID, 1, RoleValues{Name: "keys", Permissions: plain.Permissions, SecondFactor: true}, okRole)
	refused("role that requires a second factor", err)
	_, _, err = r.ResetPassword(t.Context(), by, ann.ID, nil)
	refused("new password", err)
	_, err = r.DeleteUser(ann.ID, nil)
	is(t, "delete", err, errcode.DisableFirst)

	// With another one that is ready, all of it is possible.
	r.enrol(unfinished.ID)
	if err := change(ann, UserValues{Name: "ann", Roles: ann.Roles}, Disabled); err != nil {
		t.Error(err)
	}
	_, err = r.RemoveFactor(by, unfinished.ID, nil)
	refused("second factor", err)

	password, _, err := r.Recover(t.Context(), "CARL", nil)
	if err != nil {
		t.Fatal(err)
	}
	u := r.read(unfinished.ID)
	if r.now.Load().admins != 0 || u.TOTP != nil || len(u.Recovery) != 0 || u.Pending != StepPassword {
		t.Errorf("%+v", u)
	}
	r.ended("recovered", "carl sessions credentials_changed", "ann streams disabled", "ann deep_searches disabled", "ann sessions disabled", "ann saved_searches disabled")
	if x := r.try("carl", password); x.Step != StepPassword {
		t.Errorf("%+v", x)
	}
	// It also enables the account.
	if _, _, err := r.Recover(t.Context(), "ann", nil); err != nil || r.read(ann.ID).State != Active {
		t.Error(err)
	}
	_, _, err = r.Recover(t.Context(), "remote", nil)
	is(t, "an account of a provider", err, errcode.APINotFound)
}

// Requirements: 008/FR-019, 008/FR-022
func TestNobodyGivesMoreThanTheyHave(t *testing.T) {
	r := newRig(t)
	r.admin("ann")
	keys, err := r.CreateRole(By{}, RoleValues{Name: "keys", Permissions: []access.Permission{access.ViewCalls, access.ManageUsers}}, okRole)
	if err != nil {
		t.Fatal(err)
	}
	by := r.by(r.person("bob", keys.ID))
	operator := r.person("carl", RoleOperator)
	is := func(name string, err error, c errcode.Code) { t.Helper(); is(t, name, err, c) }
	_, _, err = r.CreateUser(t.Context(), by, UserValues{Name: "eve", Roles: []string{RoleOperator}}, nil)
	is("a role with more", err, errcode.BeyondOwnRights)
	_, err = r.CreateRole(by, RoleValues{Name: "more", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw}}, okRole)
	is("a new role with more", err, errcode.BeyondOwnRights)
	_, _, err = r.ChangeRole(by, keys.ID, 1, RoleValues{Name: "keys", Permissions: []access.Permission{access.ViewCalls, access.ManageUsers, access.ViewAudit}}, okRole)
	is("more in their own role", err, errcode.BeyondOwnRights)
	_, _, err = r.ResetPassword(t.Context(), by, operator.ID, nil)
	is("the password of somebody with more", err, errcode.BeyondOwnRights)
	if _, _, err := r.CreateUser(t.Context(), by, UserValues{Name: "dan", Roles: []string{RoleViewer}, Limits: Limits{Nodes: []string{"edge-1"}}}, nil); err != nil {
		t.Error(err)
	}
	// What somebody has already is not given again.
	if _, _, err := r.ChangeUser(by, operator.ID, 0, UserValues{Name: "carl", DisplayName: "Carl", Roles: []string{RoleOperator, RoleViewer}}, Active, nil); err != nil {
		t.Error(err)
	}
	if _, _, err := r.SetState(by, operator.ID, Disabled, nil); err != nil {
		t.Error(err)
	}
	_, _, err = r.SetState(by, operator.ID, Active, nil)
	is("enabling somebody with more", err, errcode.BeyondOwnRights)
	for _, p := range access.Permissions {
		if !access.OfInstallation(p) {
			continue
		}
		role, err := r.CreateRole(By{}, RoleValues{Name: string(p), Permissions: access.Missing(nil, p)}, okRole)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = r.CreateUser(t.Context(), By{}, UserValues{Name: "x", Roles: []string{role.ID}, Limits: Limits{Nodes: []string{"edge-1"}}}, nil)
		is(string(p)+" with a limit", err, errcode.PermissionWithLimit)
	}
	// A role that somebody with a limit has cannot get one either.
	narrow, _ := r.CreateRole(By{}, RoleValues{Name: "narrow", Permissions: []access.Permission{access.ViewCalls}}, okRole)
	if _, _, err := r.CreateUser(t.Context(), By{}, UserValues{Name: "fay", Roles: []string{narrow.ID}, Limits: Limits{Nodes: []string{"edge-1"}}}, nil); err != nil {
		t.Fatal(err)
	}
	_, _, err = r.ChangeRole(By{}, narrow.ID, 1, RoleValues{Name: "narrow", Permissions: []access.Permission{access.ViewCalls, access.ManageNodes}}, okRole)
	is("the role of somebody with a limit", err, errcode.PermissionWithLimit)
	if r.DeleteRole(narrow.ID, okRole) == nil {
		t.Error("a role that somebody has was deleted")
	}
	remote := r.addProvider("remote")
	_, _, err = r.ChangeUser(By{}, remote, 0, UserValues{Name: "remote", Roles: []string{RoleAdmin}}, Active, nil)
	is("the roles of a provider", err, errcode.FromProvider)
	_, _, err = r.ResetPassword(t.Context(), By{}, remote, nil)
	is("the password of a provider", err, errcode.FromProvider)
	if _, _, err := r.ChangeUser(By{}, remote, 0, UserValues{Name: "remote", DisplayName: "R", Roles: []string{RoleViewer}}, Disabled, nil); err != nil {
		t.Error(err)
	}
}

// Requirements: 008/FR-008, 008/FR-026
func TestRoleChangeReachesItsPeople(t *testing.T) {
	r := newRig(t)
	role, err := r.CreateRole(By{}, RoleValues{Name: "support", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch}}, okRole)
	if err != nil {
		t.Fatal(err)
	}
	bob := r.person("bob", role.ID)
	two := r.person("two", role.ID, RoleOperator)
	if users, _ := r.RoleUsers(role.ID); len(users) != 2 || users[0].ID != bob.ID {
		t.Errorf("%+v", users)
	}
	r.ends = nil
	_, ended, err := r.ChangeRole(By{}, role.ID, 1, RoleValues{Name: "support", Permissions: []access.Permission{access.ViewCalls, access.ManageCorrelation}}, okRole)
	if err != nil || ended[access.EndedDeepSearches] != 1 {
		t.Fatal(ended, err)
	}
	r.ended("less in a role", "bob deep_searches permissions_changed")
	if who, _ := r.Identity(bob.ID); !slices.Equal(who.Permissions, []access.Permission{access.ViewCalls, access.ManageCorrelation}) {
		t.Errorf("%v", who.Permissions)
	}
	if who, _ := r.Identity(two.ID); !who.Can(access.DeepSearch) || !who.Can(access.ManageCorrelation) {
		t.Errorf("two roles do not add up: %v", who.Permissions)
	}
	if _, _, err := r.ChangeUser(By{}, bob.ID, 0, UserValues{Name: "bob", Roles: bob.Roles, Limits: Limits{Nodes: []string{"edge-1"}}}, Active, nil); err != nil {
		t.Fatal(err)
	}
	r.ended("a limit", "bob streams limits_changed", "bob deep_searches limits_changed")
	if _, _, err := r.ChangeUser(By{}, bob.ID, 0, UserValues{Name: "bob"}, Active, nil); err != nil {
		t.Fatal(err)
	}
	if who, ok := r.Identity(bob.ID); !ok || len(who.Permissions) != 0 {
		t.Errorf("without roles: %+v", who)
	}
	// A role that begins to require a second factor asks for it at the next
	// sign-in, which is now.
	r.ends = nil
	next, _, err := r.ChangeRole(By{}, role.ID, 2, RoleValues{Name: "support", Permissions: []access.Permission{access.ViewCalls}, SecondFactor: true}, okRole)
	if err != nil || next.Version != 3 {
		t.Fatal(next, err)
	}
	r.ended("a second factor", "two sessions credentials_changed")
	if _, ok := r.Identity(two.ID); ok || r.Next(two.ID) != StepEnroll {
		t.Error("the sessions go on without it")
	}
	if who, ok := r.Setup(two.ID); !ok || len(who.Permissions) != 0 {
		t.Errorf("%+v", who)
	}
}
