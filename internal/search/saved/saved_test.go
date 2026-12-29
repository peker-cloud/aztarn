// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package saved

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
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
	t     *testing.T
	st    *broken
	path  string
	clk   *clock.Fake
	ended map[string]bool // expired or gone
	scope map[string]access.Scope
	gone  map[string]bool
	most  int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, st: &broken{State: st}, path: filepath.Join(dir, state.FileSavedSearches), clk: clock.NewFake(t0), ended: map[string]bool{}, scope: map[string]access.Scope{}, gone: map[string]bool{}, most: 100}
	r.open()
	return r
}

func (r *rig) open() {
	r.t.Helper()
	var err error
	if r.Store, err = Open(Options{
		State: r.st, MaxPerOwner: func() int { return r.most }, MaxRange: func() time.Duration { return 7 * 24 * time.Hour }, Clock: r.clk,
		Current: func(o access.Ref) (*access.Identity, bool) {
			if x, ok := r.scope[o.ID]; ok {
				return &access.Identity{Kind: o.Kind, ID: o.ID, Scope: x}, !r.ended[o.ID]
			}
			return nil, !r.ended[o.ID]
		},
		Gone: func(o access.Ref) bool { return r.gone[o.ID] },
		Role: func(who *access.Identity, id string) bool {
			return slices.Contains(who.Roles, id) || who.Can(access.ManageUsers) && id != "none"
		},
	}); err != nil {
		r.t.Fatal(err)
	}
}

func token(id string, more ...access.Permission) *access.Identity {
	return &access.Identity{Kind: access.KindToken, ID: id, Name: "name of " + id, Permissions: append([]access.Permission{access.ViewCalls}, more...), Scope: access.Everything()}
}

func day(name string) Values {
	return Values{Name: name, Query: "to:*0142 code:486", Range: query.RangeText{Last: "24h"}}
}

func (r *rig) create(who *access.Identity, v Values) Search {
	r.t.Helper()
	x, err := r.Create(who, v)
	if err != nil {
		r.t.Fatal(err)
	}
	return x
}

func (r *rig) refused(what string, err error, code errcode.Code) {
	r.t.Helper()
	var q *query.Error
	if !errcode.Is(err, code) && (!errors.As(err, &q) || q.Code != code) {
		r.t.Errorf("%s: %v, want %s", what, err, code.ID())
	}
}

func names(l []Search) (out []string) {
	for _, x := range l {
		out = append(out, x.Name)
	}
	return out
}

