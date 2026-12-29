// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package webrig runs a collector over SQLite with the golden calls already
// stored, for the tests that open its pages (spec 005 R-16).
package webrig

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	assemblystage "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

const day = config.Duration(24 * time.Hour)

// Rig is a running collector.
type Rig struct {
	*collector.Runtime
	URL   string // of the listener of the API and the pages, without a final slash
	Clock *Clock
	Calls map[string][]writeq.UUID // stored calls of each golden case

	t    testing.TB
	logs lines
}

// Clock runs like the real one from another moment. Set moves it; timers do
// not notice.
type Clock struct {
	clock.Clock
	mu    sync.Mutex
	shift time.Duration
}

// Now implements clock.Clock.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.shift)
}

// Forward moves the clock.
func (c *Clock) Forward(d time.Duration) {
	c.mu.Lock()
	c.shift += d
	c.mu.Unlock()
}

// NewTicker ticks as time passes, with the moments of this clock: a
// collector compares them with those of its messages.
func (c *Clock) NewTicker(d time.Duration) clock.Ticker {
	t := &ticker{Ticker: c.Clock.NewTicker(d), c: make(chan time.Time, 1), stop: make(chan struct{})}
	go func() {
		for {
			select {
			case <-t.stop:
				return
			case <-t.Ticker.C():
				select {
				case t.c <- c.Now():
				default: // nobody took the last one, as with any ticker
				}
			}
		}
	}()
	return t
}

type ticker struct {
	clock.Ticker
	c    chan time.Time
	stop chan struct{}
	once sync.Once
}

func (t *ticker) C() <-chan time.Time { return t.c }

func (t *ticker) Stop() {
	t.Ticker.Stop()
	t.once.Do(func() { close(t.stop) })
}

type lines struct {
	mu sync.Mutex
	b  []byte
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b = append(l.b, p...)
	return len(p), nil
}

// Logs returns the log of the collector until now.
func (r *Rig) Logs() string {
	r.logs.mu.Lock()
	defer r.logs.mu.Unlock()
	return string(r.logs.b)
}

// Start runs a collector ten minutes after the last golden call. corpus is
// the directory testdata/golden, or empty for a collector without calls.
func Start(t testing.TB, corpus string, change ...func(*config.Config)) *Rig {
	t.Helper()
	dir := t.TempDir()
	stateDir, data, path := filepath.Join(dir, "state"), filepath.Join(dir, "data"), filepath.Join(dir, "standalone.yaml")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	y := fmt.Sprintf("storage: {sqlite: {dir: '%s'}}\nstate: {dir: '%s'}\nhep: {listen: {udp: ''}}\nassembly: {shards: 1}\nadmin: {socket: '%s'}\n",
		filepath.ToSlash(data), filepath.ToSlash(stateDir), filepath.ToSlash(filepath.Join(dir, "a.sock")))
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadMode(path, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Storage.Disk.MinFreePct = 1 // a test does not depend on the disk of its host
	for _, c := range change {
		c(cfg)
	}
	apiListen := "127.0.0.1:0"
	if len(cfg.SSO.OIDC) > 0 && cfg.SSO.PublicURL == "" { // the provider returns people to it
		l, err := net.Listen("tcp", apiListen)
		if err != nil {
			t.Fatal(err)
		}
		apiListen = l.Addr().String()
		_ = l.Close()
		cfg.SSO.PublicURL = "http://" + apiListen
	} else if at, ok := strings.CutPrefix(cfg.SSO.PublicURL, "http://127.0.0.1:"); ok { // chosen by the test
		apiListen = "127.0.0.1:" + at
	}
	if errs := config.Check(cfg, config.HostEnv(), 0); len(errs) > 0 {
		t.Fatal(errs)
	}
	// Any free port, which a file cannot ask for.
	for _, l := range []*string{&cfg.Observe.Listen, &cfg.Agents.Listen, &cfg.API.Listen} {
		*l = "127.0.0.1:0"
	}
	cfg.API.Listen = apiListen
	// One golden call is of the year 2000.
	keep := &cfg.Storage.Retention
	keep.Calls, keep.Details, keep.MinuteAggregates = 36500*day, 36500*day, 36500*day
	r := &Rig{t: t, Clock: &Clock{Clock: clock.Real()}, Calls: map[string][]writeq.UUID{}}
	if corpus != "" {
		last := r.store(corpus, data)
		r.Clock.Forward(time.Until(last.Add(10 * time.Minute)))
	}
	if r.Runtime, err = collector.New(cfg, path, &r.logs, r.Clock); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Serve(ctx) }()
	select {
	case <-r.StartedC():
	case err := <-done:
		cancel()
		t.Fatalf("not started: %v\n%s", err, r.Logs())
	}
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if l := r.Logs(); t.Failed() {
			t.Logf("log of the collector, its end:\n%s", l[max(0, len(l)-4000):])
		}
	})
	r.URL = "http://" + r.API.Addr().String()
	return r
}

