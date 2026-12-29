// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
)

// Roles is the answer of GET /roles.
type Roles struct {
	Roles []Role `json:"roles"` // those of Aztarn first, then by name
}

// Role is a set of permissions.
type Role struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Permissions  []access.Permission `json:"permissions"`
	SecondFactor bool                `json:"second_factor"` // whether it requires one
	BuiltIn      bool                `json:"built_in"`      // it cannot be changed; another one can be made like it
	Users        int                 `json:"users"`         // that have it
	Mappings     int                 `json:"mappings"`      // of groups that give it
	Version      int                 `json:"version"`
}

// RoleRequest is the body of POST /roles and PUT /roles/{id}.
type RoleRequest struct {
	Name         string              `json:"name"`
	Permissions  []access.Permission `json:"permissions"` // with those that each one needs
	SecondFactor bool                `json:"second_factor"`
	Version      int                 `json:"version"` // the one that was read; not for a new role
}

// ChangedRole is the answer to a change of a role.
type ChangedRole struct {
	Role  Role  `json:"role"`
	Ended Ended `json:"ended"` // of whom had it
}

func roleEndpoints() []endpoint {
	return []endpoint{
		{
			method: http.MethodGet, path: "/roles", doc: "The roles, with how many people have each one.",
			rule: manageUsers, answer: Roles{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Roles()) },
		},
		{
			method: http.MethodPost, path: "/roles", doc: "Creates a role. It leaves an audit record.",
			rule: manageUsers, body: RoleRequest{}, answer: Role{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in RoleRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusCreated)(c.CreateRole(in))
			},
		},
		{
			method: http.MethodPut, path: "/roles/{id}", doc: "Changes a role. Whoever has it has the new permissions with their next request. It leaves an audit record.",
			rule: manageUsers, body: RoleRequest{}, answer: ChangedRole{},
			serve: func(c *call) error {
				var in RoleRequest
				if err := c.body(&in); err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.ChangeRole(c.vars["id"], in))
			},
		},
		{
			method: http.MethodDelete, path: "/roles/{id}", doc: "Deletes a role that nobody has. It leaves an audit record.",
			rule: manageUsers, answer: Role{},
			serve: func(c *call) error { return reply(c, http.StatusOK)(c.DeleteRole(c.vars["id"])) },
		},
	}
}

func (c *Caller) role(r *accounts.Role) Role {
	users, mappings := c.s.o.Accounts.RoleUsers(r.ID)
	return Role{ID: r.ID, Name: r.Name, Permissions: array(r.Permissions), SecondFactor: r.SecondFactor, BuiltIn: r.BuiltIn, Users: len(users), Mappings: mappings, Version: r.Version}
}

// Roles returns every role.
func (c *Caller) Roles() *Roles {
	out := &Roles{Roles: []Role{}}
	for _, r := range c.s.o.Accounts.Roles() {
		out.Roles = append(out.Roles, c.role(&r))
	}
	return out
}

// SharedWith returns the names by ID of the roles with which the caller can
// share a search: their own, and all of them for who manages users.
func (c *Caller) SharedWith() map[string]string {
	out := map[string]string{}
	for _, r := range c.s.o.Accounts.Roles() {
		if c.who.Can(access.ManageUsers) || slices.Contains(c.who.Roles, r.ID) {
			out[r.ID] = r.Name
		}
	}
	return out
}

// Role returns one role.
func (c *Caller) Role(id string) (*Role, error) {
	r, err := c.s.o.Accounts.Role(id)
	if err != nil {
		return nil, err
	}
	return new(c.role(&r)), nil
}

// RoleUsers returns who has a role.
func (c *Caller) RoleUsers(id string) []User {
	users, _ := c.s.o.Accounts.RoleUsers(id)
	out := make([]User, len(users))
	for i := range users {
		out[i] = userOf(&users[i])
	}
	return out
}

// CreateRole makes a role.
func (c *Caller) CreateRole(r RoleRequest) (*Role, error) {
	out, err := c.s.o.Accounts.CreateRole(c.by(), accounts.RoleValues{Name: r.Name, Permissions: r.Permissions, SecondFactor: r.SecondFactor}, c.s.o.Admin.RecordRole(c.actor(), admin.ActionRoleCreate))
	if err != nil {
		return nil, err
	}
	return new(c.role(&out)), nil
}

// ChangeRole changes a role.
func (c *Caller) ChangeRole(id string, r RoleRequest) (*ChangedRole, error) {
	out, ended, err := c.s.o.Accounts.ChangeRole(c.by(), id, r.Version, accounts.RoleValues{Name: r.Name, Permissions: r.Permissions, SecondFactor: r.SecondFactor}, c.s.o.Admin.RecordRole(c.actor(), admin.ActionRoleChange))
	if err != nil {
		return nil, err
	}
	return &ChangedRole{c.role(&out), endedOf(ended)}, nil
}

// DeleteRole deletes a role that nobody has.
func (c *Caller) DeleteRole(id string) (*Role, error) {
	r, err := c.Role(id)
	if err != nil {
		return nil, err
	}
	if err := c.s.o.Accounts.DeleteRole(id, c.s.o.Admin.RecordRole(c.actor(), admin.ActionRoleDelete)); err != nil {
		return nil, err
	}
	c.s.o.Saved.WithoutRole(id)
	return r, nil
}