// Requirements: 004/FR-009
func TestRules(t *testing.T) {
	r := newRig(t)
	a := token("a")
	x := r.create(a, day("busy"))
	if len(x.ID) != 36 || x.Owner != (Owner{access.KindToken, "a", "name of a"}) || x.Shared || x.Version != 1 || !x.CreatedAt.Equal(t0) || !x.UpdatedAt.Equal(t0) || x.Range != (Range{Last: "24h"}) {
		t.Errorf("%+v", x)
	}
	with := func(change func(*Values)) Values { v := day("other"); change(&v); return v }
	for what, tc := range map[string]struct {
		v    Values
		code errcode.Code
	}{
		"no name":           {day(""), errcode.APIRequestInvalid},
		"long name":         {day(strings.Repeat("ñ", 101)), errcode.APIRequestInvalid},
		"spaces":            {day(" x"), errcode.APIRequestInvalid},
		"control character": {day("a\nb"), errcode.APIRequestInvalid},
		"not UTF-8":         {day("a\xff"), errcode.APIRequestInvalid},
		"repeated name":     {day("busy"), errcode.APIRequestInvalid},
		"no range":          {with(func(v *Values) { v.Range = query.RangeText{} }), errcode.APIRequestInvalid},
		"half a range":      {with(func(v *Values) { v.Range = query.RangeText{From: "2026-12-01"} }), errcode.APIRequestInvalid},
		"both ranges":       {with(func(v *Values) { v.Range.From, v.Range.To = "2026-12-01", "2026-12-02" }), errcode.SearchRangeInvalid},
		"long range":        {with(func(v *Values) { v.Range.Last = "8d" }), errcode.SearchRangeTooLong},
		"unknown field":     {with(func(v *Values) { v.Query = "colour:red" }), errcode.QueryUnknownField},
		"deep search":       {with(func(v *Values) { v.Query = "header:X-Campaign" }), errcode.QueryFieldNotHere},
	} {
		_, err := r.Create(a, tc.v)
		r.refused(what, err, tc.code)
	}
	r.create(a, day(strings.Repeat("ñ", 100)))
	r.create(token("b"), day("busy")) // the name is of another owner
	r.create(a, with(func(v *Values) { v.Query, v.Range.Last = "number:1155550142", "30d" }))
	// A fixed range is kept in UTC.
	f := r.create(a, Values{Name: "fixed", Range: query.RangeText{From: "2026-12-01", To: "2026-12-02T06:00", Zone: "America/Argentina/Buenos_Aires"}})
	if f.Range.Last != "" || f.Range.From.Format(time.RFC3339) != "2026-12-01T03:00:00Z" || f.Range.To.Format(time.RFC3339) != "2026-12-02T09:00:00Z" {
		t.Errorf("%+v", f.Range)
	}
	// Everything is there after a restart.
	before := r.List(a)
	r.open()
	if after := r.List(a); len(after) != 4 || fmt.Sprint(names(after)) != fmt.Sprint(names(before)) || !after[1].Range.equal(before[1].Range) {
		t.Errorf("%+v", after)
	}
	if g, err := r.Get(a, x.ID); err != nil || !reflect.DeepEqual(g, x) {
		t.Errorf("%+v %v", g, err)
	}
}

// Requirements: 004/FR-009
func TestVisibilityAndOwner(t *testing.T) {
	r := newRig(t)
	a, b, admin := token("a"), token("b"), token("admin", access.ManageSettings)
	private := r.create(a, day("private"))
	v := day("Shared")
	v.Shared = true
	shared := r.create(a, v)
	r.create(b, day("mine"))
	for who, want := range map[*access.Identity]string{a: "[private Shared]", b: "[mine Shared]", admin: "[Shared]"} {
		if got := fmt.Sprint(names(r.List(who))); got != want {
			t.Errorf("%s: %s", who.ID, got)
		}
	}
	for _, who := range []*access.Identity{b, admin} {
		_, err := r.Get(who, private.ID)
		r.refused("read a private one", err, errcode.APINotFound)
		_, err = r.Change(who, private.ID, 1, v)
		r.refused("change a private one", err, errcode.APINotFound)
		_, err = r.Delete(who, private.ID)
		r.refused("delete a private one", err, errcode.APINotFound)
		if _, err = r.Change(who, shared.ID, 1, v); !errors.Is(err, ErrNotOwner) {
			t.Errorf("change the one of another: %v", err)
		}
		if _, err = r.Delete(who, shared.ID); !errors.Is(err, ErrNotOwner) {
			t.Errorf("delete the one of another: %v", err)
		}
	}
	_, err := r.Get(a, "x")
	r.refused("unknown", err, errcode.APINotFound)
	if _, err := r.Delete(a, private.ID); err != nil || fmt.Sprint(names(r.List(a))) != "[Shared]" {
		t.Errorf("%v %v", err, names(r.List(a)))
	}
}

