// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package batch

import (
	"time"
	"unsafe"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Defaults (data-model.md, Batch).
const (
	DefaultInterval = time.Second
	DefaultMaxBytes = 256 << 10
	arenaKeep       = 1 << 20 // arena capacity kept between batches
)

// Counts summarizes what a batch carries, for the queue and metrics.
type Counts struct {
	SIP, Flows, Fingerprints, Closes, RTCP, NonInvite, Drops int
}

// Encoded is a closed batch ready for the queue.
type Encoded struct {
	Seq          uint64
	Envelope     []byte // a marshaled BatchEnvelope, zstd inside
	Uncompressed int
	Counts       Counts
	// Drops are the batch's drop records, kept so that they are carried to
	// a later batch if this one is dropped from the queue.
	Drops []*agentv1.DropRecord
}

type dropKey struct{ reason, kind string }

// Builder assembles batches. It is owned by the pipeline goroutine.
type Builder struct {
	AgentID  string
	BootID   string
	Interval time.Duration
	MaxBytes int

	seq         uint64
	cur         agentv1.Batch
	counts      Counts
	size        int
	arena       []byte
	windowStart int64
	drops       map[dropKey]uint64
	dropOrder   []dropKey
	enc         *zstd.Encoder
	buf         []byte
}

// NewBuilder returns a builder whose first batch starts at now.
func NewBuilder(agentID, bootID string, interval time.Duration, maxBytes int, now int64) (*Builder, error) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1), zstd.WithLowerEncoderMem(true))
	if err != nil {
		return nil, err
	}
	return &Builder{
		AgentID: agentID, BootID: bootID, Interval: interval, MaxBytes: maxBytes,
		windowStart: now, drops: map[dropKey]uint64{}, enc: enc,
	}, nil
}

// Copy copies b into the batch arena; the copy is valid until the batch
// is flushed. SIP messages are copied once, here, out of the ring.
func (b *Builder) Copy(p []byte) []byte {
	if len(p) == 0 {
		return nil
	}
	if cap(b.arena)-len(b.arena) < len(p) {
		// A new arena; earlier copies keep the old one alive until the flush.
		b.arena = make([]byte, 0, max(2*cap(b.arena), len(p), 64<<10))
	}
	start := len(b.arena)
	b.arena = append(b.arena, p...)
	return b.arena[start:len(b.arena):len(b.arena)]
}

// String copies b into the arena and returns it as a string without a
// second allocation; it is valid until the batch is flushed.
func (b *Builder) String(p []byte) string {
	c := b.Copy(p)
	if len(c) == 0 {
		return ""
	}
	return unsafe.String(&c[0], len(c))
}

func (b *Builder) grow(n int) bool {
	b.size += n
	return b.size >= b.MaxBytes
}

// AddSIP adds a forwarded SIP message and reports whether the batch
// reached its size limit and should be flushed now.
func (b *Builder) AddSIP(m *agentv1.SipMessage) bool {
	b.cur.SipMessages = append(b.cur.SipMessages, m)
	b.counts.SIP++
	return b.grow(proto.Size(m))
}

// AddFlow adds a cumulative flow snapshot.
func (b *Builder) AddFlow(f *agentv1.FlowSnapshot) bool {
	b.cur.FlowSnapshots = append(b.cur.FlowSnapshots, f)
	b.counts.Flows++
	return b.grow(proto.Size(f))
}

// AddFingerprint adds a complete or partial fingerprint.
func (b *Builder) AddFingerprint(f *agentv1.Fingerprint) bool {
	b.cur.Fingerprints = append(b.cur.Fingerprints, f)
	b.counts.Fingerprints++
	return b.grow(proto.Size(f))
}

// AddClose adds a dialog's final record.
func (b *Builder) AddClose(c *agentv1.DialogClose) bool {
	b.cur.DialogCloses = append(b.cur.DialogCloses, c)
	b.counts.Closes++
	return b.grow(proto.Size(c))
}

