// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"sync"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// MediaQueue holds live-forward chunks for the session, bounded in bytes
// and separate from the batch queue (R-14). A chunk that does not fit is
// dropped: live audio is worthless late.
type MediaQueue struct {
	mu      sync.Mutex
	max     int
	size    int
	frames  []mediaFrame
	ready   chan struct{}
	Dropped uint64
}

type mediaFrame struct {
	f    *agentv1.Frame
	size int
}

// NewMediaQueue returns a queue bounded to max bytes.
func NewMediaQueue(max int) *MediaQueue {
	return &MediaQueue{max: max, ready: make(chan struct{}, 1)}
}

// Push queues a chunk of the given encoded size.
func (q *MediaQueue) Push(f *agentv1.Frame, size int) bool {
	q.mu.Lock()
	if q.size+size > q.max {
		q.Dropped++
		q.mu.Unlock()
		return false
	}
	q.frames = append(q.frames, mediaFrame{f, size})
	q.size += size
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return true
}

// Ready is signaled after a push.
func (q *MediaQueue) Ready() <-chan struct{} { return q.ready }

// Pop returns the oldest chunk, or nil.
func (q *MediaQueue) Pop() *agentv1.Frame {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.frames) == 0 {
		return nil
	}
	m := q.frames[0]
	q.frames[0] = mediaFrame{}
	q.frames = q.frames[1:]
	q.size -= m.size
	return m.f
}

// Clear drops everything queued (the connection was lost).
func (q *MediaQueue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.frames, q.size = nil, 0
}

// Bytes returns the queued bytes.
func (q *MediaQueue) Bytes() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.size
}
