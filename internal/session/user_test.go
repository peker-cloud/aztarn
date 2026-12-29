// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package session

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// user registers a person. The rig finds identities by ID alone, so that a
// token and an account with one ID are told apart by the store.
func (r *rig) user(id string, p ...access.Permission) *access.Identity {
	r.who[id] = &access.Identity{Kind: access.KindUser, ID: id, Name: "name of " + id, Permissions: p, Scope: access.Everything()}
	return r.who[id]
}

// Requirements: 008/FR-004, 008/FR-026
func TestSessionOfAPerson(t *testing.T) {
	r := newRig(t)
	ann := r.user("ann", access.ViewCalls)
	x, text := r.begin("ann", Normal)
	if x.Identity != (Owner{Kind: access.KindUser, ID: "ann"}) {
		t.Errorf("%+v", x.Identity)
	}
	_, other := r.begin("ann", Normal)
	r.open()
	r.valid("after a start", text, true, true)
	if n := r.EndOf(Owner{Kind: access.KindToken, ID: "ann"}, access.TokenRevoked); n != 0 {
		t.Error("the token with the same ID ended them")
	}
	if l := r.List(ann.Ref()); len(l) != 2 {
		t.Errorf("%d sessions", len(l))
	}
	// Their own new password ends the other ones.
	r.Follow(x.ID, 1)
	r.valid("before the change", text, false, true)
	ann.Generation = 1
	r.EndOf(ann.Ref(), access.UserSecret)
	r.valid("the one that changed it", text, false, true)
	r.valid("another one", other, false, false)
	r.ends = nil
	_, third := r.begin("ann", Monitoring)
	if n := r.EndAll(ann.Ref(), x.ID, Ended); n != 1 || !slices.Equal(r.ends, []string{"ann ended true"}) {
		t.Errorf("%d %q", n, r.ends)
	}
	r.valid("ended", third, false, false)
	delete(r.who, "ann")
	r.ends = nil
	r.valid("a disabled account", text, false, false)
	if !slices.Equal(r.ends, []string{"ann account false"}) {
		t.Errorf("%q", r.ends)
	}
}

// Requirements: 008/FR-004, 008/FR-026
func TestSetupSession(t *testing.T) {
	r := newRig(t)
	r.user("ann")
	_, normal := r.begin("ann", Normal)
	x, text := r.begin("ann", Setup)
	b, err := os.ReadFile(r.path)
	if err != nil || strings.Contains(string(b), x.ID) {
		t.Errorf("it is in the file: %v", err)
	}
	if got, _, ok := r.Find(text, true); !ok || got.CodeRight {
		t.Errorf("%+v", got)
	}
	r.CodeWasRight(x.ID)
	if got, _, _ := r.Find(text, true); !got.CodeRight {
		t.Error("the step is not kept")
	}
	if l := r.List(r.who["ann"].Ref()); len(l) != 1 {
		t.Errorf("%d in the list of the person", len(l))
	}
	r.clk.Advance(SetupFor - time.Second)
	r.valid("before 15 minutes", text, true, true)
	r.clk.Advance(time.Second)
	r.valid("after 15 minutes", text, true, false)

	r.ends = nil
	var all []string
	for range MaxSetupPerson + 1 {
		_, s := r.begin("ann", Setup)
		all = append(all, s)
		r.clk.Advance(time.Second)
	}
	r.valid("the oldest of 4", all[0], false, false)
	r.valid("the last of 4", all[3], false, true)
	r.valid("a session of before", normal, false, true)
	r.open()
	r.valid("after a start", all[3], false, false)
	r.valid("a normal one after a start", normal, false, true)

	// Together they are bounded apart from the others.
	for i := range MaxSetup {
		r.all = append(r.all, &Session{ID: string(rune('a' + i)), Kind: Setup, Identity: Owner{Kind: access.KindUser, ID: "somebody"}, BeganAt: r.clk.Now(), LastUsedAt: r.clk.Now()})
	}
	if _, _, err := r.Begin(r.who["ann"], Setup, home, "", nil); !errcode.Is(err, errcode.SessionLimit) {
		t.Errorf("one more: %v", err)
	}
	if _, _, err := r.Begin(r.who["ann"], Normal, home, "", nil); err != nil {
		t.Errorf("a normal one: %v", err)
	}
}

// Requirements: 008/FR-004
func TestSecretChangesWhenPermissionsGrow(t *testing.T) {
	r := newRig(t)
	ann := r.user("ann", access.ViewCalls, access.ViewRaw)
	x, text := r.begin("ann", Normal)
	if r.Grown(x.ID, ann) != "" {
		t.Error("it changed without a reason")
	}
	ann.Permissions = []access.Permission{access.ViewCalls}
	if r.Grown(x.ID, ann) != "" {
		t.Error("it changed with fewer permissions")
	}
	ann.Permissions = []access.Permission{access.ViewCalls, access.ManageUsers}
	r.st.full = true
	if r.Grown(x.ID, ann) != "" {
		t.Error("a secret that is not written was given")
	}
	r.st.full = false
	next := r.Grown(x.ID, ann)
	if next == "" || next == text || !strings.HasPrefix(next, x.ID+".") {
		t.Fatalf("%q", next)
	}
	r.valid("the new one", next, false, true)
	r.valid("the former one, for the files of the open page", text, false, true)
	r.clk.Advance(previousFor)
	r.valid("the former one, a minute later", text, false, false)
	r.open()
	r.valid("the new one after a start", next, false, true)
	if r.Grown(x.ID, ann) != "" {
		t.Error("it changes again")
	}
}

// Requirements: 008/FR-017
func TestSessionOfAProviderEnds(t *testing.T) {
	r := newRig(t)
	ann := r.user("ann", access.ViewCalls)
	until := r.clk.Now().Add(12 * time.Hour)
	x, text, err := r.BeginUntil(ann, Monitoring, home, "", &until, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.open()
	r.clk.Advance(11 * time.Hour)
	r.valid("before", text, false, true)
	r.Extend(x.ID, r.clk.Now().Add(2*time.Hour))
	r.clk.Advance(time.Hour)
	r.valid("asked again", text, false, true)
	r.clk.Advance(time.Hour)
	r.ends = nil
	r.valid("later", text, false, false)
	if !slices.Equal(r.ends, []string{"ann provider true"}) {
		t.Errorf("%q", r.ends)
	}
	if _, _, err := r.Begin(ann, Normal, home, "", func(Session) error { return errors.New("no record") }); err == nil {
		t.Error("a session without its record")
	}
}
