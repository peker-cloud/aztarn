// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package session

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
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

var (
	t0   = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	home = netip.MustParseAddr("192.0.2.7")
)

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
	path  string
	st    *broken
	clk   *clock.Fake
	reg   *metrics.Registry
	ui    config.UI
	who   map[string]*access.Identity
	asked int // requests that counted as a use of a token
	log   bytes.Buffer
	ends  []string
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
	r := &rig{t: t, path: filepath.Join(dir, state.FileSessions), st: &broken{State: st}, clk: clock.NewFake(t0), reg: metrics.New(), ui: config.Defaults().UI, who: map[string]*access.Identity{}}
	r.open()
	return r
}

func (r *rig) open() {
	r.t.Helper()
	identity := func(o Owner, _ Kind) (*access.Identity, bool) { w, ok := r.who[o.ID]; return w, ok }
	var err error
	if r.Store, err = Open(Options{
		State: r.st, Config: func() config.UI { return r.ui }, Identity: identity, Clock: r.clk, Metrics: r.reg, Log: slog.New(slog.NewTextHandler(&r.log, nil)),
		Used: func(o Owner, k Kind) (*access.Identity, bool) { r.asked++; return identity(o, k) },
		Ended: func(s Session, who *access.Identity, why Reason) {
			r.ends = append(r.ends, fmt.Sprint(s.Identity.ID, " ", why, " ", who != nil))
		},
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) token(id string) *access.Identity {
	r.who[id] = &access.Identity{Kind: access.KindToken, ID: id, Name: "name of " + id, Permissions: access.Permissions, Scope: access.Everything()}
	return r.who[id]
}

func (r *rig) begin(id string, k Kind) (Session, string) {
	r.t.Helper()
	s, text, err := r.Begin(r.who[id], k, home, "America/Buenos_Aires", nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return s, text
}

func (r *rig) valid(name, text string, use, want bool) {
	r.t.Helper()
	if _, who, ok := r.Find(text, use); ok != want || (who != nil) != want {
		r.t.Errorf("%s: %t", name, ok)
	}
}

func (r *rig) ended(name string, want ...string) {
	r.t.Helper()
	if !slices.Equal(r.ends, want) {
		r.t.Errorf("%s: ended %q, want %q", name, r.ends, want)
	}
	r.ends = nil
}

// Requirements: 005/FR-009, 005/FR-023
func TestSessionIsAnIdentity(t *testing.T) {
	r := newRig(t)
	r.token("a")
	s, text := r.begin("a", Normal)
	if s.Zone != "America/Buenos_Aires" || s.From != home || !s.BeganAt.Equal(t0) || s.Kind != Normal {
		t.Errorf("%+v", s)
	}
	for range 2 { // the second time after a restart
		got, who, ok := r.Find(text, true)
		if !ok || got.ID != s.ID || who != r.who["a"] || got.Zone != s.Zone || got.From != home {
			t.Fatalf("%+v %+v %t", got, who, ok)
		}
		r.open()
	}
	if r.asked != 2 {
		t.Errorf("%d uses of the token", r.asked)
	}
	for name, x := range map[string]string{
		"empty": "", "other secret": text[:17] + strings.Repeat("0", 64), "unknown": "0000000000000000" + text[16:], "longer": text + "0", "shorter": text[:80],
		"not hexadecimal": text[:80] + "g", "separator": text[:16] + "_" + text[17:],
	} {
		r.valid(name, x, true, false)
	}
	// The secret is in no file and no log.
	raw, err := hex.DecodeString(text[17:])
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{text[17:], text[17:49], string(raw)} {
		if strings.Contains(string(b)+r.log.String(), x) {
			t.Error("the secret is kept")
		}
	}
	for zone, want := range map[string]string{"": "UTC", "Local": "UTC", "Mars/Base": "UTC", "../../etc/passwd": "UTC", "Europe/Madrid": "Europe/Madrid"} {
		if s, _, err := r.Begin(r.who["a"], Normal, home, zone, nil); err != nil || s.Zone != want {
			t.Errorf("%q: %q %v", zone, s.Zone, err)
		}
	}
}

// Requirements: 005/FR-023
func TestSessionEnds(t *testing.T) {
	r := newRig(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		r.token(id)
	}
	// Only what the person does counts as use.
	_, idle := r.begin("a", Normal)
	_, busy := r.begin("b", Normal)
	_, screen := r.begin("c", Monitoring)
	for range 2 {
		r.clk.Advance(11 * time.Hour)
		r.valid("used", busy, true, true)
		r.valid("monitoring screen", screen, false, true)
		if r.clk.Now().Sub(t0) < 12*time.Hour {
			r.valid("asked by itself", idle, false, true)
		}
		r.sweep()
	}
	r.ended("without use", "a idle true")
	r.valid("without use", idle, true, false)
	for r.clk.Now().Sub(t0) < 7*24*time.Hour {
		r.valid("used", busy, true, true)
		r.clk.Advance(11 * time.Hour)
	}
	// A request at its end ends it, without waiting for the sweep.
	r.valid("after 7 days", busy, true, false)
	r.ended("after 7 days", "b max true")
	r.clk.Advance(365 * 24 * time.Hour)
	r.sweep()
	r.valid("a monitoring screen after a year", screen, false, true)

	// The identity ends.
	r.token("c").Generation = 1 // renewed
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "c"}, access.TokenRenewed); n != 1 {
		t.Errorf("%d ended", n)
	}
	r.valid("after a renewal", screen, false, false)
	_, again := r.begin("c", Normal)
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "c"}, access.TokenRenewed); n != 0 {
		t.Error("the renewal ended a session of the new secret")
	}
	r.valid("with the new secret", again, true, true)
	delete(r.who, "c")
	r.valid("after a revocation", again, true, false)
	r.ended("its token", "c token true", "c token false")

	s, out := r.begin("d", Monitoring)
	if !r.Store.Open(s.ID) || r.Store.Open("other") {
		t.Error("open")
	}
	r.End(s.ID)
	r.End(s.ID)
	r.valid("after signing out", out, true, false)
	if r.Store.Open(s.ID) {
		t.Error("open after signing out")
	}
	r.ended("signed out", "d sign_out true")
	for why, want := range map[Reason]float64{SignOut: 1, Idle: 1, Max: 1, Token: 2, Limit: 0} {
		if n := r.reg.Counter("collector_ui_sessions_ended_total", string(why)).Value(); float64(n) != want {
			t.Errorf("%s: %v in the metric", why, n)
		}
	}

	// A shorter limit applies to those that are open.
	r.begin("a", Normal)
	r.ui.SessionIdle = config.Duration(5 * time.Minute)
	r.clk.Advance(6 * time.Minute)
	r.sweep()
	r.ended("a new limit", "a idle true")
}

