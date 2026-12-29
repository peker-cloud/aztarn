// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"os"
	"slices"
	"testing"
	"time"
)

// Requirements: 008/FR-001, 008/FR-029
func TestMergeRestored(t *testing.T) {
	r := newRig(t)
	root := r.admin("root")
	ann, bob, carl := r.person("ann", RoleViewer), r.person("bob", RoleViewer), r.person("carl", RoleViewer)
	read := func() []byte {
		b, err := os.ReadFile(r.file())
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	backup := read()
	by := r.by(root)
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	state := func(id string, to State) {
		t.Helper()
		_, _, err := r.SetState(by, id, to, nil)
		do(err)
	}
	state(bob.ID, Disabled)
	state(carl.ID, Disabled)
	_, err := r.DeleteUser(carl.ID, nil)
	do(err)
	_, _, err = r.ResetPassword(t.Context(), by, ann.ID, nil) // somebody learned the former one
	do(err)
	dan := r.person("dan", RoleViewer)
	state(dan.ID, Disabled)
	here, now := read(), r.clk.Now()

	merged := func(here, backup []byte) (*Restored, *book) {
		t.Helper()
		x, err := MergeRestored(here, backup, now)
		do(err)
		f, err := parse(x.File)
		do(err)
		k, err := compile(f)
		do(err)
		return x, k
	}
	x, k := merged(here, backup)
	if len(k.Users) != 3 || k.byID[bob.ID].State != Disabled || k.byID[ann.ID].Password != r.read(ann.ID).Password || k.byID[ann.ID].Generation != r.read(ann.ID).Generation ||
		!slices.Equal(x.Disabled, []string{"bob"}) || !slices.Equal(x.Deleted, []string{"carl"}) || len(k.Gone) != 2 || k.admins != 1 {
		t.Errorf("%+v %+v", x, k.file)
	}
	// Once more, over the result: the same, and what the backup does not know
	// is still known.
	if x, k := merged(x.File, backup); len(k.Users) != 3 || k.byID[bob.ID].State != Disabled || len(x.Deleted) != 1 || len(k.Gone) != 2 {
		t.Errorf("again: %+v %+v", x, k.file)
	}
	// On a new host: as they were.
	if x, k := merged(nil, backup); len(k.Users) != 4 || k.byID[bob.ID].State != Active || len(k.Gone) != 0 || len(x.Disabled)+len(x.Deleted) != 0 {
		t.Errorf("a new host: %+v %+v", x, k.file)
	}
	// A backup of before there were accounts: none, and tokens as then.
	if _, k := merged(here, nil); len(k.Users) != 0 || k.TokenSignIn != UntilFirstAdmin || len(k.Gone) != 3 {
		t.Errorf("a backup without accounts: %+v", k.file)
	}
	if x, err := MergeRestored(nil, nil, now); err != nil || x.File != nil {
		t.Errorf("%+v %v", x, err)
	}
	// It is not known forever.
	now = now.Add(goneFor + time.Hour)
	if _, k := merged(here, backup); len(k.Gone) != 0 {
		t.Errorf("a year later: %+v", k.Gone)
	}
	for _, x := range [][2][]byte{{[]byte("{"), backup}, {here, []byte(`{"format":2}`)}} {
		if _, err := MergeRestored(x[0], x[1], now); err == nil {
			t.Error("a damaged file was accepted")
		}
	}
}

// A recovery code that was used here is not in the account after a restore.
//
// Requirements: 008/FR-002, 008/FR-029
func TestMergeRestoredKeepsUsedCodes(t *testing.T) {
	r := newRig(t)
	root := r.admin("root")
	backup, err := os.ReadFile(r.file())
	if err != nil {
		t.Fatal(err)
	}
	codes, err := r.NewRecovery(root.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Code(root.ID, codes[0]); err != nil {
		t.Fatal(err)
	}
	here, err := os.ReadFile(r.file())
	if err != nil {
		t.Fatal(err)
	}
	x, err := MergeRestored(here, backup, r.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(x.File)
	if err != nil || len(f.Users) != 1 || len(f.Users[0].Recovery) != 9 || !slices.EqualFunc(f.Users[0].Recovery, r.read(root.ID).Recovery, slices.Equal) {
		t.Errorf("%+v %v", f, err)
	}
}
