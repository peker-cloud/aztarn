// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Lines describe a change for the administrative record, as "key: old -> new".
// Nothing of a password, a code or a secret is in them.
func (c Changed) Lines() []string {
	a, b := c.Before, c.After
	if a == nil {
		a = &User{}
	}
	if b == nil {
		b = &User{}
	}
	var d diff
	d.text("name", a.Name, b.Name)
	d.text("display_name", a.DisplayName, b.DisplayName)
	d.text("kind", string(a.Kind), string(b.Kind))
	d.text("provider", a.Provider, b.Provider)
	d.text("state", string(a.State), string(b.State))
	d.list("mappings", a.Mappings, b.Mappings)
	if c.After != nil && c.After.Kind == Provider && a.ID != "" {
		d.text("access", letIn(a), letIn(b))
	}
	d.list("roles", a.Roles, b.Roles)
	d.list("limits.tenants", a.Limits.Tenants, b.Limits.Tenants)
	d.list("limits.trunks", a.Limits.Trunks, b.Limits.Trunks)
	d.list("limits.nodes", a.Limits.Nodes, b.Limits.Nodes)
	if c.After == nil {
		return d
	}
	if a.Password != b.Password && b.MustChange && b.PasswordUntil != nil {
		d = append(d, "password: one-time, until "+b.PasswordUntil.UTC().Format(time.RFC3339))
	} else if a.Password != b.Password {
		d = append(d, "password: chosen")
	}
	d.text("second_factor", onOff(a.TOTP != nil), onOff(b.TOTP != nil))
	return d
}

func letIn(u *User) string {
	if u.Withdrawn() {
		return "withdrawn"
	}
	return "confirmed"
}

// Lines are those of Changed for a mapping.
func (c ChangedMapping) Lines() []string {
	a, b := c.Before, c.After
	if a == nil {
		a = &Mapping{}
	}
	if b == nil {
		b = &Mapping{}
	}
	var d diff
	d.text("provider", a.Provider, b.Provider)
	d.text("group", a.Group, b.Group)
	d.list("roles", a.Roles, b.Roles)
	d.list("limits.tenants", a.Limits.Tenants, b.Limits.Tenants)
	d.list("limits.trunks", a.Limits.Trunks, b.Limits.Trunks)
	d.list("limits.nodes", a.Limits.Nodes, b.Limits.Nodes)
	return d
}

// Lines are those of Changed for a role.
func (c ChangedRole) Lines() []string {
	a, b := c.Before, c.After
	if a == nil {
		a = &Role{}
	}
	if b == nil {
		b = &Role{}
	}
	var d diff
	d.text("name", a.Name, b.Name)
	d.list("permissions", names(a.Permissions), names(b.Permissions))
	d.text("second_factor", strconv.FormatBool(a.SecondFactor), strconv.FormatBool(b.SecondFactor))
	return d
}

func names(set []access.Permission) []string {
	out := make([]string, len(set))
	for i, p := range set {
		out[i] = string(p)
	}
	return out
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

type diff []string

func (d *diff) text(key, a, b string) {
	if a == b {
		return
	}
	or := func(s string) string {
		if s == "" {
			return "unset"
		}
		return s
	}
	*d = append(*d, key+": "+or(a)+" -> "+or(b))
}

func (d *diff) list(key string, a, b []string) {
	if !slices.Equal(a, b) {
		d.text(key, strings.Join(a, ", "), strings.Join(b, ", "))
	}
}