// AddRTCP adds a parsed RTCP report with its raw bytes.
func (b *Builder) AddRTCP(r *agentv1.RtcpReport) bool {
	b.cur.RtcpReports = append(b.cur.RtcpReports, r)
	b.counts.RTCP++
	return b.grow(proto.Size(r))
}

// SetNonInvite sets the summary rows of the window.
func (b *Builder) SetNonInvite(rows []*agentv1.NonInviteRow) {
	b.cur.NonInviteSummary = rows
	b.counts.NonInvite = len(rows)
}

// Drop counts dropped items by reason and kind within the window.
func (b *Builder) Drop(reason, kind string, n uint64) {
	if n == 0 {
		return
	}
	k := dropKey{reason, kind}
	if _, ok := b.drops[k]; !ok {
		b.dropOrder = append(b.dropOrder, k)
	}
	b.drops[k] += n
}

// SetClock sets the clock status of the batch.
func (b *Builder) SetClock(c *agentv1.ClockStatus) { b.cur.Clock = c }

// SetMetrics sets the self metrics (sent every 60 s).
func (b *Builder) SetMetrics(m *agentv1.AgentMetrics) { b.cur.Metrics = m }

// Due reports whether the batch interval has passed.
func (b *Builder) Due(now int64) bool {
	return time.Duration(now-b.windowStart) >= b.Interval
}

// Empty reports whether the batch carries nothing.
func (b *Builder) Empty() bool {
	return b.counts == (Counts{}) && len(b.drops) == 0 && b.cur.Clock == nil && b.cur.Metrics == nil
}

// WindowStart returns the start of the open batch window.
func (b *Builder) WindowStart() int64 { return b.windowStart }

// Seq returns the sequence number the next batch will carry.
func (b *Builder) Seq() uint64 { return b.seq + 1 }

// Flush closes the batch at now, encodes and compresses it, and starts the
// next window. Empty windows still produce a batch, which carries the
// clock status and acts as a heartbeat for live views.
func (b *Builder) Flush(now int64) (*Encoded, error) {
	b.seq++
	cur := &b.cur
	cur.AgentId, cur.BootId, cur.Seq = b.AgentID, b.BootID, b.seq
	cur.WindowStartNs, cur.WindowEndNs = b.windowStart, now
	for _, k := range b.dropOrder {
		cur.Drops = append(cur.Drops, &agentv1.DropRecord{
			Reason: k.reason, Kind: k.kind, Count: b.drops[k], WindowStartNs: b.windowStart, WindowEndNs: now,
		})
	}
	counts := b.counts
	counts.Drops = len(cur.Drops)
	drops := cur.Drops
	raw, err := proto.MarshalOptions{}.MarshalAppend(b.buf[:0], cur)
	if err != nil {
		return nil, err
	}
	b.buf = raw
	env := &agentv1.BatchEnvelope{
		Seq: b.seq, Codec: agentv1.Codec_CODEC_ZSTD, UncompressedSize: uint32(len(raw)),
		Data: b.enc.EncodeAll(raw, nil),
	}
	out, err := proto.Marshal(env)
	if err != nil {
		return nil, err
	}
	// Reset for the next window.
	b.cur = agentv1.Batch{}
	b.counts, b.size = Counts{}, 0
	clear(b.drops)
	b.dropOrder = b.dropOrder[:0]
	if cap(b.arena) > arenaKeep {
		b.arena = nil
	}
	b.arena = b.arena[:0]
	b.windowStart = now
	return &Encoded{Seq: env.Seq, Envelope: out, Uncompressed: len(raw), Counts: counts, Drops: drops}, nil
}

// Decode reverses Flush, for tests and the collector stub.
func Decode(envelope []byte) (*agentv1.Batch, error) {
	var env agentv1.BatchEnvelope
	if err := proto.Unmarshal(envelope, &env); err != nil {
		return nil, err
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(64<<20))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	raw, err := dec.DecodeAll(env.Data, nil)
	if err != nil {
		return nil, err
	}
	var b agentv1.Batch
	return &b, proto.Unmarshal(raw, &b)
}
