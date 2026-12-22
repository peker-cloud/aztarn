// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"sync"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// DefaultQueueBytes is queue.max_bytes.
const DefaultQueueBytes = 8 << 20

// Entry is one encoded batch waiting for its acknowledgment (data-model.md,
// Queue entry).
type Entry struct {
	Seq     uint64
	Encoded []byte // a marshaled BatchEnvelope
	Counts  batch.Counts
	Drops   []*agentv1.DropRecord // the batch's own drop records
	At      int64                 // when the batch was closed, ns since the Unix epoch
	Sent    bool
}

// Queue holds encoded batches until the collector acknowledges them. The
// pipeline pushes; the session sends, acknowledges and resends.
type Queue struct {
	mu        sync.Mutex
	max       int
	entries   []*Entry
	size      int
	lastAcked uint64
	acked     bool
	ready     chan struct{}
	lost      []*agentv1.DropRecord

	DroppedBatches uint64
}

// NewQueue returns a queue bounded by the total encoded size.
func NewQueue(maxBytes int) *Queue {
	if maxBytes <= 0 {
		maxBytes = DefaultQueueBytes
	}
	return &Queue{max: maxBytes, ready: make(chan struct{}, 1)}
}

// Push adds a batch. When the queue is over its size, the oldest batches
// are dropped (sent or not) and their counts returned, for the
// drops{reason="queue_full"} records of the next batch. The newest batch
// is always kept.
func (q *Queue) Push(e *Entry) (dropped batch.Counts, n int) {
	q.mu.Lock()
	q.entries = append(q.entries, e)
	q.size += len(e.Encoded)
	for q.size > q.max && len(q.entries) > 1 {
		old := q.entries[0]
		q.entries[0] = nil
		q.entries = q.entries[1:]
		q.size -= len(old.Encoded)
		dropped = addCounts(dropped, old.Counts)
		q.lost = append(q.lost, old.Drops...)
		n++
	}
	q.DroppedBatches += uint64(n)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return dropped, n
}

func addCounts(a, b batch.Counts) batch.Counts {
	a.SIP += b.SIP
	a.Flows += b.Flows
	a.Fingerprints += b.Fingerprints
	a.Closes += b.Closes
	a.RTCP += b.RTCP
	a.NonInvite += b.NonInvite
	a.Drops += b.Drops
	return a
}

// TakeLostDrops returns, and forgets, the drop records carried by batches
// the queue dropped, so that the next batch carries them again and the
// collector's drop totals stay exact.
func (q *Queue) TakeLostDrops() []*agentv1.DropRecord {
	q.mu.Lock()
	defer q.mu.Unlock()
	l := q.lost
	q.lost = nil
	return l
}

// Ready is signaled after a push.
func (q *Queue) Ready() <-chan struct{} { return q.ready }

// Next returns the oldest batch not sent on this connection and marks it
// sent, or nil.
func (q *Queue) Next() *Entry {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.entries {
		if !e.Sent {
			e.Sent = true
			return e
		}
	}
	return nil
}

// Ack removes every batch up to and including seq (cumulative).
func (q *Queue) Ack(seq uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.dropUpTo(seq)
	if !q.acked || seq > q.lastAcked {
		q.lastAcked, q.acked = seq, true
	}
}

func (q *Queue) dropUpTo(seq uint64) {
	i := 0
	for i < len(q.entries) && q.entries[i].Seq <= seq {
		q.size -= len(q.entries[i].Encoded)
		q.entries[i] = nil
		i++
	}
	q.entries = q.entries[i:]
}

// Resume prepares a new connection: batches below from are already held
// by the collector and removed; the rest are sent again in order.
func (q *Queue) Resume(from uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if from > 0 {
		q.dropUpTo(from - 1)
	}
	for _, e := range q.entries {
		e.Sent = false
	}
}

// Oldest returns when the oldest batch in the queue was closed.
func (q *Queue) Oldest() (int64, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.entries) == 0 {
		return 0, false
	}
	return q.entries[0].At, true
}

// InFlight returns the number of batches sent and not yet acknowledged.
func (q *Queue) InFlight() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, e := range q.entries {
		if e.Sent {
			n++
		}
	}
	return n
}

// SetMax changes the size bound (queue.max_bytes on reload). Shrinking
// drops the oldest batches like Push does and returns their counts.
func (q *Queue) SetMax(maxBytes int) (dropped batch.Counts, n int) {
	if maxBytes <= 0 {
		maxBytes = DefaultQueueBytes
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.max = maxBytes
	for q.size > q.max && len(q.entries) > 0 {
		old := q.entries[0]
		q.entries[0] = nil
		q.entries = q.entries[1:]
		q.size -= len(old.Encoded)
		dropped = addCounts(dropped, old.Counts)
		q.lost = append(q.lost, old.Drops...)
		n++
	}
	q.DroppedBatches += uint64(n)
	return dropped, n
}

// Max returns the size bound.
func (q *Queue) Max() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.max
}

// LastAcked returns the highest acknowledged sequence, if any.
func (q *Queue) LastAcked() (uint64, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastAcked, q.acked
}

// Len returns the number of batches and their total encoded size.
func (q *Queue) Len() (n, bytes int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.entries), q.size
}