// Requirements: 004/FR-009
func TestChange(t *testing.T) {
	r := newRig(t)
	a := token("a")
	x := r.create(a, day("one"))
	r.create(a, day("two"))
	r.clk.Advance(time.Hour)
	v := day("uno")
	v.Shared = true
	y, err := r.Change(a, x.ID, 1, v)
	if err != nil || y.Version != 2 || y.Name != "uno" || !y.Shared || !y.CreatedAt.Equal(t0) || !y.UpdatedAt.Equal(t0.Add(time.Hour)) || y.ID != x.ID {
		t.Errorf("%+v %v", y, err)
	}
	_, err = r.Change(a, x.ID, 1, day("late"))
	r.refused("over another change", err, errcode.SavedSearchChanged)
	_, err = r.Change(a, x.ID, 2, day("two"))
	r.refused("name of another", err, errcode.APIRequestInvalid)
	v.Query = "code:"
	_, err = r.Change(a, x.ID, 2, v)
	r.refused("query", err, errcode.QueryInvalid)
	r.st.full = true
	if _, err = r.Change(a, x.ID, 2, day("full")); err == nil {
		t.Error("a change that is not written was accepted")
	}
	if _, err = r.Create(a, day("full")); err == nil {
		t.Error("a search that is not written was accepted")
	}
	if _, err = r.Delete(a, x.ID); err == nil {
		t.Error("a deletion that is not written was accepted")
	}
	if g, err := r.Get(a, x.ID); err != nil || !reflect.DeepEqual(g, y) || len(r.List(a)) != 2 {
		t.Errorf("%+v %v", g, err)
	}
}

// Requirements: 004/FR-009
func TestLimits(t *testing.T) {
	r := newRig(t)
	r.most = 3
	a := token("a")
	for i := range 3 {
		r.create(a, day(fmt.Sprint(i)))
	}
	_, err := r.Create(a, day("more"))
	r.refused("per owner", err, errcode.SavedSearchLimit)
	r.create(token("b"), day("more"))
	// The total. Writing the file for each one would take long.
	all := slices.Clone(r.all)
	for len(all) < MaxTotal-1 {
		x := all[0]
		x.ID, x.Owner.ID = fmt.Sprint(len(all)), fmt.Sprint(len(all))
		all = append(all, x)
	}
	r.all = all
	r.create(token("b"), day("the last"))
	_, err = r.Create(token("b"), day("one more"))
	r.refused("total", err, errcode.SavedSearchLimit)
}

