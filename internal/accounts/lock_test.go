// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"fmt"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

func (r *rig) try(name, password string) Signed {
	r.t.Helper()
	x, err := r.SignIn(r.t.Context(), name, password)
	if (err == nil) != (x.Why == "") {
		r.t.Errorf("%s: %+v %v", name, x, err)
	}
	if err != nil {
		is(r.t, name, err, errcode.AccountRefused)
	}
	return x
}

// Requirements: 008/FR-005
func TestWaitsGrow(t *testing.T) {
	for _, name := range []string{"ann", "nobody"} { // the same for both
		r := newRig(t)
		r.person("ann")
		r.person("bob")
		for range freeAttempts {
			if x := r.try(name, "x"); x.Why != Wrong {
				t.Errorf("%+v", x)
			}
		}
		for _, minutes := range []int{1, 2, 4, 8, 15, 15} {
			d := time.Duration(minutes) * time.Minute
			r.clk.Advance(d - time.Second)
			if x := r.try(name, "the password of "+name); x.Why != Limited {
				t.Errorf("%s, a second before %d minutes: %+v", name, minutes, x)
			}
			r.clk.Advance(time.Second)
			if x := r.try(name, "x"); x.Why != Wrong {
				t.Errorf("%s, after %d minutes: %+v", name, minutes, x)
			}
		}
		if x := r.try("bob", "the password of bob"); x.Why != "" {
			t.Errorf("another person: %+v", x)
		}
		r.clk.Advance(15 * time.Minute)
		if x := r.try(name, "the password of "+name); (x.Why == "") != (name == "ann") {
			t.Errorf("%s at last: %+v", name, x)
		}
	}
}

// Requirements: 008/FR-005
func TestWaitsEnd(t *testing.T) {
	r := newRig(t)
	ann := r.admin("ann")
	bob := r.person("bob")
	lock := func() {
		for range freeAttempts {
			r.try("bob", "x")
		}
		if u := r.read(bob.ID); u.LockedUntil == nil || !u.LockedUntil.Equal(r.clk.Now().Add(time.Minute)) {
			t.Errorf("the wait: %v", u.LockedUntil)
		}
	}
	lock()
	if _, ok := r.Identity(bob.ID); !ok {
		t.Error("the open sessions ended")
	}
	told := 0
	record := func(c Changed) error { told++; return nil }
	if ok, err := r.Unlock(bob.ID, record); !ok || err != nil || told != 1 {
		t.Errorf("%t %v, %d records", ok, err, told)
	}
	if ok, _ := r.Unlock(bob.ID, record); ok || told != 1 {
		t.Error("there was nothing to end")
	}
	if x := r.try("bob", "the password of bob"); x.Why != "" {
		t.Errorf("after the unlock: %+v", x)
	}
	lock()
	if _, _, err := r.ResetPassword(t.Context(), r.by(ann), bob.ID, nil); err != nil || r.read(bob.ID).LockedUntil != nil {
		t.Errorf("a new password leaves the wait: %v", err)
	}
	// An hour after the last attempt, the count begins again.
	r.person("carl")
	for range freeAttempts - 1 {
		r.try("carl", "x")
	}
	r.clk.Advance(keepWait)
	r.waits.clean(r.clk.Now())
	if len(r.waits.known) != 0 || r.waits.order.Len() != 0 {
		t.Error("something is kept")
	}
	// The configured maximum.
	r.cfg.LockMax = 0
	for range freeAttempts {
		r.try("carl", "x")
	}
	if u, _ := r.Named("carl"); u.LockedUntil != nil {
		t.Error("the maximum is not that of the configuration")
	}
}

// Inventing names does not end the wait of an account.
//
// Requirements: 008/FR-005, 008/FR-026
func TestInventedNames(t *testing.T) {
	r := newRig(t)
	r.person("ann")
	for range freeAttempts {
		r.try("ann", "x")
		r.try("first", "x")
	}
	for i := range maxOthers {
		r.waits.fail(fmt.Sprint("invented", i), false, r.clk.Now(), time.Minute)
	}
	if x := r.try("ann", "the password of ann"); x.Why != Limited {
		t.Errorf("the account: %+v", x)
	}
	if n := r.waits.order.Len(); n != maxOthers || len(r.waits.others) != n {
		t.Errorf("%d names are kept", n)
	}
	if r.waits.waiting("first", false, r.clk.Now()) {
		t.Error("the oldest name is still there")
	}
}

// Requirements: 008/FR-005
func TestWrongCodesCount(t *testing.T) {
	r := newRig(t)
	u := r.admin("ann")
	secret := u.TOTP.Secret
	r.clk.Advance(5 * time.Minute)
	for range freeAttempts {
		r.try("ann", "the password of ann") // right each time, which clears nothing
		if x, err := r.Code(u.ID, "000000"); err == nil || x.Why != Wrong || x.User == nil {
			t.Errorf("%+v %v", x, err)
		}
	}
	if x := r.try("ann", "the password of ann"); x.Why != Limited {
		t.Errorf("the password: %+v", x)
	}
	if x, err := r.Code(u.ID, codeOf(secret, r.clk.Now().Unix()/period)); err == nil || x.Why != Limited {
		t.Errorf("the code: %+v %v", x, err)
	}
	r.clk.Advance(time.Minute)
	if _, err := r.Code(u.ID, codeOf(secret, r.clk.Now().Unix()/period)); err != nil {
		t.Error(err)
	}
	if r.read(u.ID).LockedUntil != nil || len(r.waits.known) != 0 {
		t.Error("a sign-in leaves the count")
	}
}
