// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Rule is what a request, a stream or a job needs. The zero value is
// refused to everybody, so what declares nothing is closed.
type Rule struct {
	// Public allows it without an identity.
	Public     bool
	Permission Permission
	// Or are others of which one is enough. What each allows is decided
	// later.
	Or []Permission
	// Whole is about the whole installation: a limit to nodes excludes it.
	Whole bool
}

// needs are the permissions without which another one is of no use, or would
// give more than it says.
var needs = map[Permission][]Permission{
	ViewRaw:     {ViewCalls},
	DeepSearch:  {ViewCalls, ViewRaw},
	ManageRules: {ViewCalls},
	Acknowledge: {ViewCalls},

	ManageCorrelation: {ViewCalls},
}

// Missing returns the permissions that a set lacks to use p, p among them.
func Missing(set []Permission, p Permission) []Permission {
	var out []Permission
	for _, n := range append(slices.Clone(needs[p]), p) {
		if !slices.Contains(set, n) {
			out = append(out, n)
		}
	}
	return out
}

// Decide is the only access decision (FR-026): it returns the data that who
// may see through a request of this rule. It refuses with AZ-1320 without an
// identity, AZ-1321 with the missing permission, and AZ-1322 for a limit to
// nodes. The scope of a refusal allows nothing.
func Decide(who *Identity, r Rule) (Scope, error) {
	if r.Public {
		return Scope{}, nil
	}
	if !slices.Contains(Permissions, r.Permission) {
		return Scope{}, errcode.New(errcode.APIInternal)
	}
	if who == nil {
		return Scope{}, errcode.New(errcode.APIUnauthenticated)
	}
	if m := Missing(who.Permissions, r.Permission); len(m) > 0 && !slices.ContainsFunc(r.Or, func(p Permission) bool { return len(Missing(who.Permissions, p)) == 0 }) {
		return Scope{}, errcode.New(errcode.APIPermissionMissing, string(m[0]))
	}
	if r.Whole && !who.Scope.All() {
		return Scope{}, errcode.New(errcode.APINotForNodeTokens)
	}
	return who.Scope, nil
}
