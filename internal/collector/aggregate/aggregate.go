// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package aggregate

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Kinds of data-model.md `Per-minute aggregate.kind`.
const (
	KindMethod  = writeq.KindMethod  // non-INVITE messages
	KindOutcome = writeq.KindOutcome // calls
)

// ParseKind accepts only the values of data-model.md.
func ParseKind(s string) (string, error) {
	if s == KindMethod || s == KindOutcome {
		return s, nil
	}
	return "", fmt.Errorf("%q is not an aggregate kind", s)
}

const (
	// MaxName bounds `Per-minute aggregate.name`.
	MaxName = 32
	// FlushDelay is how long after its end a minute is flushed (R-14).
	FlushDelay = 10 * time.Second
	// Other is the node and name of contributions beyond the key cap.
	Other = "other"
	// ReasonKeysCap counts contributions folded into Other.
	ReasonKeysCap = "aggregate_keys_cap"
	// FlushEvery is how often Run checks for minutes to flush.
	FlushEvery = 5 * time.Second
)

type key struct{ node, src, kind, name string }

// Aggregator counts per minute, node, source address and method or call
// outcome, and flushes minute m at m + 1 min + 10 s. A contribution to a
// minute already flushed becomes a correction row at the next flush:
// every write is an insert (R-14).
type Aggregator struct {
	push func(writeq.Record)
	reg  *metrics.Registry
	clk  clock.Clock

	mu      sync.Mutex
	open    map[int64]map[key]uint64 // minute (unix seconds) → counts
	fixes   map[int64]map[key]uint64 // corrections to flushed minutes
	flushed int64                    // minutes ≤ flushed were written; math.MinInt64 at first
	started bool
	keyCap  int
	seq     uint64
}

// New returns an aggregator handing its rows to push. keyCap bounds the
// keys of one minute (limits.aggregate_keys).
func New(push func(writeq.Record), keyCap int, clk clock.Clock, reg *metrics.Registry) *Aggregator {
	if reg == nil {
		reg = metrics.New()
	}
	// Row IDs contain seq: it begins with the time, so that a collector
	// that restarts within a minute does not repeat the IDs of the last run.
	return &Aggregator{push: push, reg: reg, clk: clk, seq: uint64(clk.Now().UnixNano()), open: map[int64]map[key]uint64{}, fixes: map[int64]map[key]uint64{}, keyCap: keyCap}
}

// SetKeyCap changes limits.aggregate_keys (SIGHUP).
func (a *Aggregator) SetKeyCap(n int) {
	a.mu.Lock()
	a.keyCap = n
	a.mu.Unlock()
}

func name(s string) string {
	if len(s) > MaxName {
		return s[:MaxName]
	}
	return s
}

