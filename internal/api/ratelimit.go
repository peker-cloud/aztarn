// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"container/list"
	"net/netip"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

// maxKeys is how many tokens or addresses a limit remembers. The one that
// was seen longest ago is forgotten first.
const maxKeys = 10_000

// rate allows some requests per second to each key, with bursts.
type rate struct {
	clk    clock.Clock
	limits func() (perSecond, burst float64)

	mu   sync.Mutex
	keys map[string]*list.Element
	used list.List // the most recent first
}

type bucket struct {
	key  string
	left float64
	at   time.Time
}

func newRate(clk clock.Clock, limits func() (perSecond, burst float64)) *rate {
	return &rate{clk: clk, limits: limits, keys: map[string]*list.Element{}}
}

// take takes a request of key, or returns how long to wait for one.
func (r *rate) take(key string) (wait time.Duration) { return r.ask(key, 1) }

// over returns how long key has to wait, and takes nothing.
func (r *rate) over(key string) (wait time.Duration) { return r.ask(key, 0) }

func (r *rate) ask(key string, n float64) (wait time.Duration) {
	per, burst := r.limits()
	now := r.clk.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.keys[key]
	if e == nil {
		if len(r.keys) >= maxKeys {
			old := r.used.Back()
			delete(r.keys, old.Value.(*bucket).key)
			r.used.Remove(old)
		}
		e = r.used.PushFront(&bucket{key: key, left: burst, at: now})
		r.keys[key] = e
	}
	r.used.MoveToFront(e)
	b := e.Value.(*bucket)
	// A clock that goes back gives nothing.
	b.left = min(burst, b.left+max(now.Sub(b.at).Seconds(), 0)*per)
	b.at = now
	if b.left < 1 {
		return time.Duration((1 - b.left) / per * float64(time.Second))
	}
	b.left -= n
	return 0
}

// host is what counts as one address: an IPv4 address, or a block of 64
// bits of IPv6, all of which one host can use.
func host(a netip.Addr) string {
	a = a.Unmap().WithZone("")
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}
