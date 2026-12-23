// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// MaxWait is how long a search waits for its turn.
const MaxWait = 2 * time.Second

// limiter bounds the searches that run at the same time, in total and per
// identity. Those that wait go on in the order in which they came, except
// that one whose identity has its searches running lets others pass.
type limiter struct {
	clk    clock.Clock
	limits func() (total, perIdentity int)
	active *metrics.Gauge

	mu      sync.Mutex
	running map[string]int
	total   int
	waiting []*turn
}

type turn struct {
	identity string
	granted  chan struct{}
}

func newLimiter(clk clock.Clock, reg *metrics.Registry, limits func() (int, int)) *limiter {
	return &limiter{clk: clk, limits: limits, active: reg.Gauge("collector_search_active"), running: map[string]int{}}
}

// acquire waits for a turn, at most wait, and returns the function that
// gives it back. AZ-1307: it did not come in time.
func (l *limiter) acquire(ctx context.Context, identity string, wait time.Duration) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t := &turn{identity: identity, granted: make(chan struct{})}
	l.mu.Lock()
	l.waiting = append(l.waiting, t)
	l.grant()
	l.mu.Unlock()
	timer := l.clk.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-t.granted: // before the others, which can be ready too
		return l.releaser(t), nil
	default:
	}
	select {
	case <-t.granted:
		return l.releaser(t), nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-timer.C():
		err = errcode.New(errcode.SearchBusy)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, w := range l.waiting {
		if w == t {
			l.waiting = append(l.waiting[:i], l.waiting[i+1:]...)
			return nil, err
		}
	}
	l.end(t) // granted meanwhile
	return nil, err
}

func (l *limiter) releaser(t *turn) func() {
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.end(t)
	})
}

// end gives a turn back; l.mu is held.
func (l *limiter) end(t *turn) {
	l.total--
	if l.running[t.identity]--; l.running[t.identity] == 0 {
		delete(l.running, t.identity)
	}
	l.grant()
}

// grant starts what may run; l.mu is held.
func (l *limiter) grant() {
	total, per := l.limits()
	left := l.waiting[:0]
	for _, t := range l.waiting {
		if l.total >= total || l.running[t.identity] >= per {
			left = append(left, t)
			continue
		}
		l.total++
		l.running[t.identity]++
		close(t.granted)
	}
	clear(l.waiting[len(left):])
	l.waiting = left
	l.active.Set(float64(l.total))
}
