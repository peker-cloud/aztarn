// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

const maria, pedro = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"

// people are the accounts of a test.
type people map[string]Owner

func (p people) put(t *testing.T, id string, l Limits, permissions ...Permission) {
	t.Helper()
	s, err := Limit(l.Tenants, l.Trunks, l.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	p[id] = Owner{Who: &Identity{Kind: KindUser, ID: id, Name: "name of " + id[:1], Permissions: permissions, Roles: []string{"r-" + id[:1]}, Scope: s, Generation: 9}}
}

func (e *tokenEnv) owners() people {
	p := people{}
	e.Owners(func(id string) Owner {
		if o, ok := p[id]; ok {
			return o
		}
		return Owner{Stopped: OwnerDeleted}
	})
	return p
}

// A token does what it and its owner can do, at each request.
//
// Requirements: 008/FR-011, 008/FR-017, 008/FR-024
func TestTokenOfAPerson(t *testing.T) {
	e := newTokens(t)
	p := e.owners()
	p.put(t, maria, Limits{Tenants: []string{"a"}}, ViewCalls, ViewRaw, DeepSearch)
	tok, text := e.make(NewToken{Name: "report", Owner: maria, Permissions: []Permission{ViewCalls, ViewRaw, Acknowledge}, Nodes: []string{"edge-1"}})
	who, ok := e.Authenticate(text)
	if !ok || who.Kind != KindToken || who.ID != tok.ID || who.Owner == nil || *who.Owner != (Person{maria, "name of a"}) || who.Generation != 0 || !slices.Equal(who.Roles, []string{"r-a"}) {
		t.Fatalf("%+v %t", who, ok)
	}
	if !slices.Equal(who.Permissions, []Permission{ViewCalls, ViewRaw}) {
		t.Errorf("it can %v", who.Permissions)
	}
	for _, x := range []struct {
		tenant, node string
		sees         bool
	}{{"a", "edge-1", true}, {"a", "edge-2", false}, {"b", "edge-1", false}} {
		if got := who.Scope.Allows(Places{Tenants: [2]string{x.tenant}, Nodes: []string{x.node}}); got != x.sees {
			t.Errorf("%s on %s: %t", x.tenant, x.node, got)
		}
	}
	if ref, name := who.Holder(); ref != (Ref{KindUser, maria}) || name != "name of a" || who.Ref() != (Ref{KindToken, tok.ID}) {
		t.Errorf("%v %s", ref, name)
	}

	// What the owner loses is lost with the next request, and comes back.
	p.put(t, maria, Limits{}, ViewCalls)
	if who, _ = e.Authenticate(text); !slices.Equal(who.Permissions, []Permission{ViewCalls}) || !who.Scope.Allows(Places{Tenants: [2]string{"b"}, Nodes: []string{"edge-1"}}) {
		t.Errorf("%+v", who)
	}
	for _, why := range []string{OwnerDisabled, OwnerSetup, OwnerUnconfirmed, OwnerUnreadable, OwnerDeleted} {
		p[maria] = Owner{Stopped: why}
		if _, ok := e.Authenticate(text); ok {
			t.Errorf("%s: it goes on", why)
		}
		if _, ok := e.Identity(tok.ID); ok {
			t.Errorf("%s: it goes on for a stream", why)
		}
		if _, ok := e.Used(tok.ID); ok {
			t.Errorf("%s: it goes on for a session", why)
		}
		if who, o := e.Now(tok.ID); who != nil || o.Stopped != why || e.Gone(tok.ID) || e.List(false)[0].State(e.clk.Now()) != TokenValid {
			t.Errorf("%s: %+v %+v", why, who, o)
		}
	}
	p.put(t, maria, Limits{}, ViewCalls, ViewRaw)
	if _, ok := e.Authenticate(text); !ok {
		t.Error("it does not come back with its owner")
	}
	e.reopen() // before anybody says who the owners are
	if _, ok := e.Authenticate(text); ok {
		t.Error("it works without its owner")
	}
	if e.List(true)[0].Owner != maria {
		t.Error("the owner is not kept")
	}
}

// Neither gets more by the other, whatever they have.
//
// Requirements: 008/FR-011, 008/FR-019
func TestTokenNeverHasMore(t *testing.T) {
	e := newTokens(t)
	p := e.owners()
	sets := [][]Permission{{ViewCalls}, {ViewCalls, ViewRaw}, {ViewCalls, ViewRaw, DeepSearch}, {ManageNodes}, {ViewCalls, ManageRules}, Permissions}
	for i, of := range sets {
		p.put(t, maria, Limits{}, of...)
		for j, its := range sets {
			tok, _ := e.make(NewToken{Name: strconv.Itoa(i) + "-" + strconv.Itoa(j), Owner: maria, Permissions: its})
			who, _ := e.Identity(tok.ID)
			for _, x := range Permissions {
				if who.Can(x) != (slices.Contains(of, x) && slices.Contains(its, x)) {
					t.Errorf("a token with %v of somebody with %v: %s is %t", its, of, x, who.Can(x))
				}
			}
			e.revoke(tok.ID)
		}
	}
}

// Requirements: 008/FR-011
func TestTokensOfOnePerson(t *testing.T) {
	e := newTokens(t)
	p := e.owners()
	p.put(t, maria, Limits{}, ViewCalls)
	p.put(t, pedro, Limits{}, ViewCalls)
	for i := range MaxTokensOfPerson {
		e.make(NewToken{Name: "n" + strconv.Itoa(i), Owner: maria})
	}
	if _, _, err := e.Create(NewToken{Name: "one more", Owner: maria}, nil); !errcode.Is(err, errcode.AccountsLimit) {
		t.Errorf("%v", err)
	}
	// Those of others do not count, and can have the same names.
	other, _ := e.make(NewToken{Name: "n0", Owner: pedro})
	program, _ := e.make(NewToken{Name: "n0"})
	if _, _, err := e.Create(NewToken{Name: "n0", Owner: pedro}, nil); !errcode.Is(err, errcode.CollectorAdminBadRequest) {
		t.Errorf("%v", err)
	}
	if _, _, err := e.SetOwner(other.ID, maria, nil); !errcode.Is(err, errcode.APITokenNoRenewal) && !errcode.Is(err, errcode.AccountsLimit) {
		t.Errorf("%v", err)
	}
	if _, _, err := e.SetOwner(program.ID, pedro, nil); !errcode.Is(err, errcode.APITokenNoRenewal) {
		t.Errorf("a repeated name: %v", err)
	}
	if n := len(e.Of(maria)); n != MaxTokensOfPerson {
		t.Errorf("%d", n)
	}
	e.revoke(e.Of(maria)[0].ID)
	e.make(NewToken{Name: "one more", Owner: maria})
	if n, err := e.RevokeOf(maria, state.Actor{User: "root"}, nil); n != MaxTokensOfPerson || err != nil || len(e.List(false)) != 2 {
		t.Errorf("%d %v %v", n, err, e.List(false))
	}
}

// Requirements: 008/FR-011, 008/FR-024
func TestSetOwner(t *testing.T) {
	e := newTokens(t)
	p := e.owners()
	p.put(t, maria, Limits{}, ViewCalls, ViewRaw, DeepSearch)
	p.put(t, pedro, Limits{Tenants: []string{"a"}}, ViewCalls)
	ends, passed := map[string]int{}, []string{}
	for _, kind := range []string{EndedStreams, EndedDeepSearches, EndedSessions, EndedSaved} {
		e.OnEnd(kind, func(_ string, why TokenState) int { ends[kind+" "+string(why)]++; return 1 })
	}
	e.OnOwner(func(token, owner string) { passed = append(passed, token+" "+owner) })
	tok, text := e.make(NewToken{Name: "wall", Permissions: []Permission{ViewCalls, ViewRaw, DeepSearch}})

	set := func(owner string, want map[string]int) {
		t.Helper()
		clear(ends)
		var from, to string
		_, _, err := e.SetOwner(tok.ID, owner, func(b, a Token) error { from, to = b.Owner, a.Owner; return nil })
		if err != nil || !maps.Equal(ends, want) || to != owner || from == to {
			t.Errorf("%v %v, recorded %q to %q", err, ends, from, to)
		}
	}
	set(maria, map[string]int{}) // who can do the same
	set(pedro, map[string]int{"streams owner_stopped": 1, "deep_searches owner_stopped": 1})
	set("", map[string]int{})
	if !slices.Equal(passed, []string{tok.ID + " " + maria, tok.ID + " " + pedro}) {
		t.Errorf("%v", passed)
	}
	if who, ok := e.Authenticate(text); !ok || who.Owner != nil || len(who.Permissions) != 3 {
		t.Errorf("the secret does not go on: %+v", who)
	}
	if _, _, err := e.SetOwner(tok.ID, "", func(_, _ Token) error { t.Error("recorded"); return nil }); err != nil {
		t.Error(err)
	}
	down := errors.New("no audit")
	if _, _, err := e.SetOwner(tok.ID, maria, func(_, _ Token) error { return down }); !errors.Is(err, down) || e.List(true)[0].Owner != "" {
		t.Errorf("without its record: %v", err)
	}
	if _, _, err := e.SetOwner(tok.ID, "maria", nil); !errcode.Is(err, errcode.CollectorAdminBadRequest) {
		t.Errorf("%v", err)
	}
	if _, _, err := e.SetOwner(pedro, maria, nil); !errcode.Is(err, errcode.APITokenUnknown) {
		t.Errorf("%v", err)
	}
	e.revoke(tok.ID)
	if _, _, err := e.SetOwner(tok.ID, maria, nil); !errcode.Is(err, errcode.APITokenNoRenewal) {
		t.Errorf("%v", err)
	}
}

// What a token left running ends when time stops its owner, which no change
// tells.
//
// Requirements: 008/FR-017, 008/FR-026
func TestOwnerStopsByTime(t *testing.T) {
	e := newTokens(t)
	p := e.owners()
	p.put(t, maria, Limits{}, ViewCalls)
	n := 0
	e.OnEnd(EndedStreams, func(_ string, why TokenState) int {
		if why == TokenStopped {
			n++
		}
		return 0
	})
	tok, _ := e.make(NewToken{Name: "report", Owner: maria})
	e.make(NewToken{Name: "program"})
	e.sweep()
	who, until := p[maria], t0.Add(30*24*time.Hour)
	p[maria] = Owner{Stopped: OwnerUnconfirmed, StopsAt: &until}
	e.sweep()
	e.sweep()
	if _, o := e.Now(tok.ID); n != 1 || o.StopsAt == nil || !o.StopsAt.Equal(until) {
		t.Errorf("%d times, %+v", n, o)
	}
	p[maria] = who
	e.sweep()
	p[maria] = Owner{Stopped: OwnerDisabled}
	e.sweep()
	if n != 2 {
		t.Errorf("%d times", n)
	}
}

// Requirements: 008/FR-011, 008/FR-027
func TestReadsOfAPerson(t *testing.T) {
	owned := &Identity{Kind: KindToken, ID: "1", Permissions: Permissions, Scope: Everything(), Owner: &Person{maria, "maria"}}
	program := &Identity{Kind: KindToken, ID: "2", Permissions: Permissions, Scope: Everything()}
	person := &Identity{Kind: KindUser, ID: maria}
	for _, x := range []struct {
		who  *Identity
		rule Rule
		ok   bool
	}{
		{owned, Rule{Person: true, Reads: true}, true},
		{owned, Rule{Person: true}, false},
		{program, Rule{Person: true, Reads: true}, false},
		{person, Rule{Person: true, Reads: true}, true},
		{person, Rule{Person: true}, true},
		{owned, Rule{Anyone: true}, true},
	} {
		s, err := Decide(x.who, x.rule)
		if (err == nil) != x.ok || err != nil && !errcode.Is(err, errcode.NeedsPerson) || s.All() {
			t.Errorf("%+v %+v: %v", x.who, x.rule, err)
		}
	}
}
