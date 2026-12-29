// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 008/FR-007, 008/FR-016, 008/FR-019, 008/FR-026
func TestRulesForPeople(t *testing.T) {
	user := &Identity{Kind: KindUser, ID: "1", Permissions: []Permission{ViewCalls}, Scope: Everything()}
	none := &Identity{Kind: KindUser, ID: "2", Scope: Everything()}
	token := &Identity{Kind: KindToken, ID: "3", Permissions: Permissions, Scope: Everything()}
	for name, c := range map[string]struct {
		who  *Identity
		rule Rule
		want errcode.Code // zero: allowed
		all  bool
	}{
		"anyone, a person":               {none, Rule{Anyone: true}, errcode.Code{}, false},
		"anyone, a token":                {token, Rule{Anyone: true}, errcode.Code{}, false},
		"anyone, nobody":                 {nil, Rule{Anyone: true}, errcode.APIUnauthenticated, false},
		"a person":                       {none, Rule{Person: true}, errcode.Code{}, false},
		"a person, a token":              {token, Rule{Person: true}, errcode.NeedsPerson, false},
		"a person, nobody":               {nil, Rule{Person: true}, errcode.APIUnauthenticated, false},
		"a permission":                   {user, Rule{Permission: ViewCalls}, errcode.Code{}, true},
		"a permission they do not have":  {user, Rule{Permission: ViewRaw}, errcode.APIPermissionMissing, false},
		"without roles":                  {none, Rule{Permission: ViewCalls}, errcode.APIPermissionMissing, false},
		"a rule that says nothing":       {token, Rule{}, errcode.APIInternal, false},
		"anyone and public":              {token, Rule{Anyone: true, Public: true}, errcode.APIInternal, false},
		"anyone and a permission":        {token, Rule{Anyone: true, Permission: ViewCalls}, errcode.APIInternal, false},
		"a person and anyone":            {user, Rule{Anyone: true, Person: true}, errcode.APIInternal, false},
		"the zero identity":              {&Identity{}, Rule{Permission: ViewCalls}, errcode.APIPermissionMissing, false},
		"an identity without its limits": {&Identity{Kind: KindUser, ID: "4", Permissions: Permissions}, Rule{Permission: ManageUsers, Whole: true}, errcode.APINotForNodeTokens, false},
	} {
		s, err := Decide(c.who, c.rule)
		if c.want == (errcode.Code{}) && err != nil || c.want != (errcode.Code{}) && !errcode.Is(err, c.want) || s.All() != c.all {
			t.Errorf("%s: %v %v", name, s.All(), err)
		}
	}
	if s := (Scope{}); s.All() || s.AllowsNode("edge-1") || s.Allows(Places{Nodes: []string{"edge-1"}}) {
		t.Error("the zero scope lets something be seen")
	}
}

// Requirements: 008/FR-007
func TestNewPermissions(t *testing.T) {
	if m := Missing(nil, ListenAudio); !slices.Equal(m, []Permission{ViewCalls, ViewRaw, ListenAudio}) {
		t.Errorf("audio.listen needs %v", m)
	}
	for _, p := range []Permission{ManageUsers, ViewAudit} {
		if m := Missing(nil, p); !slices.Equal(m, []Permission{p}) || !OfInstallation(p) {
			t.Errorf("%s needs %v", p, m)
		}
	}
	if OfInstallation(ViewCalls) || OfInstallation(ListenAudio) {
		t.Error("what is seen of calls can have a limit")
	}
	if got := Ordered([]Permission{ManageUsers, ViewCalls, ManageUsers}); !slices.Equal(got, []Permission{ViewCalls, ManageUsers}) {
		t.Errorf("%v", got)
	}
}