// Requirements: 004/FR-025
func TestQueryOfAnotherVersion(t *testing.T) {
	r := newRig(t)
	a := token("a")
	x := r.create(a, day("old"))
	if err := r.Check(&x); err != nil {
		t.Error(err)
	}
	b, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.path, []byte(strings.Replace(string(b), x.Query, "colour:red code:486", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	r.open()
	l := r.List(a)
	if len(l) != 1 || l[0].Query != "colour:red code:486" {
		t.Fatalf("%+v", l)
	}
	r.refused("check", r.Check(&l[0]), errcode.QueryUnknownField)
	// It can be renamed and shared as it is, and corrected.
	v := day("renamed")
	v.Query, v.Shared = l[0].Query, true
	if y, err := r.Change(a, x.ID, 1, v); err != nil || y.Query != v.Query || !y.Shared {
		t.Errorf("%+v %v", y, err)
	}
	v.Query = "colour:blue"
	_, err = r.Change(a, x.ID, 2, v)
	r.refused("another query", err, errcode.QueryUnknownField)
	if _, err := r.Change(a, x.ID, 2, day("renamed")); err != nil {
		t.Error(err)
	}
	// A file that is not one of saved searches is not replaced.
	if err := os.WriteFile(r.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(r.o); err == nil || !strings.Contains(err.Error(), state.FileSavedSearches) {
		t.Errorf("a damaged file: %v", err)
	}
}

// Requirements: 004/FR-009, 005/FR-032
func TestEndOfTheOwner(t *testing.T) {
	r := newRig(t)
	a, b, admin := token("a"), token("b"), token("admin", access.ManageSettings)
	limited := token("limited", access.ManageSettings)
	var err error
	if limited.Scope, err = access.Nodes("edge-a"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []*access.Identity{a, b} {
		r.create(who, day("private"))
		v := day("shared by " + who.ID)
		v.Shared = true
		r.create(who, v)
	}
	// While it is expired its searches wait for the renewal.
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenExpired) + r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRenewed); n != 0 {
		t.Errorf("%d deleted by an expiry", n)
	}
	r.ended["a"], r.gone["a"] = true, true
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRevoked); n != 1 {
		t.Errorf("%d deleted", n)
	}
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRevoked); n != 0 {
		t.Errorf("%d deleted again", n)
	}
	_, err = r.Create(a, day("after the end"))
	r.refused("a token that ended", err, errcode.APIUnauthenticated)
	// b expires while the collector is stopped, and is no longer listed later.
	r.ended["b"] = true
	r.open()
	if l := names(r.List(b)); fmt.Sprint(l) != "[private shared by a shared by b]" {
		t.Errorf("after an expiry: %v", l)
	}
	r.gone["b"] = true
	r.open()
	var kept []Search
	file, err := os.ReadFile(r.path)
	if err != nil || json.Unmarshal(file, &kept) != nil || fmt.Sprint(names(kept)) != "[shared by a shared by b]" {
		t.Errorf("%s %v", file, err)
	}
	for _, who := range []*access.Identity{token("c"), limited} {
		if _, err := r.Delete(who, kept[0].ID); !errors.Is(err, ErrNotOwner) {
			t.Errorf("%s: %v", who.ID, err)
		}
	}
	if _, err := r.Change(admin, kept[0].ID, 1, day("x")); !errors.Is(err, ErrNotOwner) {
		t.Errorf("an administrator changed it: %v", err)
	}
	if _, err := r.Delete(admin, kept[0].ID); err != nil || len(r.List(admin)) != 1 {
		t.Errorf("%v", err)
	}
	// What cannot be written is gone all the same.
	c := token("c")
	r.create(c, day("private"))
	r.st.full, r.ended["c"] = true, true
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "c"}, access.TokenForgotten); n != 1 || len(r.List(c)) != 1 {
		t.Errorf("%d, %v", n, names(r.List(c)))
	}
}

func person(id string, roles ...string) *access.Identity {
	return &access.Identity{Kind: access.KindUser, ID: id, Name: id, Permissions: []access.Permission{access.ViewCalls}, Scope: access.Everything(), Roles: roles}
}

// Requirements: 008/FR-023
func TestSharedWithRoles(t *testing.T) {
	r := newRig(t)
	ann, ben, cat, admin := person("ann", "first", "second"), person("ben", "second"), person("cat", "third"), person("admin", "all")
	admin.Permissions = append(admin.Permissions, access.ManageUsers)
	v := day("ours")
	v.Roles = []string{"second", "first", "second"}
	x := r.create(ann, v)
	if fmt.Sprint(x.Roles) != "[first second]" || x.Shared {
		t.Errorf("%+v", x)
	}
	for who, want := range map[*access.Identity]int{ann: 1, ben: 1, cat: 0, admin: 0, token("first"): 0} {
		if got := len(r.List(who)); got != want {
			t.Errorf("%s sees %d", who.ID, got)
		}
	}
	_, err := r.Get(cat, x.ID)
	r.refused("of other roles", err, errcode.APINotFound)
	if _, err := r.Change(ben, x.ID, 1, v); !errors.Is(err, ErrNotOwner) {
		t.Errorf("another changes it: %v", err)
	}
	// A role of others is refused as one that does not exist.
	v.Name, v.Roles = "x", []string{"third"}
	_, theirs := r.Create(ann, v)
	v.Roles = []string{"none"}
	_, unknown := r.Create(ann, v)
	r.refused("the role of others", theirs, errcode.APIRequestInvalid)
	if theirs.Error() != unknown.Error() {
		t.Errorf("%v, and %v", theirs, unknown)
	}
	if _, err := r.Create(admin, v); err == nil {
		t.Error("an administrator shared with a role that does not exist")
	}
	v.Roles = []string{"third"}
	r.create(admin, v)
	if len(r.List(cat)) != 1 {
		t.Error("not shared with the role of others")
	}
	v.Roles = nil
	for i := range MaxRoles + 1 {
		v.Roles = append(v.Roles, fmt.Sprint(i))
	}
	_, err = r.Create(admin, v)
	r.refused("too many", err, errcode.APIRequestInvalid)

	// Who loses a role loses its searches, and the owner can still change
	// the ones that have it.
	ben.Roles = nil
	if len(r.List(ben)) != 0 {
		t.Error("without the role it is still seen")
	}
	ann.Roles = []string{"first"}
	v = day("renamed")
	v.Roles = x.Roles
	if x, err = r.Change(ann, x.ID, 1, v); err != nil || len(x.Roles) != 2 {
		t.Errorf("%+v %v", x, err)
	}
	r.WithoutRole("first")
	r.open()
	if x, err = r.Get(ann, x.ID); err != nil || fmt.Sprint(x.Roles) != "[second]" || x.Version != 3 {
		t.Errorf("%+v %v", x, err)
	}
	// Shared with nobody any more, it is private: it goes with its owner.
	r.WithoutRole("second")
	if n := r.EndOf(ann.Ref(), access.TokenRevoked); n != 1 {
		t.Errorf("%d deleted", n)
	}
}

