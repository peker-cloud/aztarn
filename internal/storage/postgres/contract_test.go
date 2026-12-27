// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
)

// Requirements: 003/FR-004, 003/FR-006, 003/FR-025, 003/FR-027, 003/FR-028, 003/FR-029, 004/FR-003, 004/FR-018, 004/FR-033, 004/FR-035, 006/FR-036, 006/FR-041
func TestContract(t *testing.T) {
	t.Parallel()
	contracttest.Run(t, func(t *testing.T) *contracttest.Backend {
		d := newDatabase(t)
		// The short limit is for the reads that are made slow: a busy test
		// machine can need longer for the others.
		var slow, paused atomic.Bool
		d.ReadTimeout = func() time.Duration {
			if slow.Load() {
				return contracttest.ReadTimeout
			}
			return 30 * time.Second
		}
		d.Paused = paused.Load
		s := d.open(t)
		admin := d.as(t, d.Admin)
		background := s.Background().(*Reader)
		t.Cleanup(background.Release)
		return &contracttest.Backend{
			Writer: s.Writer, Reader: s.Reader, Background: background, Maintainer: d.maintenance(t),
			FailAfter: func(n int) {
				s.Writer.fault = func(row int) error {
					if row == n || row < 0 {
						s.Writer.fault = nil
						return errors.New("injected failure")
					}
					return nil
				}
			},
			SlowReads: func(d time.Duration) {
				slow.Store(d > 0)
				sql := "ROLLBACK"
				if d > 0 { // readers wait inside the server
					sql = "BEGIN; LOCK TABLE calls.call, calls.call_detail, calls.minute_aggregate, ops.storage_day IN ACCESS EXCLUSIVE MODE"
				}
				if _, err := admin.Exec(t.Context(), sql); err != nil {
					t.Fatal(err)
				}
			},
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

// cutConn is a connection to the server that is lost at a chosen moment.
type cutConn struct {
	net.Conn
	cut *cutter
}

type cutter struct {
	mode  atomic.Int32
	conns atomic.Int32
}

const (
	cutNever  = iota
	cutBefore // the commit does not reach the server
	cutAfter  // the server commits, and its answer is lost
)

func (c cutConn) Write(b []byte) (int, error) {
	if m := c.cut.mode.Load(); m != cutNever && bytes.Contains(b, []byte("commit\x00")) {
		c.cut.mode.Store(cutNever)
		if m == cutAfter {
			if _, err := c.Conn.Write(b); err != nil {
				return 0, err
			}
			one := make([]byte, 1)
			_, _ = c.Conn.Read(one) // the server has answered
		}
		_ = c.Conn.Close()
		return 0, errors.New("connection cut")
	}
	return c.Conn.Write(b)
}

func (c *cutter) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	c.conns.Add(1)
	conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
	return cutConn{conn, c}, err
}

func callAt(id byte, at time.Time) *writeq.CallRecord {
	return &writeq.CallRecord{UUID: writeq.UUID{id}, Day: storage.DateOf(at), CallID: "c", CloseReason: "bye", FirstAt: at, LastAt: at, Nodes: []string{"edge-a"}, Detail: []byte{1}}
}

// A connection that is lost before, during or after the commit leaves the
// batch whole or absent, and writing it again stores each record once.
//
// Requirements: 003/FR-006, 003/FR-027
func TestLostConnection(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	cut := &cutter{}
	d.dial = cut.dial
	s := d.open(t)
	admin := d.as(t, d.Admin)
	now := time.Now()
	stored := func() int { return value[int](t, admin, "SELECT count(*) FROM calls.call") }
	want := 0
	for i, c := range []struct {
		name  string
		start func()
		kept  bool
	}{
		{"during the copy", func() {
			s.Writer.fault = func(row int) error {
				if row == 1 {
					_ = s.Writer.conn.PgConn().Conn().Close()
				}
				return nil
			}
		}, false},
		{"before the commit", func() { cut.mode.Store(cutBefore) }, false},
		{"after the commit", func() { cut.mode.Store(cutAfter) }, true},
		{"by the server between batches", func() {
			value[bool](t, admin, "SELECT bool_and(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE application_name = 'aztarn writer' AND datname = current_database()")
		}, false},
	} {
		batch := []writeq.Record{callAt(byte(2*i+1), now), callAt(byte(2*i+2), now)}
		conns := cut.conns.Load()
		c.start()
		if err := s.Write(t.Context(), batch); !errors.Is(err, storage.ErrUnavailable) {
			t.Fatalf("%s: %v", c.name, err)
		}
		s.Writer.fault = nil
		if n := stored(); n != want && !(c.kept && n == want+2) {
			t.Errorf("%s: %d calls visible, before %d", c.name, n, want)
		}
		want += 2
		// The server may still be ending the old session, which holds the
		// writer lock: the queue tries again.
		err := s.Write(t.Context(), batch)
		for start := time.Now(); err != nil && time.Since(start) < 10*time.Second; err = s.Write(t.Context(), batch) {
			time.Sleep(20 * time.Millisecond) //aztarn:allow-sleep a real server ends a session
		}
		if n := stored(); err != nil || n != want || cut.conns.Load() == conns {
			t.Errorf("%s, written again: %d calls, want %d; %v", c.name, n, want, err)
		}
	}
	if n := d.Metrics.Counter("collector_storage_retries_total", "duplicate").Value(); n != 1 {
		t.Errorf("%d batches were already stored, want 1", n)
	}
	if n := d.Metrics.Counter("collector_storage_rows_total", "call").Value(); n != 6 {
		t.Errorf("%d rows counted, want the 6 whose commit was confirmed", n)
	}
}

// A record whose day was closed while it waited is stored under the
// current day and counted; the call keeps its times.
//
// Requirements: 003/FR-010, 003/FR-025
func TestClosedDay(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	today := storage.DateOf(time.Now())
	old, never := today.Add(-5), today.Add(-40)
	s := d.open(t, old)
	m := d.maintenance(t)
	if _, err := m.Freeze(t.Context(), storage.TypeDetail, old); err != nil {
		t.Fatal(err)
	}
	a, b := callAt(1, old.Time().Add(time.Hour)), callAt(2, never.Time())
	late := &writeq.LateAddition{UUID: writeq.UUID{3}, CallUUID: a.UUID, Day: old, Detail: []byte{1}}
	minute := &writeq.AggregateRows{Rows: []writeq.AggregateRow{{RowID: "r", Minute: never.Time(), Kind: writeq.KindOutcome, Name: "answered", Count: 4}}}
	if err := s.Write(t.Context(), []writeq.Record{a, b, late, minute}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*writeq.CallRecord{a, b} {
		c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: r.UUID, Day: r.Day}, access.Everything()) // the day it asked for
		if err != nil || c.State == storage.StateNotFound || c.Row.Day != today || !c.Row.FirstAt.Equal(r.FirstAt.Truncate(time.Microsecond)) {
			t.Errorf("call %v: %v, %+v", r.UUID, err, c)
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
	if n := d.Metrics.Counter("collector_storage_redirected_total", storage.RedirectClosed).Value(); n != 4 {
		t.Errorf("%d records counted, want 4", n)
	}
	// Without the current day nothing can be stored, and nothing is lost.
	if _, err := d.as(t, d.Admin).Exec(t.Context(), "DELETE FROM ops.storage_day WHERE day = $1", pgDate(today)); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), []writeq.Record{callAt(9, time.Now())}); !errors.Is(err, storage.ErrUnavailable) || !strings.Contains(err.Error(), "not prepared") {
		t.Errorf("day not prepared: %v", err)
	}
}

// Values that the server would refuse do not stop the batch they are in.
//
// Requirements: 003/FR-002, 003/FR-027
func TestHostileValues(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	s := d.open(t)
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
	rows := &writeq.AggregateRows{Rows: []writeq.AggregateRow{{RowID: bad, Minute: time.Now(), Node: bad, SourceAddr: bad, Kind: writeq.KindMethod, Name: bad, Count: math.MaxUint64}}}
	if err := s.Write(t.Context(), []writeq.Record{r, rows}); err != nil {
		t.Fatal(err)
	}
	c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: r.UUID, Day: r.Day}, access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	if want := "a\uFFFDb\uFFFD"; !strings.HasPrefix(c.Row.CallID, want) || c.Row.FinalStatus != nil || c.Row.SetupMS != nil || c.Row.Dst != nil || c.Row.Src.Addr() != src.Addr().WithZone("") {
		t.Errorf("stored as %+v", c.Row)
	}
}
