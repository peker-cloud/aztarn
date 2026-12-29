// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"container/list"
	"sync"
	"time"
)

// Waits of sign-in (R-06).
const (
	freeAttempts = 5
	firstWait    = time.Minute
	keepWait     = time.Hour // after it ended
	maxOthers    = 10_000
)

// waits are the attempts that failed. Those of accounts that exist are apart
// from other names, so that inventing names does not end the wait of an
// account.
type waits struct {
	mu     sync.Mutex
	known  map[string]*wait         // by ID, as many as there are accounts
	others map[string]*list.Element // by name; the oldest one leaves first
	order  *list.List
}

type wait struct {
	key    string
	failed int
	until  time.Time // zero while attempts are free
	last   time.Time
}

func newWaits() *waits {
	return &waits{known: map[string]*wait{}, others: map[string]*list.Element{}, order: list.New()}
}

func (w *waits) get(key string, known bool) *wait {
	if known {
		return w.known[key]
	}
	if e := w.others[key]; e != nil {
		return e.Value.(*wait)
	}
	return nil
}

func (x *wait) over(now time.Time) bool {
	return now.Sub(x.last) >= keepWait && now.Sub(x.until) >= keepWait
}

// waiting tells whether an attempt has to wait. It does not count.
func (w *waits) waiting(key string, known bool, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	x := w.get(key, known)
	return x != nil && now.Before(x.until)
}

// until returns when the wait of an account ends, or nil.
func (w *waits) until(id string, now time.Time) *time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	if x := w.known[id]; x != nil && now.Before(x.until) {
		t := x.until.UTC()
		return &t
	}
	return nil
}

// fail counts an attempt that was not accepted. From the fifth one on, each
// one makes the next wait twice as long, up to most.
func (w *waits) fail(key string, known bool, now time.Time, most time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	x := w.get(key, known)
	if x != nil && x.over(now) {
		w.remove(key, known)
		x = nil
	}
	if x == nil {
		x = &wait{key: key}
		if known {
			w.known[key] = x
		} else {
			w.others[key] = w.order.PushBack(x)
			if w.order.Len() > maxOthers {
				w.remove(w.order.Front().Value.(*wait).key, false)
			}
		}
	}
	x.failed++
	x.last = now
	if x.failed < freeAttempts {
		return
	}
	d := most
	if n := x.failed - freeAttempts; n < 20 {
		d = min(firstWait<<n, most)
	}
	x.until = now.Add(d)
}

func (w *waits) remove(key string, known bool) {
	if known {
		delete(w.known, key)
	} else if e := w.others[key]; e != nil {
		w.order.Remove(e)
		delete(w.others, key)
	}
}

// clear forgets an account, after a sign-in or because it was unlocked. It
// tells whether there was a wait.
func (w *waits) clear(id string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	x := w.known[id]
	delete(w.known, id)
	return x != nil && now.Before(x.until)
}

func (w *waits) clean(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, x := range w.known {
		if x.over(now) {
			delete(w.known, key)
		}
	}
	for e := w.order.Front(); e != nil; {
		x, next := e.Value.(*wait), e.Next()
		if x.over(now) {
			w.remove(x.key, false)
		}
		e = next
	}
}
