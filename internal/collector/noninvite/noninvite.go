// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package noninvite joins non-INVITE requests and their responses into
// transactions when they are stored in full (spec 003 R-14).
//
// Only HEP sources send these messages. Agents send counts, so their
// requests appear in the aggregates alone. The aggregates count every
// message, stored or not.
package noninvite

import (
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Limits of a tracker (R-14).
const (
	// Timeout is how long a transaction waits for its final response: 64
	// times T1, as the timers B and F of RFC 3261.
	Timeout = 32 * time.Second
	// MaxOpen is the number of open transactions of one tracker.
	MaxOpen = 10_000
	// MaxMessages and MaxBytes bound what is kept of one transaction; more
	// messages are only counted in it.
	MaxMessages = 32
	MaxBytes    = 64 << 10
	// MaxOpenBytes bounds the messages kept by one tracker.
	MaxOpenBytes = 32 << 20
)

// Transaction is a request with its responses.
type Transaction struct {
	Items    []ingest.Item // the first is the request
	Messages int           // all of them, kept or not
	Final    *ingest.Item  // the final response, nil without one

	bytes  int
	opened time.Time
}

// key identifies a transaction. The Call-ID separates requests of old
// clients without a Via branch.
type key struct {
	node, branch, callID, method string
	cseq                         uint32
}

// Quota is storage.non_invite_tx.max_per_day, shared by every tracker. It
// counts since the collector started: a restart begins a new count.
type Quota struct {
	max func() int
	clk clock.Clock

	mu   sync.Mutex
	day  storage.Date
	used int
}

// NewQuota returns a quota of max transactions per UTC day.
func NewQuota(max func() int, clk clock.Clock) *Quota { return &Quota{max: max, clk: clk} }

func (q *Quota) take() bool {
	today := storage.DateOf(q.clk.Now())
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.day != today {
		q.day, q.used = today, 0
	}
	if q.used >= q.max() {
		return false
	}
	q.used++
	return true
}

// Tracker joins the messages of one shard. A message and its responses
// share a Call-ID, so they reach the same shard.
type Tracker struct {
	enabled func() bool // non_invite.store_full
	quota   *Quota
	emit    func(*Transaction)
	clk     clock.Clock
	noOpen  *metrics.Counter
	noDay   *metrics.Counter

	mu    sync.Mutex
	open  map[key]*Transaction
	order []entry // open and ended transactions, oldest first
	ended map[key]bool
	bytes int
}

type entry struct {
	k  key
	at time.Time
}

// New returns a tracker that hands ended transactions to emit.
func New(enabled func() bool, q *Quota, emit func(*Transaction), clk clock.Clock, reg *metrics.Registry) *Tracker {
	return &Tracker{
		enabled: enabled, quota: q, emit: emit, clk: clk, open: map[key]*Transaction{}, ended: map[key]bool{},
		noOpen: reg.Counter("collector_drops_total", metrics.ReasonNonInviteOpen), noDay: reg.Counter("collector_drops_total", metrics.ReasonNonInviteDay),
	}
}

// Item takes a message that belongs to no call. Anything but a SIP message
// of a HEP source is ignored.
func (t *Tracker) Item(it ingest.Item) {
	m := it.SIP
	if m == nil || it.Source != ingest.SourceHEP || m.CSeqMethod == "ACK" { // an ACK has no response
		return
	}
	k := key{node: it.Node, branch: string(m.ViaBranch), callID: string(it.CallID), method: m.CSeqMethod, cseq: m.CSeq}
	if done := t.add(k, it); done != nil {
		t.emit(done)
	}
}

// add returns the transaction that it ends, if any.
func (t *Tracker) add(k key, it ingest.Item) *Transaction {
	m := it.SIP
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.open[k]
	if x == nil {
		// A repeated request after the final response belongs to the
		// transaction that was stored; a response alone has no request.
		if !m.IsRequest || t.ended[k] || !t.enabled() {
			return nil
		}
		if len(t.open) >= MaxOpen || t.bytes+len(m.Raw) > MaxOpenBytes {
			t.noOpen.Inc()
			return nil
		}
		if !t.quota.take() {
			t.noDay.Inc()
			return nil
		}
		x = &Transaction{opened: t.clk.Now()}
		t.open[k] = x
		t.order = append(t.order, entry{k, x.opened})
	}
	x.Messages++
	final := !m.IsRequest && m.Status >= 200
	n := len(m.Raw)
	// The final response is kept even when there were many messages.
	if len(x.Items) == 0 || final || len(x.Items) < MaxMessages-1 && x.bytes+n <= MaxBytes && t.bytes+n <= MaxOpenBytes {
		x.Items = append(x.Items, it)
		x.bytes += n
		t.bytes += n
	}
	if !final {
		return nil
	}
	x.Final = &x.Items[len(x.Items)-1]
	t.end(k, x)
	t.ended[k] = true
	return x
}

func (t *Tracker) end(k key, x *Transaction) {
	delete(t.open, k)
	t.bytes -= x.bytes
}

// Expire ends the transactions that waited for Timeout.
func (t *Tracker) Expire(now time.Time) {
	t.expire(func(at time.Time) bool { return now.Sub(at) >= Timeout })
}

// Flush ends every open transaction (stop).
func (t *Tracker) Flush() { t.expire(func(time.Time) bool { return true }) }

func (t *Tracker) expire(due func(time.Time) bool) {
	var out []*Transaction
	t.mu.Lock()
	// Ended keys are forgotten with the time, or when there are too many.
	n := 0
	for n < len(t.order) && (due(t.order[n].at) || len(t.order)-n > 2*MaxOpen) {
		k := t.order[n].k
		if x := t.open[k]; x != nil {
			if !due(t.order[n].at) {
				break
			}
			t.end(k, x)
			out = append(out, x)
		}
		delete(t.ended, k)
		n++
	}
	t.order = append([]entry(nil), t.order[n:]...)
	t.mu.Unlock()
	for _, x := range out {
		t.emit(x)
	}
}

// Len returns the number of open transactions.
func (t *Tracker) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.open)
}
