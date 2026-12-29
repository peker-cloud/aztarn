// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Somebody leaves, and later another person comes with the same name.
//
// Requirements: 008/FR-026, 008/FR-029
func TestSomebodyLeaves(t *testing.T) {
	r := newRig(t)
	root := r.admin("root")
	maria := r.person("maria", RoleOperator)
	r.enrol(maria.ID)
	var records []Changed
	record := func(c Changed) error { records = append(records, c); return nil }

	_, err := r.DeleteUser(maria.ID, record)
	is(t, "an active account", err, errcode.DisableFirst)
	off, _, err := r.SetState(r.by(root), maria.ID, Disabled, record)
	if err != nil || off.State != Disabled {
		t.Fatalf("%+v %v", off, err)
	}
	if _, valid := r.Identity(maria.ID); valid {
		t.Error("a disabled account is valid")
	}
	// Disabling keeps everything: enabled again, it signs in as before.
	was := r.read(maria.ID)
	if _, _, err := r.SetState(r.by(root), maria.ID, Active, record); err != nil {
		t.Fatal(err)
	}
	if now := r.read(maria.ID); !slices.Equal(now.Roles, was.Roles) || now.TOTP == nil {
		t.Errorf("%+v, before %+v", now, was)
	}
	if x, err := r.SignIn(t.Context(), "maria", "the password of maria"); err != nil || x.Step != StepCode {
		t.Errorf("%+v %v", x, err)
	}
	if _, _, err := r.SetState(r.by(root), maria.ID, Disabled, record); err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeleteUser(maria.ID, record); err != nil {
		t.Fatal(err)
	}
	if n := len(records); n != 4 || records[n-1].Before.Name != "maria" || records[n-1].After != nil {
		t.Errorf("%d records, %+v", n, records[n-1])
	}
	_, err = r.User(maria.ID)
	is(t, "deleted", err, errcode.APINotFound)
	_, err = r.DeleteUser(maria.ID, record)
	is(t, "deleted twice", err, errcode.APINotFound)

	other := r.person("maria", RoleViewer)
	if other.ID == maria.ID || other.TOTP != nil {
		t.Errorf("%+v", other)
	}
	r.open()
	if _, valid := r.Identity(maria.ID); valid || r.Exists(maria.ID) || !r.Exists(other.ID) {
		t.Error("after a start, the first one is there or the second is not")
	}
}
