// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// ends notes what the tokens tell that ended.
func (e *tokenEnv) ends() *[]string {
	var got []string
	e.OnEnd(EndedStreams, func(id string, why TokenState) int { got = append(got, id+" "+string(why)); return 1 })
	return &got
}

// Requirements: 005/FR-032
func TestRenew(t *testing.T) {
	e := newTokens(t)
	ended := e.ends()
	was, old := e.make(NewToken{Name: "ana", Permissions: []Permission{ViewCalls, ViewRaw}, Nodes: []string{"edge-a"}, TTL: time.Hour})
	if i, _ := e.Authenticate(old); i.Generation != 0 || !i.ExpiresAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("%+v", i)
	}
	e.clk.Advance(time.Minute)
	var audited Token
	now, text, n, err := e.Renew(was.ID, 0, state.Actor{User: "root"}, func(r Token) error { audited = r; return nil })
	if err != nil || n[EndedStreams] != 1 || audited.Generation != 1 || !slices.Equal(*ended, []string{was.ID + " renewed"}) {
		t.Fatalf("%v %v %+v %v", err, n, audited, *ended)
	}
	if now.ID != was.ID || now.Name != "ana" || !slices.Equal(now.Permissions, was.Permissions) || !slices.Equal(now.Nodes, was.Nodes) || !now.CreatedAt.Equal(was.CreatedAt) {
		t.Errorf("another identity: %+v", now)
	}
	at := t0.Add(time.Minute)
	if now.Generation != 1 || !now.ExpiresAt.Equal(at.Add(DefaultTokenTTL)) || now.RenewedAt == nil || !now.RenewedAt.Equal(at) || now.RenewedBy == nil || now.RenewedBy.User != "root" {
		t.Errorf("%+v", now)
	}
	for range 2 { // the second time after a restart
		if _, ok := e.Authenticate(old); ok {
			t.Error("the previous secret is accepted")
		}
		if i, ok := e.Authenticate(text); !ok || i.ID != was.ID || i.Generation != 1 || i.Scope.All() {
			t.Errorf("%+v %t", i, ok)
		}
		e.reopen()
	}
	if text == old || !strings.HasPrefix(text, "aztapi_"+was.ID+"_") {
		t.Error("not another secret of the same token")
	}

	// An expired one that is still listed.
	short, _ := e.make(NewToken{Name: "short", TTL: time.Hour})
	e.clk.Advance(2 * time.Hour)
	e.sweep()
	if _, text, _, err = e.Renew(short.ID, 2*time.Hour, state.Actor{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Authenticate(text); !ok {
		t.Error("not valid after its renewal")
	}
	ended = e.ends()
	e.clk.Advance(3 * time.Hour)
	e.sweep()
	if !slices.Equal(*ended, []string{short.ID + " expired"}) {
		t.Errorf("its second expiry ended %v", *ended)
	}
}

// Requirements: 005/FR-032
func TestRenewIsRefused(t *testing.T) {
	e := newTokens(t)
	gone, _ := e.make(NewToken{Name: "gone"})
	e.revoke(gone.ID)
	first, _ := e.make(NewToken{Name: "ana", TTL: time.Hour})
	alone, _ := e.make(NewToken{Name: "alone", TTL: time.Hour})
	e.clk.Advance(2 * time.Hour)
	second, text := e.make(NewToken{Name: "ana"})
	ended := e.ends()
	path := filepath.Join(e.dir, state.FileAPITokens)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	unwritten := errors.New("the audit cannot be written")
	refused := func(name, id string, ttl time.Duration, code errcode.Code, part string) {
		t.Helper()
		audited := false
		_, text, _, err := e.Renew(id, ttl, state.Actor{}, func(Token) error { audited = true; return nil })
		if !errcode.Is(err, code) || !strings.Contains(err.Error(), part) || text != "" || audited {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused("unknown", "0000000000000000", 0, errcode.APITokenUnknown, "")
	refused("revoked", gone.ID, 0, errcode.APITokenNoRenewal, "revoked")
	refused("name taken", first.ID, 0, errcode.APITokenNoRenewal, second.ID)
	refused("short life", second.ID, time.Minute, errcode.CollectorAdminBadRequest, "1 hour")
	refused("long life", second.ID, 366*24*time.Hour, errcode.CollectorAdminBadRequest, "365 days")
	e.max = 1
	refused("limit", alone.ID, 0, errcode.APITokenLimit, "1")
	if _, _, _, err := e.Renew(second.ID, 0, state.Actor{}, func(Token) error { return unwritten }); !errors.Is(err, unwritten) {
		t.Errorf("without audit: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) || len(*ended) != 0 {
		t.Errorf("something changed: %v %v", *ended, err)
	}
	if _, ok := e.Authenticate(text); !ok {
		t.Error("a refused renewal ended the token")
	}
	// A valid one does not need a place of its own.
	if _, _, _, err := e.Renew(second.ID, 0, state.Actor{}, nil); err != nil {
		t.Error(err)
	}
}

// What belongs to a token is deleted once it is no longer listed, and not
// when it expires.
//
// Requirements: 005/FR-032
func TestTokenIsForgotten(t *testing.T) {
	e := newTokens(t)
	a, _ := e.make(NewToken{Name: "a", TTL: time.Hour})
	b, _ := e.make(NewToken{Name: "b", TTL: 2 * time.Hour})
	c, _ := e.make(NewToken{Name: "c", TTL: time.Hour})
	e.revoke(c.ID)
	ended := e.ends()
	e.clk.Advance(3 * time.Hour)
	e.sweep()
	if !slices.Equal(*ended, []string{a.ID + " expired", b.ID + " expired"}) || e.Gone(a.ID) || !e.Gone(c.ID) || !e.Gone("0000000000000000") {
		t.Errorf("%v", *ended)
	}
	*ended = nil
	e.clk.AdvanceTo(t0.Add(TokenRetention + time.Hour))
	e.sweep()
	if !slices.Equal(*ended, []string{a.ID + " forgotten"}) || !e.Gone(a.ID) || e.Gone(b.ID) || len(e.List(true)) != 1 {
		t.Errorf("%v, listed %+v", *ended, e.List(true))
	}
	// Also when a new token takes the place.
	*ended = nil
	e.clk.AdvanceTo(t0.Add(TokenRetention + 3*time.Hour))
	e.make(NewToken{Name: "d"})
	e.sweep()
	if !slices.Equal(*ended, []string{b.ID + " forgotten"}) {
		t.Errorf("%v", *ended)
	}
}

// A backup never makes a previous secret valid again.
//
// Requirements: 005/FR-032
func TestRestoreOfRenewedTokens(t *testing.T) {
	here := newTokens(t)
	file := func() []byte {
		b, err := os.ReadFile(filepath.Join(here.dir, state.FileAPITokens))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	tok, first := here.make(NewToken{Name: "ana"})
	other, plain := here.make(NewToken{Name: "other"})
	backup0 := file()
	here.clk.Advance(time.Hour)
	_, second, _, err := here.Renew(tok.ID, 0, state.Actor{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	backup1 := file()
	names := func(l []Token) string {
		var out []string
		for _, x := range l {
			out = append(out, x.Name)
		}
		return strings.Join(out, " ")
	}
	restore := func(name string, now, backup []byte, valid, newer, expired string) []byte {
		t.Helper()
		here.clk.Advance(time.Minute)
		m, err := MergeRestored(now, backup, here.clk.Now())
		if err != nil {
			t.Fatal(err)
		}
		if names(m.Valid) != valid || names(m.KeptNewer) != newer || names(m.Expired) != expired {
			t.Errorf("%s: valid %q, newer %q, expired %q", name, names(m.Valid), names(m.KeptNewer), names(m.Expired))
		}
		if err := os.WriteFile(filepath.Join(here.dir, state.FileAPITokens), m.File, 0o600); err != nil {
			t.Fatal(err)
		}
		here.reopen()
		return m.File
	}
	accepted := func(name string, want bool, texts ...string) {
		t.Helper()
		for _, x := range texts {
			if _, ok := here.Authenticate(x); ok != want {
				t.Errorf("%s: accepted %t", name, ok)
			}
		}
	}
	restore("over the installation", backup1, backup0, "ana other", "ana", "")
	accepted("the new secret", true, second, plain)
	accepted("the previous secret", false, first)

	// A new server knows nothing of what happened since.
	fresh := restore("on a new server", nil, backup0, "", "", "ana other")
	accepted("on a new server", false, first, second, plain)
	if l := here.List(true); len(l) != 2 || !l[0].ExpiresAt.Equal(here.clk.Now()) || l[0].State(here.clk.Now()) != TokenExpired || here.Gone(tok.ID) {
		t.Errorf("%+v", l)
	}
	// Nor after a second restore, or one of a later backup.
	restore("the same again", fresh, backup0, "", "", "")
	accepted("the same again", false, first, plain)
	restore("a later backup", fresh, backup1, "", "", "ana")
	accepted("a later backup", false, first, second, plain)

	_, third, _, err := here.Renew(tok.ID, 0, state.Actor{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	accepted("renewed", true, third)
	accepted("renewed", false, first, second)
	if _, _, _, err := here.Renew(other.ID, 0, state.Actor{}, nil); err != nil {
		t.Error(err)
	}
}
