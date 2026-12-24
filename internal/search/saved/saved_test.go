// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package saved

import (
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
	r := &rig{t: t, st: &broken{State: st}, path: filepath.Join(dir, state.FileSavedSearches), clk: clock.NewFake(t0), ended: map[string]bool{}, gone: map[string]bool{}, most: 100}
	r.open()
	return r
}

func (r *rig) open() {
	r.t.Helper()
	var err error
	if r.Store, err = Open(Options{
		State: r.st, MaxPerOwner: func() int { return r.most }, MaxRange: func() time.Duration { return 7 * 24 * time.Hour }, Clock: r.clk,
		Token: func(id string) (*access.Identity, bool) { return nil, !r.ended[id] },
		Gone:  func(id string) bool { return r.gone[id] },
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
	if g, err := r.Get(a, x.ID); err != nil || g != x {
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
	if g, err := r.Get(a, x.ID); err != nil || g != y || len(r.List(a)) != 2 {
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
	if n := r.EndToken("a", access.TokenExpired) + r.EndToken("a", access.TokenRenewed); n != 0 {
		t.Errorf("%d deleted by an expiry", n)
	}
	r.ended["a"], r.gone["a"] = true, true
	if n := r.EndToken("a", access.TokenRevoked); n != 1 {
		t.Errorf("%d deleted", n)
	}
	if n := r.EndToken("a", access.TokenRevoked); n != 0 {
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
	if n := r.EndToken("c", access.TokenForgotten); n != 1 || len(r.List(c)) != 1 {
		t.Errorf("%d, %v", n, names(r.List(c)))
	}
}
