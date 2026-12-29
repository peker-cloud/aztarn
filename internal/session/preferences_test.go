// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package session

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// chosenRig has preferences next to the sessions of a rig.
type chosenRig struct {
	*rig
	*Preferences
	file    string
	gone    map[string]bool
	expired map[string]time.Time
}

func newChosen(t *testing.T) *chosenRig {
	r := &chosenRig{rig: newRig(t), gone: map[string]bool{}, expired: map[string]time.Time{}}
	r.file = filepath.Join(filepath.Dir(r.path), state.FilePreferences)
	r.reopen()
	return r
}

func (r *chosenRig) reopen() {
	r.t.Helper()
	var err error
	if r.Preferences, err = OpenPreferences(PreferenceOptions{
		State: r.st, Current: func(o Owner) (*access.Identity, bool) { w, ok := r.who[o.ID]; return w, ok },
		Gone: func(o Owner) bool { return r.gone[o.ID] }, Expired: func() map[string]time.Time { return r.expired }, Log: slog.New(slog.NewTextHandler(&r.log, nil)),
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *chosenRig) set(id string, c Choice) {
	r.t.Helper()
	if err := r.Set(r.who[id], c); err != nil {
		r.t.Fatal(err)
	}
}

func (r *chosenRig) want(what, id string, c Choice) {
	r.t.Helper()
	if got := r.Get(&access.Identity{Kind: access.KindToken, ID: id}); got != c {
		r.t.Errorf("%s: %+v, want %+v", what, got, c)
	}
}

func (r *chosenRig) read() string {
	r.t.Helper()
	b, err := os.ReadFile(r.file)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

var full = Choice{Language: "es", Zone: "America/Buenos_Aires", Theme: "dark", PageSize: 200, Assistance: "metrics"}

// Requirements: 005/FR-028
func TestPreferences(t *testing.T) {
	r := newChosen(t)
	r.token("a")
	r.token("b")
	r.want("without a choice", "a", Choice{PageSize: 50, Shortcuts: true})
	r.set("a", full)
	for _, when := range []string{"at once", "after a restart"} {
		r.want(when, "a", full)
		r.want(when+", somebody else", "b", DefaultChoice)
		r.reopen()
	}
	for name, change := range map[string]func(*Choice){
		"language": func(c *Choice) { c.Language = "fr" }, "theme": func(c *Choice) { c.Theme = "blue" }, "page size": func(c *Choice) { c.PageSize = 10 },
		"zone": func(c *Choice) { c.Zone = "Mars/Base" }, "a path": func(c *Choice) { c.Zone = "../../etc/passwd" }, "local": func(c *Choice) { c.Zone = "Local" },
		"a zone of files only": func(c *Choice) { c.Zone = "right/UTC" }, "assistance": func(c *Choice) { c.Assistance = "expert" }, "a long zone": func(c *Choice) { c.Zone = strings.Repeat("a", 500) },
	} {
		c := full
		change(&c)
		if err := r.Set(r.who["a"], c); !errcode.Is(err, errcode.PreferenceInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	r.want("after what was refused", "a", full)
	r.st.full = true
	if err := r.Set(r.who["a"], DefaultChoice); err == nil {
		t.Error("not written, and no error")
	}
	r.want("after a full disk", "a", full)
	r.st.full = false
	r.set("a", DefaultChoice)
	r.want("the defaults again", "a", DefaultChoice)
}

// Requirements: 005/FR-028
func TestPreferencesOfALaterVersion(t *testing.T) {
	r := newChosen(t)
	r.token("a")
	r.token("b")
	later := `[{"identity":{"kind":"token","id":"a"},"language":"pt","theme":"contrast","page_size":500,"shortcuts":"some","zone":"Moon/Base","assistance":"expert"},{"identity":{"kind":"user","id":"u"},"theme":"dark"},{"identity":7},{}]`
	if err := os.WriteFile(r.file, []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	r.want("what is not known", "a", DefaultChoice)
	c := DefaultChoice
	c.Theme = "light"
	r.set("a", c)
	r.set("b", full)
	r.reopen()
	r.want("after a change", "a", c)
	for _, kept := range []string{`"language":"pt"`, `"page_size":500`, `"zone":"Moon/Base"`, `"shortcuts":"some"`, `"assistance":"expert"`, `"id":"u"`, `"theme":"light"`} {
		if !strings.Contains(r.read(), kept) {
			t.Errorf("%s is lost: %s", kept, r.read())
		}
	}
	if strings.Contains(r.read(), "contrast") {
		t.Error("the value that was changed stays")
	}

	// A file that nobody can read does not stop the collector.
	if err := os.WriteFile(r.file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	r.want("a broken file", "a", DefaultChoice)
	if !strings.Contains(r.log.String(), "preferences") {
		t.Error("nothing in the log")
	}
}

// Requirements: 005/FR-028, 005/FR-032
func TestPreferencesEndWithTheToken(t *testing.T) {
	r := newChosen(t)
	for _, id := range []string{"a", "b", "c"} {
		r.token(id)
		r.set(id, full)
	}
	// Expired, and then renewed.
	was := r.who["a"]
	delete(r.who, "a")
	for _, why := range []access.TokenState{access.TokenExpired, access.TokenRenewed} {
		if n := r.Preferences.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, why); n != 0 {
			t.Errorf("%s: %d deleted", why, n)
		}
	}
	if err := r.Set(was, DefaultChoice); !errcode.Is(err, errcode.APIUnauthenticated) {
		t.Errorf("of a token that expired: %v", err)
	}
	r.token("a").Generation = 1
	r.reopen()
	r.want("after its renewal", "a", full)

	if n := r.Preferences.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRevoked) + r.Preferences.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRevoked); n != 1 {
		t.Errorf("%d deleted", n)
	}
	r.want("revoked", "a", DefaultChoice)
	r.Preferences.EndOf(access.Ref{Kind: access.KindToken, ID: "b"}, access.TokenForgotten)
	r.want("no longer listed", "b", DefaultChoice)
	r.gone["c"] = true // while the collector was stopped
	r.reopen()
	r.want("revoked meanwhile", "c", DefaultChoice)
	if got := r.read(); got != "[]\n" {
		t.Errorf("the file has %s", got)
	}
}

// Requirements: 005/FR-028
func TestPreferencesAreBounded(t *testing.T) {
	r := newChosen(t)
	var b strings.Builder
	for i := range MaxPreferences {
		fmt.Fprintf(&b, `,{"identity":{"kind":"token","id":"t%d"},"theme":"dark"}`, i)
	}
	if err := os.WriteFile(r.file, []byte("["+b.String()[1:]+"]"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	dark := DefaultChoice
	dark.Theme = "dark"
	r.expired["t700"], r.expired["t300"] = t0.Add(-time.Hour), t0
	for i, out := range []string{"t700", "t300", "t0"} {
		id := fmt.Sprintf("new%d", i)
		r.token(id)
		r.want("before", out, dark)
		r.set(id, dark)
		r.want("the first to go", out, DefaultChoice)
		if len(r.Preferences.all) != MaxPreferences {
			t.Errorf("%d kept", len(r.Preferences.all))
		}
	}
	r.want("the others", "t1", dark)
	r.want("the others", "new0", dark)
}

// Requirements: 008/FR-024
func TestPreferencesOfAnOwner(t *testing.T) {
	r := newChosen(t)
	r.token("wall")
	r.token("other")
	maria := &access.Identity{Kind: access.KindUser, ID: "u1", Name: "maria"}
	r.who["u1"] = maria
	owned := func(id string) *access.Identity {
		return &access.Identity{Kind: access.KindToken, ID: id, Owner: &access.Person{ID: "u1", Name: "maria"}}
	}
	r.set("wall", full)
	r.Pass(r.who["wall"].Ref(), maria.Ref())
	r.reopen()
	if a, b := r.Get(maria), r.Get(owned("wall")); a != full || b != full {
		t.Errorf("%+v %+v", a, b)
	}
	// Who has some keeps them, and the screen of the token its own.
	light := full
	light.Theme = "light"
	r.set("other", light)
	r.Pass(r.who["other"].Ref(), maria.Ref())
	if a, b := r.Get(maria), r.Get(owned("other")); a != full || b != light {
		t.Errorf("%+v %+v", a, b)
	}
	r.Pass(access.Ref{Kind: access.KindToken, ID: "none"}, maria.Ref())
	if r.Get(maria) != full {
		t.Error("lost")
	}
}
