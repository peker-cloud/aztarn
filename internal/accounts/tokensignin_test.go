// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"errors"
	"slices"
	"testing"
)

// Requirements: 008/FR-016
func TestTokensUntilTheFirstAdministrator(t *testing.T) {
	r := newRig(t)
	open := func(name string, want bool, state TokenSignIn) {
		t.Helper()
		if r.TokensOpenAll() != want || r.TokenSignIn() != state {
			t.Errorf("%s: %t %s", name, r.TokensOpenAll(), r.TokenSignIn())
		}
	}
	open("without accounts", true, UntilFirstAdmin)
	r.person("viewer", RoleViewer)
	open("with an account that is no administrator", true, UntilFirstAdmin)
	u, password, err := r.CreateAdmin(t.Context(), By{}, "ann", nil)
	if err != nil {
		t.Fatal(err)
	}
	open("with an administrator that did not sign in", true, UntilFirstAdmin)
	r.try("ann", password)
	if err := r.ChoosePassword(t.Context(), u.ID, "the password of ann", nil); err != nil {
		t.Fatal(err)
	}
	open("without the second factor", true, UntilFirstAdmin)

	// Without its record there is no change, nor the step that brings it.
	r.refuse = errors.New("no record")
	if _, err := r.Enrolment("s", u.ID); err != nil {
		t.Fatal(err)
	}
	code := codeOf(r.Store.enrol["s"].secret, r.clk.Now().Unix()/period)
	if _, err := r.Enrol("s", u.ID, code, nil); !errors.Is(err, r.refuse) {
		t.Error(err)
	}
	open("without the record", true, UntilFirstAdmin)
	r.refuse, r.firsts = nil, nil
	r.enrol(u.ID)
	open("when the first administrator is ready", false, Monitoring)
	r.admin("bob")
	if !slices.Equal(r.firsts, []string{"ann"}) {
		t.Errorf("recorded for %q", r.firsts)
	}

	var changes []string
	record := func(a, b TokenSignIn) error { changes = append(changes, string(a+" "+b)); return nil }
	for _, to := range []TokenSignIn{Always, Always, Monitoring} {
		if err := r.SetTokenSignIn(to, record); err != nil {
			t.Fatal(err)
		}
		open("chosen", to == Always, to)
	}
	if !slices.Equal(changes, []string{"monitoring always", "always monitoring"}) {
		t.Errorf("%q", changes)
	}
	if r.SetTokenSignIn("never", record) == nil {
		t.Error("an unknown state was accepted")
	}
	r.open()
	open("after a start", false, Monitoring)
	// Losing the only administrator does not open it again.
	if _, _, err := r.Recover(t.Context(), "bob", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Recover(t.Context(), "ann", nil); err != nil {
		t.Fatal(err)
	}
	open("while the administrators sign in again", false, Monitoring)
}
