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
	Public bool
	// Anyone allows it to every identity, and Person to every person who is
	// signed in: a token is refused, also one with an owner (008 R-01).
	// Neither gives any data of calls. Reads lets a token with an owner read
	// what is of the person.
	Anyone, Person bool
	Reads          bool
	Permission     Permission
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
	ListenAudio:       {ViewCalls, ViewRaw},
	ManageAlerts:      {ViewCalls},
	SilenceAlerts:     {ViewCalls},
}

// Says tells whether the rule says who may, in one way only. A row of a table
// that does not is refused when the program starts.
func (r *Rule) Says() bool {
	n := 0
	for _, x := range []bool{r.Public, r.Anyone, r.Person, slices.Contains(Permissions, r.Permission)} {
		if x {
			n++
		}
	}
	return n == 1 && (r.Permission == "" || slices.Contains(Permissions, r.Permission))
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
// identity, AZ-1321 with the missing permission, AZ-1322 for a limit, and
// AZ-1716 for a token where a person is needed. The scope of a refusal allows
// nothing.
func Decide(who *Identity, r Rule) (Scope, error) {
	if !r.Says() {
		return Scope{}, errcode.New(errcode.APIInternal)
	}
	if r.Public {
		return Scope{}, nil
	}
	if who == nil {
		return Scope{}, errcode.New(errcode.APIUnauthenticated)
	}
	if r.Anyone || r.Person {
		if r.Person && who.Kind != KindUser && (!r.Reads || who.Owner == nil) {
			return Scope{}, errcode.New(errcode.NeedsPerson)
		}
		return Scope{}, nil
	}
	if m := Missing(who.Permissions, r.Permission); len(m) > 0 && !slices.ContainsFunc(r.Or, func(p Permission) bool { return len(Missing(who.Permissions, p)) == 0 }) {
		return Scope{}, errcode.New(errcode.APIPermissionMissing, string(m[0]))
	}
	if r.Whole && !who.Scope.All() {
		return Scope{}, errcode.New(errcode.APINotForNodeTokens)
	}
	return who.Scope, nil
}
