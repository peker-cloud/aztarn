// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Requirements: 008/FR-001
func TestPasswordIsHashedWithItsParameters(t *testing.T) {
	r := newRig(t)
	r.hash.work = argon2.IDKey
	u := r.person("ann")
	h := r.read(u.ID).Password
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal(h)
	}
	p, err := parseHash(h)
	if err != nil || len(p.salt) != 16 || len(p.sum) != 32 || p.String() != h || p.old() {
		t.Errorf("%+v %v", p, err)
	}
	if x, err := r.SignIn(t.Context(), "ann", "the password of ann"); err != nil || x.Step != "" {
		t.Errorf("%+v %v", x, err)
	}
	if other := r.person("bob"); strings.Split(r.read(other.ID).Password, "$")[4] == strings.Split(h, "$")[4] {
		t.Error("two accounts have one salt")
	}
	// A vector of the reference implementation, so that a password is still
	// right after a change of the library.
	want, _ := base64.RawStdEncoding.DecodeString("CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc")
	if got := argon2.IDKey([]byte("password"), []byte("somesalt"), 2, 64<<10, 1, 32); string(got) != string(want) {
		t.Errorf("%x", got)
	}
}

// Requirements: 008/FR-001
func TestPasswordIsHashedAgainWhenTheParametersGrow(t *testing.T) {
	r := newRig(t)
	u := r.person("ann")
	old := &passwordHash{time: 1, memory: 1 << 10, threads: 1, salt: make([]byte, 16)}
	old.sum = quick([]byte("the password of ann"), old.salt, 0, 0, 0, 0)
	if _, err := r.change(func(e *edit) error { x, err := e.user(u.ID); x.Password = old.String(); return err }); err != nil {
		t.Fatal(err)
	}
	was := r.read(u.ID)
	if _, err := r.SignIn(t.Context(), "ann", "another password"); err == nil {
		t.Error("another password enters")
	}
	if r.read(u.ID).Password != was.Password {
		t.Error("a wrong password was written")
	}
	if _, err := r.SignIn(t.Context(), "ann", "the password of ann"); err != nil {
		t.Fatal(err)
	}
	if now := r.read(u.ID); now.Password == was.Password || !strings.Contains(now.Password, "m=19456,t=2") || now.Generation != was.Generation || now.Version != was.Version {
		t.Errorf("%+v", now.User)
	}
	if _, err := r.SignIn(t.Context(), "ann", "the password of ann"); err != nil {
		t.Error(err)
	}
}

// Requirements: 008/FR-001
func TestPasswordsThatAreNotAccepted(t *testing.T) {
	for _, c := range []struct{ name, password, why string }{
		{"ann", "elevenchars", i18n.Key("accounts.password.short")},
		{"ann", "ñandú-ñandú", i18n.Key("accounts.password.short")}, // 11 characters, more bytes
		{"ann", "twelve chars", ""},
		{"ann", "correct horse battery staple", ""},
		{"ann", "ñandú y mate", ""},
		{"ann", "password1234", i18n.Key("accounts.password.common")},
		{"ann", "QwertyUiop123", i18n.Key("accounts.password.common")},
		{"ann", "zzzzzzzzzzzzzzzz", i18n.Key("accounts.password.repeats")},
		{"ann", "xy7qxy7qxy7qxy", i18n.Key("accounts.password.repeats")},
		{"maria.lopez.1", "Maria.Lopez.1", i18n.Key("accounts.password.name")},
		{"maria", "maria2026maria", i18n.Key("accounts.password.name")},
		{"ann", strings.Repeat("a long one ", 100), i18n.Key("accounts.password.long")},
		{"ann", "not text \xff\xfe here", i18n.Key("accounts.password.text")},
	} {
		err := CheckPassword(c.name, c.password)
		if c.why == "" {
			if err != nil {
				t.Errorf("%q: %v", c.password, err)
			}
			continue
		}
		if !errcode.Is(err, errcode.PasswordNotAccepted) || !strings.Contains(err.Error(), strings.SplitN(strings.SplitN(i18n.English(c.why), "%", 2)[0], "has fewer", 2)[0]) {
			t.Errorf("%q: %v", c.password, err)
		} else if strings.Contains(err.Error(), c.password) {
			t.Errorf("the message has the password: %v", err)
		}
	}
	for range 100 {
		if err := CheckPassword("ann", oneTime()); err != nil || len(oneTime()) != 24 {
			t.Fatalf("a one-time password: %v", err)
		}
	}
}

