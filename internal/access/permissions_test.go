// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 006/FR-043
func TestSetPermissions(t *testing.T) {
	e := newTokens(t)
	var ended []string
	for _, kind := range []string{EndedStreams, EndedDeepSearches, EndedSessions, EndedSaved, EndedPreferences} {
		e.OnEnd(kind, func(_ string, why TokenState) int { ended = append(ended, kind+" "+string(why)); return 2 })
	}
	was, text := e.make(NewToken{Name: "ana", Permissions: []Permission{ViewCalls, ViewRaw, DeepSearch}, Nodes: []string{"edge-a"}, TTL: time.Hour})
	set := func(list ...Permission) (Token, Token, map[string]int) {
		t.Helper()
		var from, to []Permission
		before, after, n, err := e.SetPermissions(was.ID, list, func(b, a Token) error { from, to = b.Permissions, a.Permissions; return nil })
		if err != nil {
			t.Fatal(err)
		}
		if from != nil && (!slices.Equal(from, before.Permissions) || !slices.Equal(to, after.Permissions)) {
			t.Errorf("audited %v to %v", from, to)
		}
		return before, after, n
	}
	i, _ := e.Authenticate(text)

	// Added ones, in the order of the catalog: nothing ends.
	before, after, n := set(Acknowledge, ManageRules, ViewCalls, ViewRaw, DeepSearch, ViewCalls)
	if len(before.Permissions) != 3 || !slices.Equal(after.Permissions, []Permission{ViewCalls, ViewRaw, DeepSearch, ManageRules, Acknowledge}) || len(n) != 0 || len(ended) != 0 {
		t.Errorf("%v %v %v %v", before.Permissions, after.Permissions, n, ended)
	}
	if after.Generation != 0 || after.RightsGeneration != 1 || !after.ExpiresAt.Equal(was.ExpiresAt) || !slices.Equal(after.Nodes, was.Nodes) || after.RenewedAt != nil {
		t.Errorf("another token: %+v", after)
	}
	// With the next request, also after a restart, and with the same secret.
	for range 2 {
		now, ok := e.Authenticate(text)
		if !ok || !now.Can(ManageRules) || now.Generation != i.Generation || now.Scope.All() {
			t.Errorf("%+v %t", now, ok)
		}
		if u, ok := e.Used(was.ID); !ok || !u.Can(ManageRules) {
			t.Error("a session has the previous permissions")
		}
		e.reopen()
	}
	for _, kind := range []string{EndedStreams, EndedDeepSearches, EndedSessions, EndedSaved, EndedPreferences} {
		e.OnEnd(kind, func(_ string, why TokenState) int { ended = append(ended, kind+" "+string(why)); return 2 })
	}

	// Only what needed what is gone ends.
	if _, _, n = set(ViewCalls, ViewRaw); n[EndedDeepSearches] != 2 || len(n) != 1 || !slices.Equal(ended, []string{"deep_searches permissions_changed"}) {
		t.Errorf("%v %v", n, ended)
	}
	ended = nil
	if _, _, n = set(ManageNodes); n[EndedStreams] != 2 || len(n) != 1 || !slices.Equal(ended, []string{"streams permissions_changed"}) {
		t.Errorf("%v %v", n, ended)
	}
	// The same list is no change, and leaves no record.
	if _, _, _, err := e.SetPermissions(was.ID, []Permission{ManageNodes}, func(_, _ Token) error { t.Error("recorded"); return nil }); err != nil {
		t.Error(err)
	}

	refused := func(name, id string, list []Permission, audit func(_, _ Token) error, code errcode.Code) {
		t.Helper()
		if _, _, _, err := e.SetPermissions(id, list, audit); !errcode.Is(err, code) {
			t.Errorf("%s: %v", name, err)
		}
		if now, ok := e.Authenticate(text); ok && !slices.Equal(now.Permissions, []Permission{ManageNodes}) {
			t.Errorf("%s: changed to %v", name, now.Permissions)
		}
	}
	refused("none", was.ID, nil, nil, errcode.CollectorAdminBadRequest)
	refused("unknown permission", was.ID, []Permission{"calls.all"}, nil, errcode.CollectorAdminBadRequest)
	refused("without the one that it needs", was.ID, []Permission{ManageRules}, nil, errcode.CollectorAdminBadRequest)
	refused("unknown token", "00112233445566aa", []Permission{ViewCalls}, nil, errcode.APITokenUnknown)
	refused("no record", was.ID, []Permission{ViewCalls}, func(_, _ Token) error { return errcode.New(errcode.CollectorAuditUnwritable, "x") }, errcode.CollectorAuditUnwritable)
	if _, _, err := e.Revoke(was.ID, state.Actor{}, nil); err != nil {
		t.Fatal(err)
	}
	refused("revoked", was.ID, []Permission{ViewCalls}, nil, errcode.APITokenNoRenewal)
}

// Requirements: 006/FR-037
func TestEitherPermission(t *testing.T) {
	r := Rule{Permission: ManageRules, Or: []Permission{ManageSettings, ManageCorrelation}, Whole: true}
	for _, c := range []struct {
		have []Permission
		code errcode.Code
	}{
		{[]Permission{ViewCalls, ManageRules}, errcode.Code{}},
		{[]Permission{ManageSettings}, errcode.Code{}},
		{[]Permission{ViewCalls, ManageCorrelation}, errcode.Code{}},
		{[]Permission{ManageCorrelation}, errcode.APIPermissionMissing},
		{[]Permission{ViewCalls, SendPairs}, errcode.APIPermissionMissing},
		{[]Permission{ViewCalls, ManageNodes}, errcode.APIPermissionMissing},
		{nil, errcode.APIPermissionMissing},
	} {
		s, err := Decide(&Identity{Permissions: c.have, Scope: Everything()}, r)
		if c.code == (errcode.Code{}) != (err == nil) || err != nil && (!errcode.Is(err, c.code) || s.All()) {
			t.Errorf("%v: %v", c.have, err)
		}
	}
	limited, _ := Nodes("edge-a")
	if _, err := Decide(&Identity{Permissions: []Permission{ManageSettings}, Scope: limited}, r); !errcode.Is(err, errcode.APINotForNodeTokens) {
		t.Error(err)
	}
}
