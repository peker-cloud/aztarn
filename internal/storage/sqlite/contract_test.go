// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"errors"
	"math"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
)

// testOptions are those of an empty data directory. A path can hold any
// character.
func testOptions(t *testing.T) Options {
	return Options{Dir: filepath.Join(t.TempDir(), "data #1 100%"), Metrics: metrics.New(), ReadTimeout: func() time.Duration { return 30 * time.Second }}
}

// openStore opens the storage with today and the given days.
func openStore(t *testing.T, o Options, days ...storage.Date) *Store {
	t.Helper()
	clk := o.Clock
	if clk == nil {
		clk = clock.Real()
	}
	s, err := Open(t.Context(), o, StartOptions{Days: append(days, storage.DateOf(clk.Now()))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func closeStore(t *testing.T, s interface{ Close() error }) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// Requirements: 003/FR-004, 003/FR-006, 003/FR-016, 003/FR-025, 003/FR-027, 003/FR-028, 003/FR-029, 004/FR-003, 004/FR-018, 004/FR-033, 004/FR-035, 006/FR-036, 006/FR-041
func TestContract(t *testing.T) {
	t.Parallel()
	contracttest.Run(t, func(t *testing.T) *contracttest.Backend {
		var slow atomic.Int64
		var paused atomic.Bool
		o := testOptions(t)
		// The short limit is for the reads that are made slow: a busy test
		// machine can need longer for the others.
		o.ReadTimeout = func() time.Duration {
			if slow.Load() > 0 {
				return contracttest.ReadTimeout
			}
			return 30 * time.Second
		}
		o.Paused = paused.Load
		s := openStore(t, o)
		s.slow = func() time.Duration { return time.Duration(slow.Load()) }
		background := s.Background().(*Reader)
		t.Cleanup(background.Release)
		return &contracttest.Backend{
			Writer: s, Reader: s.Reader, Background: background, Maintainer: s.Maintenance(),
			FailAfter: func(n int) {
				s.fault = func(step string, i int) error {
					if step == stepRecord && i == n || step == stepJournal {
						s.fault = nil
						return errors.New("injected failure")
					}
					return nil
				}
			},
			SlowReads: func(d time.Duration) { slow.Store(int64(d)) },
			AfterDays: func(fn func()) {
				s.Reader.chosen = func() {
					s.Reader.chosen = nil
					fn()
				}
			},
			AfterDetailDays: func(fn func()) {
				background.chosen = func() {
					background.chosen = nil
					fn()
				}
			},
			Pause: paused.Store,
		}
	})
}

func callAt(id byte, at time.Time) *writeq.CallRecord {
	return &writeq.CallRecord{UUID: writeq.UUID{id}, Day: storage.DateOf(at), CallID: "c", CloseReason: "bye", FirstAt: at, LastAt: at, Nodes: []string{"edge-a"}, Detail: []byte{1}}
}

func readCall(t *testing.T, s *Store, r *writeq.CallRecord) *storage.StoredCall {
	t.Helper()
	c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: r.UUID, Day: r.Day}, access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A record whose day was closed while it waited is stored under the
// current day and counted; the call keeps its times.
//
// Requirements: 003/FR-010, 003/FR-025
func TestClosedDay(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	old, never := today.Add(-5), today.Add(-40)
	s := openStore(t, o, old)
	if _, err := s.Maintenance().Freeze(t.Context(), storage.TypeDetail, old); err != nil {
		t.Fatal(err)
	}
	a, b := callAt(1, old.Time().Add(time.Hour)), callAt(2, never.Time())
	late := &writeq.LateAddition{UUID: writeq.UUID{3}, CallUUID: a.UUID, Day: old, Detail: []byte{1}}
	minute := &writeq.AggregateRows{Rows: []writeq.AggregateRow{{RowID: "r", Minute: never.Time(), Kind: writeq.KindOutcome, Name: "answered", Count: 4}}}
	if err := s.Write(t.Context(), []writeq.Record{a, b, late, minute}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*writeq.CallRecord{a, b} {
		if c := readCall(t, s, r); c.State == storage.StateNotFound || c.Row.Day != today || !c.Row.FirstAt.Equal(r.FirstAt.Truncate(time.Microsecond)) {
			t.Errorf("call %v: %+v", r.UUID, c)
		}
	}
	p, err := s.ListCalls(t.Context(), storage.CallRange{From: never.Time(), To: never.Add(1).Time(), Limit: 10})
	if err != nil || len(p.Rows) != 1 {
		t.Errorf("listed by its start: %v %+v", err, p)
	}
	v, err := s.ReadAggregates(t.Context(), storage.AggregateRange{Type: storage.TypeMinute, From: never.Time(), To: never.Add(1).Time(), Limit: 10})
	if err != nil || len(v.Values) != 1 || v.Values[0].Count != 4 {
		t.Errorf("aggregate of a closed day: %v %+v", err, v)
	}
	if n := o.Metrics.Counter("collector_storage_redirected_total", storage.RedirectClosed).Value(); n != 4 {
		t.Errorf("%d records counted, want 4", n)
	}
	// Without the current day nothing can be stored, and nothing is lost.
	if _, err := s.files.ops.write.Exec("DELETE FROM storage_day WHERE day = ?", today.String()); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), []writeq.Record{callAt(9, time.Now())}); !errors.Is(err, storage.ErrUnavailable) || !strings.Contains(err.Error(), "not prepared") {
		t.Errorf("day not prepared: %v", err)
	}
}

// Values that a database would refuse do not stop the batch they are in.
//
// Requirements: 003/FR-002, 003/FR-027
func TestHostileValues(t *testing.T) {
	t.Parallel()
	s := openStore(t, testOptions(t))
	bad := "a\x00b\xff" + strings.Repeat("x", 9000)
	r := callAt(1, time.Now())
	r.CallID, r.CloseReason, r.Nodes, r.UserAgents = bad, bad, []string{bad}, []string{bad}
	r.Caller, r.CallerDigits, r.Outcome = &bad, &bad, &bad
	r.CallerRev, r.CalleeRev, r.FromURI = &bad, &bad, &bad
	n, big := -5, int64(-1)
	r.FinalStatus, r.ReleaseStatus, r.SetupMS, r.DurationMS = &n, &n, &big, &big
	r.Hops, r.Flows = math.MaxInt, -1
	r.RTPFwd = &writeq.RTPTotals{Packets: math.MaxUint64, Bytes: math.MaxUint64}
	src := netip.MustParseAddrPort("[fe80::1%eth0]:5060")
	r.Src, r.Dst = &src, &netip.AddrPort{}
	r.Overflow = map[string]uint64{bad: math.MaxUint64}
	r.Corrections = []writeq.Correction{{Node: bad, Confidence: math.NaN()}}
	r.Detail = nil // an empty block is stored as empty, not as one over the limit
	batch := []writeq.Record{
		r, &writeq.AggregateRows{Rows: []writeq.AggregateRow{{RowID: bad, Minute: time.Now(), Node: bad, SourceAddr: bad, Kind: writeq.KindMethod, Name: bad, Count: math.MaxUint64}}},
		&writeq.NonInviteTx{UUID: writeq.UUID{4}, Day: r.Day, StartAt: time.Now(), Node: bad, Method: bad, FinalStatus: &n, Src: src, Dst: src, FromURI: &bad},
	}
	if err := s.Write(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	c := readCall(t, s, r)
	if want := "a\uFFFDb\uFFFD"; !strings.HasPrefix(c.Row.CallID, want) || c.Row.FinalStatus != nil || c.Row.SetupMS != nil || c.Row.Dst != nil || c.Row.Src.Addr() != src.Addr().WithZone("") {
		t.Errorf("stored as %+v", c.Row)
	}
}
