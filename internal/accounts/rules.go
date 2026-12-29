// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// By is who makes a change. Without an identity it is a command on the
// server, whose administrator may give everything.
type By struct {
	Who   *access.Identity
	Actor state.Actor
}

// May refuses to give a token what somebody does not have.
func (by By) May(set []access.Permission) error { return by.may(set) }

// may refuses to give what somebody does not have (FR-019).
func (by By) may(set []access.Permission) error {
	if by.Who == nil {
		return nil
	}
	for _, p := range set {
		if !by.Who.Can(p) {
			return errcode.New(errcode.BeyondOwnRights, string(p))
		}
	}
	return nil
}

// mayGive is may for what is new in after.
func (by By) mayGive(before, after []access.Permission) error {
	return by.may(slices.DeleteFunc(slices.Clone(after), func(p access.Permission) bool { return slices.Contains(before, p) }))
}

func invalid(key string, args ...any) error {
	return errcode.New(errcode.APIRequestInvalid, errcode.Say(key, args...))
}

// checkGiven checks the roles and limits that somebody gets.
func (e *edit) checkGiven(roles []string, limits *Limits) ([]access.Permission, error) {
	if len(roles) > MaxRolesOf {
		return nil, invalid(i18n.Key("accounts.error.too_many_roles"), MaxRolesOf)
	}
	k := &book{roles: map[string]*Role{}}
	for i := range BuiltIn {
		k.roles[BuiltIn[i].ID] = &BuiltIn[i]
	}
	for _, r := range e.Roles {
		k.roles[r.ID] = r
	}
	for _, id := range roles {
		if k.roles[id] == nil {
			return nil, invalid(i18n.Key("accounts.error.role_unknown"), id)
		}
	}
	if err := limits.check(); err != nil {
		return nil, invalid(i18n.Key("accounts.error.limits"), MaxLimits)
	}
	set := k.permissions(roles)
	if !limits.None() {
		if i := slices.IndexFunc(set, access.OfInstallation); i >= 0 {
			return nil, errcode.New(errcode.PermissionWithLimit, string(set[i]))
		}
	}
	return set, nil
}

// checkLimited checks everybody after a role changed: one of them can have a
// limit that its new permissions do not go with.
func (e *edit) checkLimited() error {
	for _, u := range e.Users {
		l := u.Limits.copy()
		if _, err := e.checkGiven(u.Roles, &l); err != nil {
			return err
		}
	}
	for _, m := range e.Mappings {
		l := m.Limits.copy()
		if _, err := e.checkGiven(m.Roles, &l); err != nil {
			return err
		}
	}
	return nil
}