// ending is why a collector that keeps running closes the call: the golden
// stage closes every call at the end of its capture.
func ending(c *assembly.Call) string {
	switch c.Outcome {
	case assembly.Terminating:
		return assembly.CloseBye
	case assembly.Failed:
		if c.Cancelled() {
			return assembly.CloseCancel
		}
		return assembly.CloseFailureResponse
	case assembly.Confirmed:
		return assembly.CloseNoMedia
	}
	return assembly.CloseUnanswered
}

// store writes the golden calls and returns the end of the last one.
func (r *Rig) store(corpus, dir string) (last time.Time) {
	r.t.Helper()
	cases, errs := golden.LoadCorpus(corpus)
	if len(errs) > 0 || len(cases) == 0 {
		r.t.Fatal(len(cases), errs)
	}
	reg := metrics.New()
	set := definitions.Compile(&definitions.Document{Format: definitions.Format})
	cl, err := closer.New(func(writeq.Record) {}, closer.NewAnalysis(closer.AnalysisDeps{Set: func() *definitions.Set { return set }, Rules: rules.All, Metrics: reg}), reg)
	if err != nil {
		r.t.Fatal(err)
	}
	cl.SetDayRule(storage.DayRule{MaxDuration: 24 * time.Hour})
	var batch []writeq.Record
	minutes := &writeq.AggregateRows{}
	days := map[storage.Date]bool{}
	for _, c := range cases {
		loaded, err := assemblystage.Load(c)
		if err != nil {
			r.t.Fatal(err)
		}
		calls, _ := assemblystage.Assemble(loaded)
		for i, call := range calls {
			// The same in every run, and with it the order of a list.
			id := sha256.Sum256(fmt.Appendf(nil, "%s %d", c.ID, i))
			call.UUID, call.CloseReason = assembly.UUID(id[:16]), ending(call)
			rec := cl.Record(call)
			batch = append(batch, rec)
			minutes.Rows = append(minutes.Rows, writeq.AggregateRow{
				RowID: rec.UUID.String(), Minute: rec.FirstAt.Truncate(time.Minute), Node: call.Nodes[0], SourceAddr: call.Src.Addr().String(), Kind: writeq.KindOutcome, Name: call.Result(), Count: 1,
			})
			days[rec.Day] = true
			r.Calls[c.ID] = append(r.Calls[c.ID], rec.UUID)
			if rec.LastAt.After(last) {
				last = rec.LastAt
			}
		}
	}
	var list []storage.Date
	for d := range days {
		list = append(list, d)
	}
	s, err := sqlite.Open(r.t.Context(), sqlite.Options{Dir: dir}, sqlite.StartOptions{Days: list})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := s.Write(r.t.Context(), append(batch, minutes)); err != nil {
		r.t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		r.t.Fatal(err)
	}
	return last
}

// Token creates an API token. Without permissions it has them all; nodes
// limit it.
func (r *Rig) Token(name string, permissions []access.Permission, nodes ...string) (id, secret string) {
	r.t.Helper()
	return r.Limited(name, permissions, access.Limits{Nodes: nodes})
}

// Limited creates an API token with limits.
func (r *Rig) Limited(name string, permissions []access.Permission, l access.Limits) (id, secret string) {
	r.t.Helper()
	if permissions == nil {
		permissions = access.Permissions
	}
	n := access.NewToken{Name: name, Permissions: permissions, Tenants: l.Tenants, Trunks: l.Trunks, Nodes: l.Nodes, By: state.Actor{User: "root"}}
	t, secret, err := r.APITokens.Create(n, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return t.ID, secret
}
