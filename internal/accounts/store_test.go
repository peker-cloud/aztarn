// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var t0 = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// broken is a state directory that cannot be written while full is set.
type broken struct {
	state.State
	full bool
}

func (b *broken) WriteSecret(name string, data []byte) error {
	if b.full {
		return errors.New("disk full")
	}
	return b.State.WriteSecret(name, data)
}

type rig struct {
	*Store
	t      *testing.T
	dir    string
	st     *broken
	clk    *clock.Fake
	reg    *metrics.Registry
	cfg    config.SignIn
	ends   []string
	firsts []string
	refuse error // of the record of the first administrator
}

func newRig(t testing.TB) *rig {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{dir: dir, st: &broken{State: st}, clk: clock.NewFake(t0), reg: metrics.New(), cfg: config.Defaults().SignIn}
	r.t, _ = t.(*testing.T)
	r.open()
	return r
}

// quick stands in for argon2id, which would take most of the time of the
// tests.
func quick(password, salt []byte, _, _ uint32, _ uint8, _ uint32) []byte {
	sum := sha256.Sum256(append(slices.Clone(salt), password...))
	return sum[:]
}

func (r *rig) open() {
	r.Store = Open(Options{State: r.st, Config: func() config.SignIn { return r.cfg }, Clock: r.clk, Metrics: r.reg, FirstAdmin: func(u User) error {
		r.firsts = append(r.firsts, u.Name)
		return r.refuse
	}})
	r.hash.work = quick
	for _, kind := range []string{access.EndedStreams, access.EndedDeepSearches, access.EndedSessions, access.EndedSaved} {
		r.OnEnd(kind, func(id string, why access.TokenState) int {
			u, err := r.User(id)
			if err == nil {
				id = u.Name
			}
			r.ends = append(r.ends, id+" "+kind+" "+string(why))
			return 1
		})
	}
}

func (r *rig) file() string { return filepath.Join(r.dir, state.FileAccounts) }

func (r *rig) ended(name string, want ...string) {
	r.t.Helper()
	slices.Sort(r.ends)
	slices.Sort(want)
	if !slices.Equal(r.ends, want) {
		r.t.Errorf("%s: ended %q, want %q", name, r.ends, want)
	}
	r.ends = nil
}

func is(t *testing.T, name string, err error, c errcode.Code) {
	t.Helper()
	if !errcode.Is(err, c) {
		t.Errorf("%s: %v, want %s", name, err, c.ID())
	}
}