// Requirements: 008/FR-026
func TestPassedOn(t *testing.T) {
	r := newRig(t)
	ann, admin := person("ann", "first"), person("admin")
	long := strings.Repeat("ñ", MaxName)
	r.create(ann, day("private"))
	for _, name := range []string{"ours", long} {
		v := day(name)
		v.Shared = name == "ours"
		v.Roles = []string{"first"}
		r.create(ann, v)
		r.create(admin, day(name))
	}
	r.create(admin, day("ours (2)"))
	r.ended["ann"], r.gone["ann"] = true, true
	if n := r.EndOf(ann.Ref(), access.TokenRevoked); n != 1 {
		t.Errorf("%d deleted", n)
	}
	if n := r.Pass(ann.Ref(), admin); n != 2 {
		t.Errorf("%d passed", n)
	}
	r.open()
	got := names(r.List(admin))
	if want := []string{"ours", "ours (2)", "ours (3)", long, strings.Repeat("ñ", MaxName-4) + " (2)"}; len(got) != 5 || !slices.Contains(got, want[2]) || !slices.Contains(got, want[4]) {
		t.Errorf("%q", got)
	}
	for _, x := range r.List(admin) {
		if x.Owner != (Owner{admin.Kind, admin.ID, admin.Name}) {
			t.Errorf("%+v", x)
		}
		if change, remove := r.May(admin, &x); !change || !remove {
			t.Errorf("%s: %t %t", x.Name, change, remove)
		}
	}
	if len(r.List(person("other", "first"))) != 2 {
		t.Error("those who had them do not have them")
	}
	if n := r.Pass(ann.Ref(), admin); n != 0 {
		t.Errorf("%d passed again", n)
	}
}

