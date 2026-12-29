// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"errors"
	"fmt"
	"slices"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Role is a set of permissions (data-model.md Role).
type Role struct {
	ID           string              `json:"id"` // 8 bytes in hexadecimal, or the name of a built-in one
	Name         string              `json:"name"`
	Permissions  []access.Permission `json:"permissions"`
	SecondFactor bool                `json:"second_factor"` // whether it is required
	Version      int                 `json:"version"`

	BuiltIn bool `json:"-"` // it is in the program, not in the file
}

// IDs of the built-in roles.
const (
	RoleViewer   = "viewer"
	RoleOperator = "operator"
	RoleListener = "listener"
	RoleAdmin    = "admin"
)

// BuiltIn are the roles that cannot be changed (contracts/permissions.md). A
// permission of a later version enters here, and in no role of somebody.
var BuiltIn = func() []Role {
	viewer := []access.Permission{access.ViewCalls}
	operator := append(slices.Clone(viewer), access.ViewRaw, access.DeepSearch, access.Acknowledge, access.SilenceAlerts)
	listener := append(slices.Clone(operator), access.ListenAudio)
	out := []Role{
		{ID: RoleViewer, Name: RoleViewer, Permissions: viewer},
		{ID: RoleOperator, Name: RoleOperator, Permissions: operator},
		{ID: RoleListener, Name: RoleListener, Permissions: listener},
		{ID: RoleAdmin, Name: RoleAdmin, Permissions: access.Permissions, SecondFactor: true},
	}
	for i := range out {
		out[i].BuiltIn, out[i].Version, out[i].Permissions = true, 1, access.Ordered(out[i].Permissions)
	}
	return out
}()

func (r *Role) copy() *Role {
	c := *r
	c.Permissions = slices.Clone(r.Permissions)
	return &c
}

// check applies the rules of one role, and puts its permissions in order.
func (r *Role) check() error {
	if !validID(r.ID) {
		return errors.New("the ID is not valid")
	}
	if !printable(r.Name, 1, maxName) {
		return fmt.Errorf("the name of a role has 1 to %d printable characters", maxName)
	}
	if r.Version < 1 {
		return errors.New("the version is not valid")
	}
	if len(r.Permissions) == 0 {
		return errors.New("a role needs a permission")
	}
	for _, p := range r.Permissions {
		if !slices.Contains(access.Permissions, p) {
			return fmt.Errorf("unknown permission %q", p)
		}
		if m := access.Missing(r.Permissions, p); len(m) > 0 {
			return fmt.Errorf("%s also needs %s", p, m[0])
		}
	}
	if set := access.Ordered(r.Permissions); !slices.Equal(set, r.Permissions) {
		r.Permissions = set
	}
	return nil
}