// Two at a time, and 100 that wait for 5 seconds (SC-008).
//
// Requirements: 008/FR-001
func TestWorkOfPasswordsIsBounded(t *testing.T) {
	r := newRig(t)
	r.person("ann")
	var running, most atomic.Int64
	enter, leave := make(chan struct{}, 200), make(chan struct{})
	r.hash.work = func(p, s []byte, a, b uint32, c uint8, d uint32) []byte {
		n := running.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		enter <- struct{}{}
		<-leave
		running.Add(-1)
		return quick(p, s, a, b, c, d)
	}
	results := make(chan error, 200)
	var all sync.WaitGroup
	ask := func() {
		all.Go(func() {
			_, err := r.SignIn(context.Background(), "ann", "the password of ann")
			results <- err
		})
	}
	for range hashesAtOnce {
		ask()
	}
	<-enter
	<-enter
	for range hashesInLine {
		ask()
	}
	for r.hash.waiting.Load() < hashesInLine {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep waits for another goroutine or program
	}
	_, err := r.SignIn(t.Context(), "ann", "the password of ann")
	is(t, "one more", err, errcode.SignInBusy)
	r.clk.Advance(hashWait)
	for range hashesInLine {
		is(t, "after 5 seconds", <-results, errcode.SignInBusy)
	}
	close(leave)
	all.Wait()
	for range hashesAtOnce {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if most.Load() != hashesAtOnce {
		t.Errorf("%d at once", most.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	r.hash.slots <- struct{}{}
	r.hash.slots <- struct{}{}
	cancel()
	if _, err := r.SignIn(ctx, "ann", "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("somebody who left: %v", err)
	}
}

// Whatever is wrong, the work and the answer are the same.
//
// Requirements: 008/FR-005
func TestRefusalsDoTheSameWork(t *testing.T) {
	r := newRig(t)
	ann, off := r.admin("ann"), r.person("off")
	if _, _, err := r.SetState(r.by(ann), off.ID, Disabled, nil); err != nil {
		t.Fatal(err)
	}
	late, one, err := r.CreateUser(t.Context(), By{}, UserValues{Name: "late"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.addProvider("remote")
	r.clk.Advance(24 * time.Hour)
	var work []string
	r.hash.work = func(p, s []byte, tm, m uint32, th uint8, n uint32) []byte {
		work = append(work, (&passwordHash{time: tm, memory: m, threads: th}).String())
		return quick(p, s, tm, m, th, n)
	}
	texts := map[string]bool{}
	for name, c := range map[string]struct{ user, password string }{
		"wrong password": {"ann", "x"}, "no such account": {"nobody", "x"}, "disabled": {"off", "the password of off"}, "expired": {"late", one},
		"of a provider": {"remote", "x"}, "empty": {"ann", ""}, "not a name": {"a b", "x"}, "very long": {"ann", strings.Repeat("a", 1<<20)},
	} {
		work = nil
		x, err := r.SignIn(t.Context(), c.user, c.password)
		is(t, name, err, errcode.AccountRefused)
		if len(work) != 1 || !strings.Contains(work[0], "m=19456,t=2,p=1") {
			t.Errorf("%s: the work was %v", name, work)
		}
		if known := name != "no such account" && name != "not a name" && name != "of a provider"; known != (x.User != nil) {
			t.Errorf("%s: the account is %v", name, x.User)
		}
		texts[err.Error()] = true
	}
	if len(texts) != 1 {
		t.Errorf("the answers differ: %v", texts)
	}
	if err := r.Verify(t.Context(), late.ID, "x"); !errcode.Is(err, errcode.AccountRefused) {
		t.Error(err)
	}
}

func (r *rig) addProvider(name string) string {
	r.t.Helper()
	id := newID()
	if _, err := r.change(func(e *edit) error {
		e.Users = append(e.Users, &User{ID: id, Name: name, Kind: Provider, Provider: "company", Subject: "s-" + name, State: Active, Roles: []string{RoleViewer}, Version: 1, CreatedAt: e.at, ChangedAt: e.at, GroupsCheckedAt: &e.at})
		return nil
	}); err != nil {
		r.t.Fatal(err)
	}
	return id
}