// Add counts n under its minute and key.
func (a *Aggregator) Add(at time.Time, node string, src netip.Addr, kind, nm string, n uint64) {
	if n == 0 {
		return
	}
	m := at.UTC().Truncate(time.Minute).Unix()
	k := key{node: node, kind: kind, name: name(nm)}
	if src.IsValid() {
		k.src = src.Unmap().String()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	target := a.open
	if a.started && m <= a.flushed {
		target = a.fixes
	}
	counts := target[m]
	if counts == nil {
		counts = map[key]uint64{}
		target[m] = counts
	}
	if _, ok := counts[k]; !ok && a.keyCap > 0 && len(counts) >= a.keyCap {
		k = key{node: Other, kind: kind, name: Other}
		a.reg.Counter("collector_drops_total", ReasonKeysCap).Inc()
	}
	counts[k] += n
}

// Call counts a closed call's outcome in the minute it started.
func (a *Aggregator) Call(c *assembly.Call) {
	node := ""
	if len(c.Hops) > 0 && len(c.Hops[0].Observations) > 0 {
		node = c.Hops[0].First().Node
	} else if len(c.Nodes) > 0 {
		node = c.Nodes[0]
	}
	a.Add(time.Unix(0, c.FirstNS), node, c.Src.Addr(), KindOutcome, c.Result(), 1)
}

// Dropped counts an initial INVITE dropped at the active-call cap, by its
// capture minute. A retransmission of it is dropped, and counted, again.
func (a *Aggregator) Dropped(it *ingest.Item) {
	a.Add(time.Unix(0, it.CaptureNS), it.Node, it.SIP.Src.Addr(), KindOutcome, assembly.OutcomeDropped, 1)
}

// Item counts a non-INVITE input: an agent NonInviteRow, or a SIP message
// outside an INVITE dialog (HEP), by method or response class (FR-013).
func (a *Aggregator) Item(it ingest.Item) {
	switch {
	case it.NonInvite != nil:
		r := it.NonInvite
		src, _ := netip.AddrFromSlice(r.GetSourceIp())
		a.Add(time.Unix(0, r.GetFirstAtNs()), it.Node, src, KindMethod, r.GetMethodOrClass(), r.GetCount())
	case it.SIP != nil:
		nm := it.SIP.Method
		if !it.SIP.IsRequest {
			nm = strconv.Itoa(it.SIP.Status/100) + "xx"
		}
		a.Add(time.Unix(0, it.CaptureNS), it.Node, it.SIP.Src.Addr(), KindMethod, nm, 1)
	}
}

// Pending calls add for the outcomes that Flush did not write yet, of the
// nodes of a scope.
func (a *Aggregator) Pending(s access.Scope, add func(minute time.Time, outcome string, n uint64)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, minutes := range []map[int64]map[key]uint64{a.open, a.fixes} {
		for m, counts := range minutes {
			for k, n := range counts {
				if k.kind == KindOutcome && s.AllowsNode(k.node) {
					add(time.Unix(m, 0).UTC(), k.name, n)
				}
			}
		}
	}
}

// Flush writes every minute whose flush time passed, and the corrections
// gathered since the last flush.
func (a *Aggregator) Flush(now time.Time) { a.flush(now, false) }

// FlushAll writes everything, open minutes included (stop).
func (a *Aggregator) FlushAll(now time.Time) { a.flush(now, true) }

func (a *Aggregator) flush(now time.Time, all bool) {
	due := now.Add(-time.Minute - FlushDelay).UTC().Truncate(time.Minute).Unix()
	a.mu.Lock()
	var rows []writeq.AggregateRow
	a.seq++
	seq := a.seq
	take := func(src map[int64]map[key]uint64, correction bool, limit int64) {
		minutes := make([]int64, 0, len(src))
		for m := range src {
			if all || m <= limit {
				minutes = append(minutes, m)
			}
		}
		slices.Sort(minutes)
		for _, m := range minutes {
			for k, n := range src[m] {
				rows = append(rows, row(m, k, n, correction, seq))
			}
			delete(src, m)
		}
	}
	take(a.fixes, true, 1<<62)
	take(a.open, false, due)
	if !a.started || due > a.flushed {
		a.flushed, a.started = due, true
	}
	if all {
		// Everything was written; later contributions are corrections.
		for m := range a.open {
			a.flushed = max(a.flushed, m)
		}
	}
	a.mu.Unlock()
	if len(rows) == 0 {
		return
	}
	slices.SortFunc(rows, func(x, y writeq.AggregateRow) int {
		if c := x.Minute.Compare(y.Minute); c != 0 {
			return c
		}
		return compareKeys(x, y)
	})
	a.push(&writeq.AggregateRows{Rows: rows})
}

func compareKeys(x, y writeq.AggregateRow) int {
	for _, p := range [][2]string{{x.Node, y.Node}, {x.SourceAddr, y.SourceAddr}, {x.Kind, y.Kind}, {x.Name, y.Name}} {
		if p[0] != p[1] {
			if p[0] < p[1] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// row builds a row whose ID hashes its key and the flush sequence, so a
// retried write is skipped and a correction is a new row.
func row(m int64, k key, n uint64, correction bool, seq uint64) writeq.AggregateRow {
	h := sha256.New()
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(m))
	binary.BigEndian.PutUint64(b[8:], seq)
	h.Write(b[:])
	for _, s := range []string{k.node, k.src, k.kind, k.name} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return writeq.AggregateRow{
		RowID: hex.EncodeToString(h.Sum(nil)[:16]), Minute: time.Unix(m, 0).UTC(), Node: k.node, SourceAddr: k.src,
		Kind: k.kind, Name: k.name, Count: n, Correction: correction,
	}
}

// Run flushes every FlushEvery until ctx ends, then writes everything.
func (a *Aggregator) Run(ctx context.Context) {
	t := a.clk.NewTicker(FlushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			a.FlushAll(a.clk.Now())
			return
		case now := <-t.C():
			a.Flush(now)
		}
	}
}