// Requirements: 005/FR-023
func TestSessionsAreBounded(t *testing.T) {
	r := newRig(t)
	r.token("a")
	var texts []string
	for i := range MaxPerIdentity {
		k := Normal
		if i == 0 {
			k = Monitoring
		}
		_, text := r.begin("a", k)
		texts = append(texts, text)
		r.clk.Advance(time.Second)
	}
	r.valid("the screen, by itself", texts[0], false, true)
	r.valid("the second", texts[1], true, true)
	r.begin("a", Normal)
	r.ended("one more", "a limit true")
	for i, text := range texts[:4] {
		r.valid(fmt.Sprint("session ", i), text, true, i != 2)
	}
	for i := 0; ; i++ {
		id := fmt.Sprint("n", i/MaxPerIdentity)
		r.token(id)
		if len(r.all) == MaxTotal {
			break
		}
		// Without writing the file a thousand times.
		r.all = append(r.all, &Session{ID: fmt.Sprintf("%016x", i), SecretSHA256: make([]byte, 32), Kind: Normal, Identity: Owner{Kind: access.KindToken, ID: id}, BeganAt: r.clk.Now(), LastUsedAt: r.clk.Now()})
	}
	r.token("last")
	audited := false
	if _, text, err := r.Begin(r.who["last"], Normal, home, "", func(Session) error { audited = true; return nil }); !errcode.Is(err, errcode.SessionLimit) || text != "" || audited {
		t.Errorf("over the total: %v", err)
	}
	r.begin("a", Normal) // takes the place of another one of its own
	if len(r.all) != MaxTotal || r.Counts()[Normal] != MaxTotal-1 || r.Counts()[Monitoring] != 1 || r.reg.Gauge("collector_ui_sessions", "monitoring").Value() != 1 {
		t.Errorf("%d %v", len(r.all), r.Counts())
	}
}

// Requirements: 005/FR-023
func TestSessionFile(t *testing.T) {
	r := newRig(t)
	r.token("a")
	unwritten := errors.New("the record cannot be written")
	if _, _, err := r.Begin(r.who["a"], Normal, home, "", func(Session) error { return unwritten }); !errors.Is(err, unwritten) || len(r.all) != 0 {
		t.Errorf("without its record: %v", err)
	}
	r.st.full = true
	if _, _, err := r.Begin(r.who["a"], Normal, home, "", nil); err == nil || len(r.all) != 0 {
		t.Errorf("a session that was not saved: %v", err)
	}
	r.st.full = false
	s, text := r.begin("a", Normal)

	// The last use survives a stop.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	r.clk.Advance(2 * time.Second)
	r.valid("used", text, true, true)
	cancel()
	<-done
	r.open()
	if got, _, ok := r.Find(text, false); !ok || !got.LastUsedAt.Equal(t0.Add(2*time.Second)) {
		t.Errorf("last use %v", got.LastUsedAt)
	}

	// An end that could not be written is written later.
	r.st.full = true
	r.End(s.ID)
	r.valid("signed out", text, true, false)
	r.st.full = false
	r.sweep()
	r.open()
	r.valid("signed out, after a restart", text, true, false)

	// One whose time ended while the collector was stopped.
	_, text = r.begin("a", Normal)
	r.clk.Advance(13 * time.Hour)
	r.open()
	r.valid("idle during the stop", text, true, false)

	r.begin("a", Normal)
	good, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"cut": string(good[:20]), "empty": "", "null": "[null]", "another type": "{}", "kind": strings.Replace(string(good), "normal", "root", 1),
		"no hash": strings.Replace(string(good), "secret_sha256", "x", 1), "no identity": strings.Replace(string(good), `"kind":"token"`, `"kind":""`, 1),
	} {
		if err := os.WriteFile(r.path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		r.log.Reset()
		r.open()
		if len(r.all) != 0 || !strings.Contains(r.log.String(), "sessions.json") {
			t.Errorf("%s: %d sessions, %s", name, len(r.all), r.log.String())
		}
	}
	r.begin("a", Normal) // and the file is good again
	r.open()
	if len(r.all) != 1 {
		t.Error("not repaired")
	}
}
