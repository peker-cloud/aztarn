// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
)

// Requirements: 001/FR-019
func TestQueueDefaults(t *testing.T) {
	if q := NewQueue(0); q.Max() != 8<<20 {
		t.Errorf("default %d", q.Max())
	}
}

// Dropping the oldest batches returns their per-kind counts, sent or not.
//
// Requirements: 001/FR-019
func TestQueueDropOldestCounts(t *testing.T) {
	q := NewQueue(250)
	q.Push(&Entry{Seq: 1, Encoded: make([]byte, 100), Counts: batch.Counts{SIP: 3, Closes: 1}})
	q.Push(&Entry{Seq: 2, Encoded: make([]byte, 100), Counts: batch.Counts{Flows: 5, RTCP: 2}})
	q.Next() // batch 1 is in flight
	dropped, n := q.Push(&Entry{Seq: 3, Encoded: make([]byte, 100), Counts: batch.Counts{SIP: 1}})
	if n != 1 || dropped != (batch.Counts{SIP: 3, Closes: 1}) {
		t.Errorf("first drop %d %+v", n, dropped)
	}
	dropped, n = q.Push(&Entry{Seq: 4, Encoded: make([]byte, 200), Counts: batch.Counts{NonInvite: 7}})
	if n != 2 || dropped != (batch.Counts{SIP: 1, Flows: 5, RTCP: 2}) {
		t.Errorf("second drop %d %+v", n, dropped)
	}
	if nb, size := q.Len(); nb != 1 || size != 200 || q.DroppedBatches != 3 {
		t.Errorf("left %d batches, %d bytes, dropped %d", nb, size, q.DroppedBatches)
	}
}

// Shrinking queue.max_bytes on reload drops the oldest batches at once.
//
// Requirements: 001/FR-019
func TestQueueShrink(t *testing.T) {
	q := NewQueue(1000)
	for seq := uint64(1); seq <= 5; seq++ {
		q.Push(&Entry{Seq: seq, Encoded: make([]byte, 100), Counts: batch.Counts{SIP: int(seq)}})
	}
	dropped, n := q.SetMax(250)
	if n != 3 || dropped.SIP != 1+2+3 || q.Max() != 250 {
		t.Errorf("shrink: %d %+v", n, dropped)
	}
	if e := q.Next(); e.Seq != 4 {
		t.Errorf("oldest kept %d", e.Seq)
	}
	if _, n := q.SetMax(4000); n != 0 {
		t.Error("growing dropped batches")
	}
}

// After reconnection the batches from resume_from_seq are sent again in
// order; older ones were already held by the collector.
//
// Requirements: 001/FR-019
func TestQueueResume(t *testing.T) {
	q := NewQueue(0)
	for seq := uint64(10); seq <= 15; seq++ {
		q.Push(entry(seq, 10))
	}
	for range 4 {
		q.Next()
	}
	q.Ack(11)
	if q.InFlight() != 2 {
		t.Errorf("in flight %d", q.InFlight())
	}
	// The connection is lost; the collector holds up to 12.
	q.Resume(13)
	var got []uint64
	for e := q.Next(); e != nil; e = q.Next() {
		got = append(got, e.Seq)
	}
	if len(got) != 3 || got[0] != 13 || got[1] != 14 || got[2] != 15 {
		t.Errorf("resent %v", got)
	}
	// resume_from_seq 0: the collector holds nothing of this boot.
	q.Resume(0)
	if e := q.Next(); e.Seq != 13 {
		t.Errorf("resend from start %d", e.Seq)
	}
}