// What somebody with limits shares only reaches who sees all that they do.
//
// Requirements: 008/FR-023
func TestReachOfLimits(t *testing.T) {
	r := newRig(t)
	limit := func(tenants ...string) access.Scope {
		s, err := access.Limit(tenants, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s.Named(func(tenant string) (trunks, nodes []string) {
			return []string{"carrier-" + strings.TrimPrefix(tenant, "customer-")}, nil
		})
	}
	person := func(id string, s access.Scope) *access.Identity {
		r.scope[id] = s
		return &access.Identity{Kind: access.KindUser, ID: id, Name: id, Permissions: []access.Permission{access.ViewCalls}, Roles: []string{"viewer"}, Scope: s}
	}
	a, a2, both, b := person("a", limit("customer-a")), person("a2", limit("customer-a")), person("both", limit("customer-a", "customer-b")), person("b", limit("customer-b"))
	root := person("root", access.Everything())
	see := func(when, id, want string) {
		t.Helper()
		got := ""
		for _, who := range []*access.Identity{a, a2, both, b, root} {
			if _, err := r.Get(who, id); err == nil {
				got += who.ID + " "
			} else if !errcode.Is(err, errcode.APINotFound) {
				t.Errorf("%s: %v", when, err)
			}
			if slices.ContainsFunc(r.List(who), func(x Search) bool { return x.ID == id }) != strings.Contains(" "+got, " "+who.ID+" ") {
				t.Errorf("%s: the list of %s says something else", when, who.ID)
			}
		}
		if got != want+" " {
			t.Errorf("%s: %q sees it, want %q", when, got, want)
		}
	}
	values := Values{Name: "mine", Query: "trunk:carrier-a", Range: query.RangeText{Last: "1h"}, Shared: true}
	x, err := r.Create(a, values)
	if err != nil {
		t.Fatal(err)
	}
	see("shared with everybody", x.ID, "a a2 both root")
	values.Shared, values.Roles = false, []string{"viewer"}
	if x, err = r.Change(a, x.ID, x.Version, values); err != nil {
		t.Fatal(err)
	}
	see("shared with a role", x.ID, "a a2 both root")
	r.scope["a"] = limit("customer-a", "customer-b")
	see("its owner has more now", x.ID, "a both root")
	r.scope["a"] = limit("customer-a")

	r.Pass(access.Ref{Kind: access.KindUser, ID: "a"}, root)
	r.ended["a"] = true
	r.open()
	see("passed on", x.ID, "a a2 both root")
	if x, err = r.Get(root, x.ID); err != nil {
		t.Fatal(err)
	}
	values.Name = "renamed"
	if x, err = r.Change(root, x.ID, x.Version, values); err != nil {
		t.Fatal(err)
	}
	see("renamed by who has no limit", x.ID, "a a2 both root")
	values.Query = "code:503"
	if x, err = r.Change(root, x.ID, x.Version, values); err != nil {
		t.Fatal(err)
	}
	see("written again by who has no limit", x.ID, "a a2 both b root")
}

// What a token saves is of its owner, and what it had passes to whoever gets
// it. A token with fewer limits than its owner does not see what names more.
//
// Requirements: 008/FR-011, 008/FR-020, 008/FR-024
func TestSearchesOfAnOwner(t *testing.T) {
	r := newRig(t)
	program := token("t1")
	maria := &access.Identity{Kind: access.KindUser, ID: "u1", Name: "maria", Permissions: []access.Permission{access.ViewCalls}, Scope: access.Everything()}
	r.create(program, day("ours"))
	r.create(program, day("errors"))
	r.create(maria, day("ours"))
	if n := r.Pass(program.Ref(), maria); n != 2 {
		t.Errorf("%d passed", n)
	}
	r.open()
	owned := token("t1")
	owned.Owner = &access.Person{ID: "u1", Name: "maria"}
	want := []string{"errors", "ours", "ours (2)"}
	if got := names(r.List(maria)); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := names(r.List(owned)); !slices.Equal(got, want) {
		t.Errorf("the token sees %q", got)
	}
	x := r.create(owned, day("by the token"))
	if x.Owner != (Owner{access.KindUser, "u1", "maria"}) {
		t.Errorf("%+v", x.Owner)
	}
	if change, remove := r.May(maria, &x); !change || !remove {
		t.Error("it is not of the owner")
	}
	v := day("names")
	v.Query = "trunk:carrier-2"
	r.create(maria, v)
	limited := token("t2")
	limited.Owner = owned.Owner
	var err error
	if limited.Scope, err = access.Limit(nil, []string{"carrier-1"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := names(r.List(limited)); !slices.Equal(got, []string{"by the token", "errors", "ours", "ours (2)"}) {
		t.Errorf("a limited token sees %q", got)
	}
}
