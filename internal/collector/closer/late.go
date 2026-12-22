// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"crypto/rand"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// ReasonLateDropped counts late messages that are not stored
// (collector_drops_total).
const ReasonLateDropped = "late_dropped"

// LateLimits are shared by the late indexes of all shards and change on
// SIGHUP.
type LateLimits struct {
	window  atomic.Int64 // assembly.late_window
	entries atomic.Int64 // limits.late_index, per shard
}

// NewLateLimits splits limits.late_index evenly between shards.
func NewLateLimits(window time.Duration, total, shards int) *LateLimits {
	l := &LateLimits{}
	l.Set(window, total, shards)
	return l
}

// Set changes the limits.
func (l *LateLimits) Set(window time.Duration, total, shards int) {
	l.window.Store(int64(window))
	l.entries.Store(int64(max(1, total/max(1, shards))))
}

type lateEntry struct {
	callID   string
	uuid     assembly.UUID
	closedAt int64 // collector clock
	gone     bool  // replaced or evicted; skipped in the FIFO
}

// Late is the late index of one shard (research R-14): closed calls stay
// indexed by Call-ID. A message within assembly.late_window of the close
// becomes a LateAddition record; one after it is counted late_dropped.
// Entries are kept for twice the window so late_dropped can be counted,
// and the oldest are evicted beyond limits.late_index (counted
// late_dropped). Only its shard goroutine uses it.
type Late struct {
	lim  *LateLimits
	push func(writeq.Record)
	enc  *Closer
	drop *metrics.Counter

	idx  map[string]*lateEntry
	fifo []*lateEntry // close order
	head int
}

// NewLate returns the late index of one shard.
func (cl *Closer) NewLate(lim *LateLimits, reg *metrics.Registry) *Late {
	return &Late{lim: lim, push: cl.push, enc: cl, drop: reg.Counter("collector_drops_total", ReasonLateDropped), idx: map[string]*lateEntry{}}
}

// Len returns the number of indexed calls.
func (l *Late) Len() int { return len(l.idx) }

// Closed implements assembly.Late.
func (l *Late) Closed(c *assembly.Call, now time.Time) {
	nowNS := now.UnixNano()
	l.expire(nowNS)
	if old := l.idx[c.CallID]; old != nil {
		old.gone = true
	}
	e := &lateEntry{callID: c.CallID, uuid: c.UUID, closedAt: nowNS}
	l.idx[c.CallID] = e
	l.fifo = append(l.fifo, e)
	for limit := int(l.lim.entries.Load()); len(l.idx) > limit; {
		v := l.pop()
		delete(l.idx, v.callID)
		l.drop.Inc()
	}
}

// advance drops the FIFO head.
func (l *Late) advance() {
	l.fifo[l.head] = nil
	l.head++
	if l.head == len(l.fifo) {
		l.fifo, l.head = l.fifo[:0], 0
	} else if l.head > 1024 && l.head*2 > len(l.fifo) {
		l.fifo = append([]*lateEntry(nil), l.fifo[l.head:]...)
		l.head = 0
	}
}

// pop removes and returns the oldest live entry.
func (l *Late) pop() *lateEntry {
	for {
		e := l.fifo[l.head]
		l.advance()
		if !e.gone {
			e.gone = true
			return e
		}
	}
}

// expire forgets entries older than twice the window.
func (l *Late) expire(nowNS int64) {
	keep := 2 * l.lim.window.Load()
	for l.head < len(l.fifo) {
		e := l.fifo[l.head]
		if !e.gone && nowNS-e.closedAt <= keep {
			return
		}
		if !e.gone {
			delete(l.idx, e.callID)
		}
		l.advance()
	}
}

// Message implements assembly.Late.
func (l *Late) Message(it *ingest.Item, correctedNS int64, corr clockcorr.Record, now time.Time) bool {
	nowNS := now.UnixNano()
	l.expire(nowNS)
	e := l.idx[string(it.CallID)]
	if e == nil || it.SIP == nil {
		return false
	}
	if nowNS-e.closedAt > l.lim.window.Load() {
		l.drop.Inc()
		return true
	}
	m := it.SIP
	k := assembly.KeyOf(m)
	hop := &callv1.Hop{Key: keyPB(k), Uncorrected: corr.Source != clockcorr.Measured && corr.Source != clockcorr.Estimated}
	hop.Observations = append(hop.Observations, observationPB(it.Node, it.CaptureNS, correctedNS, corr, m.Src, m.Dst, m.Transport, m.Raw))
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	add := &callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: id[:], CallUuid: e.uuid[:], Hops: []*callv1.Hop{hop}}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(add)
	if err != nil {
		l.drop.Inc()
		return true
	}
	l.push(&writeq.LateAddition{UUID: id, CallUUID: writeq.UUID(e.uuid), Detail: l.enc.enc.EncodeAll(b, nil)})
	return true
}

// DecodeLate decompresses and decodes a late addition.
func DecodeLate(detail []byte) (*callv1.LateAddition, error) {
	b, err := decoder.DecodeAll(detail, nil)
	if err != nil {
		return nil, err
	}
	d := &callv1.LateAddition{}
	if err := proto.Unmarshal(b, d); err != nil {
		return nil, err
	}
	return d, nil
}