// person makes an account whose password is "the password of NAME".
func (r *rig) person(name string, roles ...string) Entry {
	r.t.Helper()
	u, _, err := r.CreateUser(r.t.Context(), By{}, UserValues{Name: name, Roles: roles}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.ChoosePassword(r.t.Context(), u.ID, "the password of "+name, nil); err != nil {
		r.t.Fatal(err)
	}
	r.ends = nil
	return r.read(u.ID)
}

func (r *rig) read(id string) Entry {
	r.t.Helper()
	u, err := r.User(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

// enrol gives an account a second factor, and returns its secret and codes.
func (r *rig) enrol(id string) ([]byte, []string) {
	r.t.Helper()
	if _, err := r.Enrolment("s", id); err != nil {
		r.t.Fatal(err)
	}
	secret := r.Store.enrol["s"].secret
	codes, err := r.Enrol("s", id, codeOf(secret, r.clk.Now().Unix()/period), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return secret, codes
}

// admin is an administrator that is ready.
func (r *rig) admin(name string) Entry {
	r.t.Helper()
	u := r.person(name, RoleAdmin)
	r.enrol(u.ID)
	return r.read(u.ID)
}

func (r *rig) by(u Entry) By {
	r.t.Helper()
	who, ok := r.Identity(u.ID)
	if !ok {
		r.t.Fatal(u.Name, "has no identity")
	}
	return By{Who: who}
}

// Requirements: 008/FR-008, 008/FR-015, 008/FR-026
func TestAccountIsKeptWhole(t *testing.T) {
	r := newRig(t)
	ann := r.admin("ann")
	r.clk.Advance(time.Minute)
	role, err := r.CreateRole(r.by(ann), RoleValues{Name: "Carrier support", Permissions: []access.Permission{access.ManageCorrelation, access.ViewCalls}}, func(ChangedRole) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	bob, one, err := r.CreateUser(t.Context(), r.by(ann), UserValues{Name: "Bob.B-1_x@example.com", DisplayName: "Bob B", Roles: []string{role.ID, RoleViewer, role.ID}, Limits: Limits{Nodes: []string{"edge-2", "edge-1", "edge-2"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(r.file())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{one, "the password of ann"} {
		if strings.Contains(string(b), secret) {
			t.Error("a password is in the file")
		}
	}
	r.Entered(ann.ID)
	r.writeUse()
	before, roles := r.Users(), r.Roles()
	r.open()
	if err := r.Unreadable(); err != nil {
		t.Fatal(err)
	}
	was, _ := json.Marshal(before)
	now, _ := json.Marshal(r.Users())
	if string(was) != string(now) {
		t.Errorf("after a start:\n%s\nwant\n%s", now, was)
	}
	if got := r.Roles(); len(got) != len(roles) || got[4].Name != "Carrier support" || !slices.Equal(got[4].Permissions, []access.Permission{access.ViewCalls, access.ManageCorrelation}) {
		t.Errorf("%+v", got)
	}
	x := r.read(bob.ID)
	if x.State != Active || x.Kind != Local || !x.MustChange || x.PasswordUntil == nil || !x.PasswordUntil.Equal(t0.Add(time.Minute+24*time.Hour)) || !slices.Equal(x.Limits.Nodes, []string{"edge-1", "edge-2"}) || len(x.Roles) != 2 || x.Pending != StepPassword {
		t.Errorf("%+v", x)
	}
	if at := r.read(ann.ID).LastSignInAt; at == nil || !at.Equal(t0.Add(time.Minute)) {
		t.Errorf("last sign-in: %v", at)
	}
	if n := r.reg.Gauge("collector_users", "active").Value(); n != 2 {
		t.Errorf("%v active accounts are measured", n)
	}
	for _, n := range []string{"", "with space", strings.Repeat("a", 65), "a/b", "line\nbreak", "<b>"} {
		_, _, err := r.CreateUser(t.Context(), By{}, UserValues{Name: n}, nil)
		is(t, fmt.Sprintf("name %q", n), err, errcode.AccountNameInvalid)
	}
	_, _, err = r.CreateUser(t.Context(), By{}, UserValues{Name: "ANN"}, nil)
	is(t, "the same name", err, errcode.AccountNameInvalid)
	if n, err := r.Named("BOB.b-1_X@example.com"); err != nil || n.ID != bob.ID {
		t.Errorf("by name: %v", err)
	}
}

// A change is made whole or not at all, and never without its record.
//
// Requirements: 008/FR-012, 008/FR-015
func TestChangeIsWhole(t *testing.T) {
	r := newRig(t)
	ann, bob := r.admin("ann"), r.person("bob", RoleViewer)
	was, _ := os.ReadFile(r.file())
	same := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
		now, _ := os.ReadFile(r.file())
		if x := r.read(bob.ID); string(was) != string(now) || x.State != Active || x.Version != bob.Version || r.Count() != 2 {
			t.Errorf("%s left something", name)
		}
		r.ended(name)
	}
	r.st.full = true
	_, _, err := r.SetState(r.by(ann), bob.ID, Disabled, nil)
	same("a full disk", err)
	_, _, err = r.CreateUser(t.Context(), r.by(ann), UserValues{Name: "carl"}, nil)
	same("a full disk at creation", err)
	r.st.full = false
	no := func(Changed) error { return errcode.New(errcode.CollectorAuditUnwritable, "x") }
	_, _, err = r.SetState(r.by(ann), bob.ID, Disabled, no)
	same("no record", err)
	is(t, "no record", err, errcode.CollectorAuditUnwritable)
	_, _, err = r.ResetPassword(t.Context(), r.by(ann), bob.ID, no)
	same("no record of a password", err)
	if _, _, err := r.SetState(r.by(ann), bob.ID, Disabled, func(c Changed) error {
		if c.Before.State != Active || c.After.State != Disabled {
			t.Errorf("recorded %+v", c)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.ended("disabled", "bob streams disabled", "bob deep_searches disabled", "bob sessions disabled", "bob saved_searches disabled")
}

// Two administrators who read the same version: the second one is told.
//
// Requirements: 008/FR-008
func TestTwoChangesFromOneVersion(t *testing.T) {
	r := newRig(t)
	ann, bob := r.admin("ann"), r.person("bob", RoleViewer)
	v := UserValues{Name: "bob", Roles: []string{RoleOperator}}
	if _, _, err := r.ChangeUser(r.by(ann), bob.ID, bob.Version, v, Active, nil); err != nil {
		t.Fatal(err)
	}
	_, _, err := r.ChangeUser(r.by(ann), bob.ID, bob.Version, UserValues{Name: "bob"}, Active, nil)
	is(t, "account", err, errcode.AccountChanged)
	ok := func(ChangedRole) error { return nil }
	role, err := r.CreateRole(r.by(ann), RoleValues{Name: "one", Permissions: []access.Permission{access.ViewCalls}}, ok)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.ChangeRole(r.by(ann), role.ID, 1, RoleValues{Name: "two", Permissions: role.Permissions}, ok); err != nil {
		t.Fatal(err)
	}
	_, _, err = r.ChangeRole(r.by(ann), role.ID, 1, RoleValues{Name: "three", Permissions: role.Permissions}, ok)
	is(t, "role", err, errcode.AccountChanged)
	if got := r.read(bob.ID); !slices.Equal(got.Roles, []string{RoleOperator}) {
		t.Errorf("%v", got.Roles)
	}
}

// A damaged file does not stop the collector: nobody signs in with an
// account, tokens open only the monitoring screen, and the file stays.
//
// Requirements: 008/FR-015, 008/FR-016
func TestDamagedFile(t *testing.T) {
	r := newRig(t)
	ann := r.admin("ann")
	good, _ := os.ReadFile(r.file())
	for name, b := range map[string]string{
		"cut": string(good[:len(good)/2]), "empty": "", "newer": `{"format":2}`, "other": `[]`, "unknown field": `{"format":1,"token_sign_in":"always","x":1}`,
		"twice": strings.Replace(string(good), `"users": [`, `"users": [`+strings.TrimSuffix(strings.SplitAfterN(string(good), "\n  },", 2)[0], ",")+`,`, 1),
		"hash":  strings.Replace(string(good), "m=19456", "m=99999999", 1),
	} {
		if err := os.WriteFile(r.file(), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
		r.open()
		if r.Unreadable() == nil {
			t.Errorf("%s: it was read", name)
			continue
		}
		_, err := r.SignIn(t.Context(), "ann", "the password of ann")
		is(t, name, err, errcode.AccountsUnreadable)
		_, _, err = r.CreateAdmin(t.Context(), By{}, "eve", nil)
		is(t, name+", a change", err, errcode.AccountsUnreadable)
		if _, ok := r.Identity(ann.ID); ok || r.TokensOpenAll() {
			t.Errorf("%s: somebody enters", name)
		}
		if now, _ := os.ReadFile(r.file()); string(now) != b {
			t.Errorf("%s: the file was written", name)
		}
	}
}

// Requirements: 008/FR-026
func TestBoundsOfAccounts(t *testing.T) {
	r := newRig(t)
	ann := r.admin("ann")
	f := r.now.Load().file
	f.Users = slices.Clone(f.Users)
	for i := len(f.Users); i < MaxUsers; i++ {
		u := ann.copy()
		u.ID, u.Name, u.Roles = fmt.Sprintf("%016x", i), fmt.Sprintf("person-%d", i), nil
		f.Users = append(f.Users, u)
	}
	for i := range MaxRoles - 1 {
		f.Roles = append(f.Roles, &Role{ID: fmt.Sprintf("%016x", i), Name: fmt.Sprintf("role %d", i), Permissions: []access.Permission{access.ViewCalls}, Version: 1})
	}
	k, err := compile(&f)
	if err != nil {
		t.Fatal(err)
	}
	r.now.Store(k)
	_, _, err = r.CreateUser(t.Context(), By{}, UserValues{Name: "one-more"}, nil)
	is(t, "one account more", err, errcode.AccountsLimit)
	ok := func(ChangedRole) error { return nil }
	v := RoleValues{Name: "last", Permissions: []access.Permission{access.ViewCalls}}
	if _, err := r.CreateRole(By{}, v, ok); err != nil {
		t.Error(err)
	}
	v.Name = "one more"
	_, err = r.CreateRole(By{}, v, ok)
	is(t, "one role more", err, errcode.AccountsLimit)
	if st, err := os.Stat(r.file()); err != nil || st.Size() > 4<<20 {
		t.Errorf("%v: %d bytes", err, st.Size())
	}
}

// Requirements: 008/FR-026, 008/FR-029
func TestIDsOfDeletedAccountsAreKept(t *testing.T) {
	r := newRig(t)
	ann, bob := r.admin("ann"), r.person("bob")
	_, err := r.DeleteUser(bob.ID, nil)
	is(t, "an active account", err, errcode.DisableFirst)
	if _, _, err := r.SetState(r.by(ann), bob.ID, Disabled, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Identity(bob.ID); ok {
		t.Error("a disabled account has an identity")
	}
	r.ends = nil
	if _, err := r.DeleteUser(bob.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.ended("deleted", bob.ID+" streams deleted", bob.ID+" deep_searches deleted", bob.ID+" sessions deleted", bob.ID+" saved_searches deleted")
	next := r.person("bob")
	if next.ID == bob.ID {
		t.Error("the ID is used again")
	}
	if g := r.now.Load().Gone; len(g) != 1 || g[0].ID != bob.ID || g[0].Name != "bob" {
		t.Errorf("%+v", g)
	}
	r.clk.Advance(goneFor)
	r.person("carl")
	if g := r.now.Load().Gone; len(g) != 0 {
		t.Errorf("after a year: %+v", g)
	}
}

// Requirements: 008/FR-015
func FuzzAccounts(f *testing.F) {
	r := newRig(f)
	h := (&passwordHash{time: 2, memory: hashMemory, threads: 1, salt: make([]byte, 16), sum: make([]byte, 32)}).String()
	f.Add([]byte(`{"format":1,"token_sign_in":"always","users":[{"id":"0011223344556677","name":"a","kind":"local","state":"active","roles":["admin"],"password":"` + h + `","version":1,"created_at":"2026-12-23T00:00:00Z","changed_at":"2026-12-23T00:00:00Z"}]}`))
	f.Add([]byte(`{"format":1,"token_sign_in":"monitoring","roles":[{"id":"0011223344556677","name":"x","permissions":["calls.view"],"version":1}],"mappings":[{"id":"0011223344556677","provider":"p","group":"g","roles":["viewer"],"version":1}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if r.st.State.WriteSecret(state.FileAccounts, b) != nil {
			t.Skip()
		}
		r.open()
		for _, u := range r.Users() {
			if who, ok := r.Identity(u.ID); ok && (u.State != Active || u.Pending != "") {
				t.Errorf("%+v enters", who)
			} else if ok && !who.Scope.All() && slices.ContainsFunc(who.Permissions, access.OfInstallation) {
				t.Errorf("%+v acts on the whole installation", who)
			}
		}
	})
}
