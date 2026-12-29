// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var t0 = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

type tokenEnv struct {
	*Tokens
	t   *testing.T
	dir string
	clk *clock.Fake
	reg *metrics.Registry
	max int
}

func newTokens(t *testing.T) *tokenEnv {
	t.Helper()
	e := &tokenEnv{t: t, dir: t.TempDir(), clk: clock.NewFake(t0), reg: metrics.New(), max: 200}
	if err := os.Chmod(e.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	return e
}

func (e *tokenEnv) reopen() {
	e.t.Helper()
	st, err := state.Open(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	if e.Tokens, err = OpenTokens(st, func() int { return e.max }, e.clk, e.reg); err != nil {
		e.t.Fatal(err)
	}
}

func (e *tokenEnv) make(n NewToken) (Token, string) {
	e.t.Helper()
	tok, text, err := e.Create(n, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok, text
}

func (e *tokenEnv) revoke(id string) {
	e.t.Helper()
	if _, _, err := e.Revoke(id, state.Actor{User: "root"}, nil); err != nil {
		e.t.Fatal(err)
	}
}

// Requirements: 004/FR-034, 004/FR-035, 004/FR-036, 004/FR-037
func TestTokenIsAnIdentity(t *testing.T) {
	e := newTokens(t)
	plain, text := e.make(NewToken{Name: "dashboard", By: state.Actor{UID: 0, User: "root"}})
	if !slices.Equal(plain.Permissions, []Permission{ViewCalls}) || !plain.ExpiresAt.Equal(t0.Add(90*24*time.Hour)) || plain.CreatedBy.User != "root" || !strings.HasPrefix(text, "aztapi_"+plain.ID+"_") {
		t.Errorf("%+v %s", plain, text)
	}
	limited, ltext := e.make(NewToken{Name: "búsqueda 1", Permissions: []Permission{DeepSearch, ViewCalls, ViewRaw, ViewCalls}, Nodes: []string{"edge-b", "edge-a", "edge-b"}, TTL: time.Hour})
	for range 2 { // the second time after a restart
		i, ok := e.Authenticate(text)
		if !ok || i.ID != plain.ID || i.Name != "dashboard" || i.Kind != KindToken || !i.Scope.All() || !slices.Equal(i.Permissions, []Permission{ViewCalls}) {
			t.Fatalf("%+v %t", i, ok)
		}
		i.Permissions[0] = ManageNodes // a copy
		i, ok = e.Authenticate(ltext)
		if !ok || !i.Scope.AllowsNode("edge-a") || !i.Scope.AllowsNode("edge-b") || i.Scope.AllowsNode("edge-c") || i.Scope.All() || !slices.Equal(i.Permissions, []Permission{ViewCalls, ViewRaw, DeepSearch}) {
			t.Fatalf("%+v %t", i, ok)
		}
		if n, ok := e.Identity(limited.ID); !ok || n.Scope.All() {
			t.Fatal("the identity of a job has no limit")
		}
		e.reopen()
	}
	// Whatever is wrong gives the same answer.
	for name, s := range map[string]string{
		"empty": "", "prefix": tokenPrefix, "without secret": text[:len(text)-64] + strings.Repeat("0", 64), "other secret": text[:len(text)-64] + ltext[len(ltext)-64:],
		"unknown": tokenPrefix + "0000000000000000" + text[23:], "longer": text + "0", "shorter": text[:len(text)-1], "not hexadecimal": text[:len(text)-1] + "g",
		"space": " " + text[1:], "enrollment token": strings.Replace(text, "aztapi_", "aztarn_", 1), "separator": strings.Replace(text, plain.ID+"_", plain.ID+"-", 1),
	} {
		if i, ok := e.Authenticate(s); ok || i != nil {
			t.Errorf("%s is accepted: %+v", name, i)
		}
	}
}

// The secret is shown once and is in no file.
//
// Requirements: 004/FR-034
func TestTokenSecretIsNotKept(t *testing.T) {
	e := newTokens(t)
	var audited Token
	_, text, err := e.Create(NewToken{Name: "one"}, func(r Token) error { audited = r; return nil })
	if err != nil {
		t.Fatal(err)
	}
	e.Authenticate(text)
	e.writeUse()
	secret := text[len(text)-64:]
	raw, _ := hex.DecodeString(secret)
	texts := map[string]string{"audit": fmt.Sprintf("%+v", audited), "list": fmt.Sprintf("%+v", e.List(true))}
	files, err := filepath.Glob(filepath.Join(e.dir, "*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("%v %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		texts[f] = string(b)
	}
	for where, s := range texts {
		if strings.Contains(s, secret) || strings.Contains(s, string(raw)) || strings.Contains(s, secret[:16]) {
			t.Errorf("the secret is in %s", where)
		}
	}
}

// Requirements: 004/FR-034, 004/FR-035
func TestTokenRules(t *testing.T) {
	e := newTokens(t)
	e.make(NewToken{Name: "taken"})
	many := make([]string, MaxNames+1)
	for i := range many {
		many[i] = fmt.Sprintf("node-%d", i)
	}
	for name, n := range map[string]NewToken{
		"no name":            {},
		"long name":          {Name: strings.Repeat("ñ", 65)},
		"line in the name":   {Name: "a\nb"},
		"space around":       {Name: " a"},
		"not text":           {Name: "a\xff"},
		"name taken":         {Name: "taken"},
		"short life":         {Name: "a", TTL: time.Hour - 1},
		"long life":          {Name: "a", TTL: 365*24*time.Hour + 1},
		"negative life":      {Name: "a", TTL: -time.Hour},
		"unknown permission": {Name: "a", Permissions: []Permission{ViewCalls, "calls.edit"}},
		"raw alone":          {Name: "a", Permissions: []Permission{ViewRaw}},
		"deep without raw":   {Name: "a", Permissions: []Permission{ViewCalls, DeepSearch}},
		"too many nodes":     {Name: "a", Nodes: many},
		"empty node":         {Name: "a", Nodes: []string{"edge-a", ""}},
		"node not text":      {Name: "a", Nodes: []string{"edge\x00"}},
	} {
		audited := false
		if _, text, err := e.Create(n, func(Token) error { audited = true; return nil }); !errcode.Is(err, errcode.CollectorAdminBadRequest) || text != "" || audited {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, n := range []NewToken{
		{Name: strings.Repeat("ñ", 64), TTL: time.Hour, Nodes: many[:MaxNames]},
		{Name: "all", TTL: 365 * 24 * time.Hour, Permissions: Permissions},
	} {
		e.make(n)
	}
	e.max = 3
	if _, _, err := e.Create(NewToken{Name: "fourth"}, nil); !errcode.Is(err, errcode.APITokenLimit) {
		t.Errorf("over the limit: %v", err)
	}
	// The one of an hour ends, and gives its place and its name back.
	e.clk.Advance(time.Hour)
	e.make(NewToken{Name: strings.Repeat("ñ", 64)})
}

// Requirements: 004/FR-034, 004/FR-036
func TestTokenEnds(t *testing.T) {
	e := newTokens(t)
	var ended []string
	e.OnEnd(EndedStreams, func(id string, why TokenState) int { ended = append(ended, id+" "+string(why)); return 2 })
	e.OnEnd(EndedDeepSearches, func(string, TokenState) int { return 1 })
	short, stext := e.make(NewToken{Name: "short", TTL: time.Hour})
	long, ltext := e.make(NewToken{Name: "long"})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.Run(ctx) }()

	refusal := errors.New("the audit cannot be written")
	if _, _, err := e.Revoke(long.ID, state.Actor{}, func(Token) error { return refusal }); !errors.Is(err, refusal) || len(ended) != 0 {
		t.Errorf("without audit: %v", err)
	}
	if _, _, err := e.Create(NewToken{Name: "x"}, func(Token) error { return refusal }); !errors.Is(err, refusal) || len(e.List(true)) != 2 {
		t.Errorf("without audit: %v", err)
	}
	if _, ok := e.Authenticate(ltext); !ok {
		t.Error("ended without audit")
	}
	r, n, err := e.Revoke(long.ID, state.Actor{User: "root"}, nil)
	if err != nil || n[EndedStreams] != 2 || n[EndedDeepSearches] != 1 || r.Revoked == nil || r.Revoked.Actor != "root" || r.State(e.clk.Now()) != TokenRevoked {
		t.Errorf("%+v %v %v", r, n, err)
	}
	if _, ok := e.Authenticate(ltext); ok {
		t.Error("a revoked token is accepted")
	}
	if _, ok := e.Identity(long.ID); ok {
		t.Error("a revoked token still has jobs")
	}
	if _, n, err := e.Revoke(long.ID, state.Actor{}, func(Token) error { return refusal }); err != nil || len(n) != 0 {
		t.Errorf("a second time: %v %v", n, err)
	}
	if _, _, err := e.Revoke("0000000000000000", state.Actor{}, nil); !errcode.Is(err, errcode.APITokenUnknown) {
		t.Errorf("unknown: %v", err)
	}
	// At its end a token is refused at once, and what it left ends within a
	// second.
	for e.clk.Pending() < 2 {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep the goroutine of Run starts its tickers
	}
	e.clk.AdvanceTo(t0.Add(time.Hour - time.Nanosecond))
	if _, ok := e.Authenticate(stext); !ok {
		t.Error("refused before its end")
	}
	e.clk.AdvanceTo(t0.Add(time.Hour))
	if _, ok := e.Authenticate(stext); ok {
		t.Error("an expired token is accepted")
	}
	want := []string{long.ID + " revoked", short.ID + " expired"}
	for range 3 {
		e.clk.Advance(sweepEvery)
	}
	cancel()
	<-done
	e.sweep()
	e.sweep()
	if !slices.Equal(ended, want) {
		t.Errorf("ended %q, want %q", ended, want)
	}
	if l := e.List(false); len(l) != 0 || len(e.List(true)) != 2 {
		t.Errorf("listed as valid: %+v", l)
	}
	for s, n := range map[TokenState]float64{TokenValid: 0, TokenExpired: 1, TokenRevoked: 1} {
		if v := e.reg.Gauge("collector_api_tokens", string(s)).Value(); v != n {
			t.Errorf("%s: %v in the metric", s, v)
		}
	}
	// After a restart both stay ended, and nothing is ended again.
	e.reopen()
	e.OnEnd(EndedStreams, func(string, TokenState) int { t.Error("ended again"); return 0 })
	e.sweep()
	for _, s := range []string{stext, ltext} {
		if _, ok := e.Authenticate(s); ok {
			t.Error("valid again after a restart")
		}
	}
}

// Ended tokens are listed for 90 days. A revoked one stays for as long as a
// backup could bring it back.
//
// Requirements: 004/FR-034, 004/FR-036
func TestTokenRecordsAreBounded(t *testing.T) {
	e := newTokens(t)
	day := 24 * time.Hour
	expired, _ := e.make(NewToken{Name: "expired", TTL: time.Hour})
	early, _ := e.make(NewToken{Name: "early", TTL: 30 * day})
	late, _ := e.make(NewToken{Name: "late", TTL: 365 * day})
	e.revoke(early.ID)
	e.revoke(late.ID)
	ids := func() (out []string) {
		for _, r := range e.List(true) {
			out = append(out, r.ID)
		}
		return out
	}
	e.clk.AdvanceTo(t0.Add(89 * day))
	last, _ := e.make(NewToken{Name: "a", TTL: time.Hour})
	if got := ids(); !slices.Equal(got, []string{expired.ID, early.ID, late.ID, last.ID}) {
		t.Errorf("after 89 days: %v", got)
	}
	e.clk.AdvanceTo(t0.Add(91 * day))
	b, _ := e.make(NewToken{Name: "b", TTL: time.Hour})
	if got := ids(); !slices.Equal(got, []string{late.ID, last.ID, b.ID}) {
		t.Errorf("after 91 days: %v", got)
	}
	// Records in excess: the expired ones go first, then the revoked ones,
	// never a valid one.
	now := e.clk.Now()
	var all []*Token
	for i := range MaxTokenRecords {
		r := &Token{ID: fmt.Sprintf("%016x", i), CreatedAt: now, ExpiresAt: now.Add(day)}
		switch i % 3 {
		case 0:
			r.ExpiresAt = now.Add(-day)
		case 1:
			r.Revoked = &state.Revocation{At: now}
		}
		all = append(all, r)
	}
	left := map[TokenState]int{}
	for _, r := range keep(all, now, 500) {
		left[r.State(now)]++
	}
	if want := (map[TokenState]int{TokenValid: 333, TokenRevoked: 167}); !maps.Equal(left, want) {
		t.Errorf("%v are left, want %v", left, want)
	}
}

// Requirements: 004/FR-034
func TestTokenUseIsWrittenApart(t *testing.T) {
	e := newTokens(t)
	tok, text := e.make(NewToken{Name: "one"})
	main := filepath.Join(e.dir, state.FileAPITokens)
	before, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if e.List(true)[0].LastUsedAt != nil {
		t.Error("used before its first use")
	}
	use := filepath.Join(e.dir, state.FileAPITokenUse)
	e.writeUse()
	if _, err := os.Stat(use); err == nil {
		t.Error("written without a use")
	}
	e.clk.Advance(time.Minute)
	e.Authenticate(text[:len(text)-1] + "z")
	if e.List(true)[0].LastUsedAt != nil {
		t.Error("a failed authentication counts as a use")
	}
	e.Authenticate(text)
	e.writeUse()
	after, err := os.ReadFile(main)
	if err != nil || string(after) != string(before) {
		t.Errorf("the file of the tokens changed: %v", err)
	}
	e.reopen()
	if at := e.List(true)[0].LastUsedAt; at == nil || !at.Equal(t0.Add(time.Minute)) {
		t.Errorf("last use %v", at)
	}
	if err := os.WriteFile(use, []byte("{cut"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if l := e.List(true); len(l) != 1 || l[0].ID != tok.ID || l[0].LastUsedAt != nil {
		t.Errorf("with a damaged file of uses: %+v", l)
	}
}

// failing is a state directory that cannot be written.
type failing struct {
	state.State
	err error
}

func (f *failing) WriteSecret(name string, b []byte) error {
	if f.err != nil {
		return f.err
	}
	return f.State.WriteSecret(name, b)
}

// Requirements: 004/FR-034, 004/FR-036
func TestTokenFiles(t *testing.T) {
	e := newTokens(t)
	tok, text := e.make(NewToken{Name: "one"})
	st := &failing{State: e.st}
	e.st = st
	st.err = errors.New("no space")
	if _, _, err := e.Create(NewToken{Name: "two"}, nil); !errors.Is(err, st.err) || len(e.List(true)) != 1 {
		t.Errorf("a token that is not saved exists: %v", err)
	}
	if _, _, err := e.Revoke(tok.ID, state.Actor{}, nil); !errors.Is(err, st.err) {
		t.Errorf("%v", err)
	}
	e.Authenticate(text)
	e.writeUse()
	if !e.used {
		t.Error("a use that was not written is forgotten")
	}
	path := filepath.Join(e.dir, state.FileAPITokens)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	inner, err := state.Open(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"cut":          string(good[:len(good)/2]),
		"empty":        "",
		"null record":  "[null]",
		"repeated":     strings.Replace(string(good), "\n]", ","+strings.TrimPrefix(strings.TrimSuffix(string(good), "\n]\n"), "[")+"\n]", 1),
		"no hash":      strings.Replace(string(good), "secret_sha256", "other", 1),
		"no rights":    strings.Replace(string(good), "calls.view", "calls.edit", 1),
		"another type": `{"id": 1}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenTokens(inner, func() int { return 1 }, e.clk, e.reg); err == nil || !strings.Contains(err.Error(), state.FileAPITokens) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Requirements: 004/FR-036
func TestMergeRestored(t *testing.T) {
	here := newTokens(t)
	file := func() []byte {
		b, err := os.ReadFile(filepath.Join(here.dir, state.FileAPITokens))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first, text := here.make(NewToken{Name: "first"})
	second, _ := here.make(NewToken{Name: "second"})
	backup := file()
	here.clk.Advance(time.Hour)
	third, _ := here.make(NewToken{Name: "third"})
	here.make(NewToken{Name: "fourth"})
	here.revoke(first.ID)
	here.revoke(third.ID)
	now := file()

	names := func(l []Token) (out []string) {
		for _, x := range l {
			out = append(out, x.Name)
		}
		return out
	}
	m, err := MergeRestored(now, backup, here.clk.Now())
	if err != nil || !slices.Equal(names(m.Valid), []string{"second"}) || !slices.Equal(names(m.StillRevoked), []string{"first"}) {
		t.Fatalf("valid %v, still revoked %v: %v", names(m.Valid), names(m.StillRevoked), err)
	}
	here.clk.Advance(time.Hour)
	if err := os.WriteFile(filepath.Join(here.dir, state.FileAPITokens), m.File, 0o600); err != nil {
		t.Fatal(err)
	}
	here.reopen()
	// The third one was created after the backup: only its revocation is kept.
	if l := here.List(true); !slices.Equal(names(l), []string{"first", "second", "third"}) || l[0].Revoked == nil || !l[0].Revoked.At.Equal(t0.Add(time.Hour)) || l[0].Revoked.Actor != "root" || l[2].Revoked == nil {
		t.Errorf("records %+v", l)
	}
	if _, ok := here.Authenticate(text); ok {
		t.Error("a revoked token is valid after the restore")
	}
	// A second restore, of a backup without tokens, forgets nothing.
	if m, err := MergeRestored(m.File, nil, here.clk.Now()); err != nil || len(m.Valid)+len(m.StillRevoked) != 0 || !strings.Contains(string(m.File), first.ID) || strings.Contains(string(m.File), second.ID) {
		t.Errorf("without tokens in the backup: %+v %v", m, err)
	}
	if m, err := MergeRestored(nil, backup, here.clk.Now()); err != nil || !slices.Equal(names(m.Expired), []string{"first", "second"}) || len(m.Valid)+len(m.StillRevoked) != 0 {
		t.Errorf("on a new server: %+v %v", m, err)
	}
	if m, err := MergeRestored(nil, nil, here.clk.Now()); err != nil || m.File != nil {
		t.Errorf("without tokens: %+v %v", m, err)
	}
	if m, err := MergeRestored(nil, backup, here.clk.Now().Add(DefaultTokenTTL)); err != nil || len(m.Valid) != 0 {
		t.Errorf("expired ones: %+v %v", m, err)
	}
	for _, x := range [][2]string{{"{", string(backup)}, {string(now), "[null]"}} {
		if _, err := MergeRestored([]byte(x[0]), []byte(x[1]), here.clk.Now()); err == nil || !strings.Contains(err.Error(), state.FileAPITokens) {
			t.Errorf("%.20q: %v", x, err)
		}
	}
}
