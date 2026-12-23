// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 004/FR-019
func TestLimiter(t *testing.T) {
	clk := clock.NewFake(t0)
	reg := metrics.New()
	l := newLimiter(clk, reg, func() (int, int) { return 3, 2 })
	type result struct {
		who     string
		release func()
		err     error
	}
	results := make(chan result, 10)
	take := func(ctx context.Context, who string) {
		release, err := l.acquire(ctx, who, MaxWait)
		results <- result{who, release, err}
	}
	now := func(who string) func() {
		t.Helper()
		release, err := l.acquire(t.Context(), who, 0)
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		return release
	}
	queued := func(n int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; {
			l.mu.Lock()
			have := len(l.waiting)
			l.mu.Unlock()
			if have == n && clk.Pending() == n {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%d are waiting, want %d", have, n)
			}
		}
	}
	a1, a2 := now("a"), now("a")
	go take(t.Context(), "a") // over its own limit
	queued(1)
	b1 := now("b") // passes it: there is room in total
	go take(t.Context(), "c")
	queued(2)
	b1()
	if r := <-results; r.who != "c" || r.err != nil {
		t.Fatalf("%s goes on after b: %v", r.who, r.err)
	}
	queued(1)
	a1()
	a1() // giving back twice counts once
	r := <-results
	if r.who != "a" || r.err != nil || reg.Gauge("collector_search_active").Value() != 3 {
		t.Fatalf("%s: %v, %v active", r.who, r.err, reg.Gauge("collector_search_active").Value())
	}

	go take(t.Context(), "d")
	queued(1)
	clk.Advance(MaxWait - time.Millisecond)
	queued(1)
	clk.Advance(time.Millisecond)
	if r := <-results; !errcode.Is(r.err, errcode.SearchBusy) {
		t.Fatalf("after the wait: %v", r.err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go take(ctx, "d")
	queued(1)
	cancel()
	if r := <-results; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("after the requester left: %v", r.err)
	}
	queued(0)
	a2()
	now("d")
	if l.total != 3 || len(l.running) != 3 {
		t.Errorf("%d run: %v", l.total, l.running)
	}
}

// Turns granted while their owner gives up are not lost.
//
// Requirements: 004/FR-019
func TestLimiterLosesNoTurn(t *testing.T) {
	l := newLimiter(clock.Real(), metrics.New(), func() (int, int) { return 2, 1 })
	done := make(chan struct{})
	for i := range 32 {
		go func() {
			for n := range 200 {
				ctx, cancel := context.WithTimeout(t.Context(), time.Duration(n%7)*10*time.Microsecond)
				if release, err := l.acquire(ctx, string(rune('a'+i%5)), time.Duration(n%5)*20*time.Microsecond); err == nil {
					release()
				}
				cancel()
			}
			done <- struct{}{}
		}()
	}
	for range 32 {
		<-done
	}
	if l.total != 0 || len(l.running) != 0 || len(l.waiting) != 0 {
		t.Errorf("%d run, %v, %d wait", l.total, l.running, len(l.waiting))
	}
}
