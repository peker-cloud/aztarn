// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Every permission with every set of permissions, with and without a limit
// to nodes.
//
// Requirements: 004/FR-026, 004/FR-035, 009/FR-023
func TestDecide(t *testing.T) {
	limited, err := Nodes("edge-a")
	if err != nil {
		t.Fatal(err)
	}
	complete := map[Permission][]Permission{
		ViewCalls: {ViewCalls}, ViewRaw: {ViewCalls, ViewRaw}, DeepSearch: {ViewCalls, ViewRaw, DeepSearch}, ManageNodes: {ManageNodes}, ManageSettings: {ManageSettings},
		ManageRules: {ViewCalls, ManageRules}, Acknowledge: {ViewCalls, Acknowledge}, ManageCorrelation: {ViewCalls, ManageCorrelation}, SendPairs: {SendPairs},
		ListenAudio: {ViewCalls, ViewRaw, ListenAudio}, ManageUsers: {ManageUsers}, ViewAudit: {ViewAudit},
		ManageAlerts: {ViewCalls, ManageAlerts}, SilenceAlerts: {ViewCalls, SilenceAlerts},
	}
	for set := range 1 << len(Permissions) {
		var have []Permission
		for i, p := range Permissions {
			if set>>i&1 == 1 {
				have = append(have, p)
			}
		}
		for _, scope := range []Scope{Everything(), limited, {}} {
			who := &Identity{Kind: KindToken, ID: "1", Permissions: have, Scope: scope}
			for _, p := range Permissions {
				for _, whole := range []bool{false, true} {
					allowed := true
					for _, n := range complete[p] {
						allowed = allowed && slices.Contains(have, n)
					}
					got, err := Decide(who, Rule{Permission: p, Whole: whole})
					switch {
					case !allowed:
						if !errcode.Is(err, errcode.APIPermissionMissing) {
							t.Errorf("%v for %s: %v", have, p, err)
						}
					case whole && !scope.All():
						if !errcode.Is(err, errcode.APINotForNodeTokens) {
							t.Errorf("a token of nodes for the whole installation: %v", err)
						}
					case err != nil || got.All() != scope.All() || got.Key() != scope.Key():
						t.Errorf("%v for %s: %+v %v", have, p, got, err)
					}
					if err != nil && (got.All() || len(got.Limits()) > 0) {
						t.Errorf("a refusal gives the scope %+v", got)
					}
				}
			}
		}
	}
	all := &Identity{Permissions: Permissions, Scope: Everything()}
	for name, c := range map[string]struct {
		who  *Identity
		rule Rule
		want errcode.Code
	}{
		"nobody":             {nil, Rule{Permission: ViewCalls}, errcode.APIUnauthenticated},
		"nothing declared":   {all, Rule{}, errcode.APIInternal},
		"unknown permission": {all, Rule{Permission: "calls.edit"}, errcode.APIInternal},
		"only whole":         {all, Rule{Whole: true}, errcode.APIInternal},
	} {
		if s, err := Decide(c.who, c.rule); !errcode.Is(err, c.want) || s.All() {
			t.Errorf("%s: %+v %v", name, s, err)
		}
	}
	if s, err := Decide(nil, Rule{Public: true}); err != nil || s.All() {
		t.Errorf("public: %+v %v", s, err)
	}
	// The message names what is missing, the first need first.
	if m := Missing([]Permission{DeepSearch}, DeepSearch); !slices.Equal(m, []Permission{ViewCalls, ViewRaw}) {
		t.Errorf("missing %v", m)
	}
}
