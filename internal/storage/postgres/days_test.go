// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"context"
	"crypto/rand"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
)

func dayOf(t *testing.T, m storage.Maintainer, typ storage.DayType, d storage.Date) storage.Day {
	t.Helper()
	days, err := m.Days(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range days {
		if x.Type == typ && x.Day == d {
			return x
		}
	}
	t.Fatalf("no %s of %s", typ, d)
	return storage.Day{}
}

// Requirements: 003/FR-010, 003/FR-014, 003/FR-029
func TestDropDay(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	old := storage.DateOf(time.Now()).Add(-5)
	next := old.Add(1)
	s, m, admin := d.open(t, old, next), d.maintenance(t), d.as(t, d.Admin)
	a, b := callAt(1, old.Time().Add(time.Hour)), callAt(2, next.Time())
	late := &writeq.LateAddition{UUID: writeq.UUID{3}, CallUUID: a.UUID, Day: old, Detail: []byte{1}}
	if err := s.Write(t.Context(), []writeq.Record{a, b, late}); err != nil {
		t.Fatal(err)
	}
	state := func(want storage.State, archived bool) {
		t.Helper()
		c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: a.UUID}, access.Everything())
		if err != nil || c.State != want || c.Archived != archived {
			t.Errorf("%v: %+v, want %s, archived %v", err, c, want, archived)
		}
	}

	// A day is frozen once.
	first, err := m.Freeze(t.Context(), storage.TypeDetail, old)
	if err != nil || first.Rows == nil || *first.Rows != 2 || first.Bytes == 0 {
		t.Fatalf("frozen: %+v %v", first, err)
	}
	at := dayOf(t, m, storage.TypeDetail, old).FrozenAt
	again, err := m.Freeze(t.Context(), storage.TypeDetail, old)
	if err != nil || *again.Rows != 2 || again.Bytes != first.Bytes || !dayOf(t, m, storage.TypeDetail, old).FrozenAt.Equal(*at) {
		t.Errorf("frozen again: %+v %v", again, err)
	}
	if n := value[int](t, admin, "SELECT vacuum_count::int FROM pg_stat_user_tables WHERE relname = $1", "call_detail_"+strings.ReplaceAll(old.String(), "-", "")); n != 1 {
		t.Errorf("the day was vacuumed %d times, want 1", n)
	}

	if err := m.MarkArchived(t.Context(), storage.TypeDetail, old, [32]byte{1}, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	state(storage.StateDetailUnreadable, true) // the test's block is not a detail block
	sizes, err := s.DaySizes(t.Context())
	if err != nil || sizes[storage.TypeDay{Type: storage.TypeDetail, Day: old}] == 0 || len(sizes) != 3*len(storage.DayTypes) {
		t.Errorf("sizes %v %v", sizes, err)
	}
	size, err := m.Drop(t.Context(), storage.TypeDetail, old, storage.DropRetention)
	if err != nil || size.Bytes != first.Bytes {
		t.Fatalf("dropped: %+v %v", size, err)
	}
	state(storage.StateDetailExpired, true)
	if x := dayOf(t, m, storage.TypeDetail, old); x.State != storage.DayDropped || x.DropReason != storage.DropRetention || x.DroppedAt == nil || *x.Bytes != first.Bytes {
		t.Errorf("history: %+v", x)
	}
	if n := value[int](t, admin, "SELECT count(*) FROM pg_class WHERE relkind = 'r' AND (relname LIKE 'call_detail_2%' OR relname LIKE 'call_addition_2%')"); n != 4 {
		t.Errorf("%d tables of details, want those of the 2 other days", n)
	}
	// Dropping a dropped day is no error and changes nothing.
	if _, err := m.Drop(t.Context(), storage.TypeDetail, old, storage.DropEarly); err != nil || dayOf(t, m, storage.TypeDetail, old).DropReason != storage.DropRetention {
		t.Errorf("dropped again: %v", err)
	}
	// Every session reports its activity when it ends or is idle.
	s.Close()
	m.Close()
	if n := value[int](t, d.as(t, d.Admin), "SELECT coalesce(sum(n_tup_del), 0)::int FROM pg_stat_user_tables WHERE schemaname = 'calls'"); n != 0 {
		t.Errorf("%d rows were deleted", n)
	}
}

// A read that lasts keeps a drop waiting, and never a write. The drop
// gives up, and the next one finishes it.
//
// Requirements: 003/FR-014
func TestDropDuringLongRead(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	old := storage.DateOf(time.Now()).Add(-5)
	s, m, admin := d.open(t, old), d.maintenance(t), d.as(t, d.Admin)
	if err := s.Write(t.Context(), []writeq.Record{callAt(1, old.Time())}); err != nil {
		t.Fatal(err)
	}
	long, err := d.as(t, d.Reader).Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := long.Exec(t.Context(), "SELECT count(*) FROM calls.call"); err != nil {
		t.Fatal(err)
	}
	dropped := make(chan error, 1)
	go func() {
		_, err := m.Drop(context.WithoutCancel(t.Context()), storage.TypeCall, old, storage.DropRetention)
		dropped <- err
	}()
	fresh := func(at time.Time) *writeq.CallRecord {
		r := callAt(9, at)
		_, _ = rand.Read(r.UUID[:])
		return r
	}
	writes, slowest := 0, time.Duration(0)
	for running := true; running; {
		start := time.Now()
		// Also for the day that is being dropped: it goes to today.
		if err := s.Write(t.Context(), []writeq.Record{fresh(time.Now()), fresh(old.Time())}); err != nil && writes > 0 {
			t.Errorf("write %d: %v", writes, err)
		}
		writes, slowest = writes+1, max(slowest, time.Since(start))
		select {
		case err := <-dropped:
			if sqlState(err) != codeLockTimeout {
				t.Errorf("the drop under a long read: %v", err)
			}
			running = false
		case <-time.After(20 * time.Millisecond):
		}
	}
	if slowest > dropLockTimeout {
		t.Errorf("a write waited %s for the drop", slowest)
	}
	if !value[bool](t, admin, "SELECT bool_or(inhdetachpending) FROM pg_inherits") {
		t.Error("the detach was not interrupted")
	}
	if x := dayOf(t, m, storage.TypeCall, old); x.State == storage.DayDropped {
		t.Error("the day counts as dropped")
	}
	if err := long.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Drop(t.Context(), storage.TypeCall, old, storage.DropRetention); err != nil {
		t.Fatal(err)
	}
	if n := value[int](t, admin, "SELECT count(*) FROM pg_class WHERE relname = 'call_"+strings.ReplaceAll(old.String(), "-", "")+"'"); n != 0 || dayOf(t, m, storage.TypeCall, old).State != storage.DayDropped {
		t.Error("the interrupted drop was not finished")
	}
}

// Requirements: 003/FR-030
func TestMaintenanceHistory(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	s, m, admin := d.open(t), d.maintenance(t), d.as(t, d.Admin)
	if j, err := s.LastJobs(t.Context()); err != nil || j != nil {
		t.Errorf("without jobs: %+v %v", j, err)
	}
	now := time.Now().Truncate(time.Microsecond)
	if _, err := admin.Exec(t.Context(), "INSERT INTO ops.storage_job (kind, started_at, ended_at, result) SELECT 'drop', $1, $1, 'failed' FROM generate_series(1, 10005)", now.Add(-72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	day := storage.DateOf(now)
	record := func(after time.Duration, result string) {
		t.Helper()
		if err := m.RecordJob(t.Context(), storage.Job{Kind: storage.JobDrop, Type: storage.TypeCall, Day: day, StartedAt: now, EndedAt: now.Add(after), Result: result, Bytes: new(int64(5))}); err != nil {
			t.Fatal(err)
		}
	}
	record(time.Second, storage.JobFailed)
	if n := value[int](t, admin, "SELECT count(*) FROM ops.storage_job"); n != storage.MaxJobs {
		t.Errorf("%d jobs kept, want %d", n, storage.MaxJobs)
	}
	if j, err := s.LastJobs(t.Context()); err != nil || j.Failed != 1 || !j.At.Equal(now.Add(time.Second)) {
		t.Errorf("after a failure: %+v %v", j, err)
	}
	record(2*time.Second, storage.JobOK)
	if j, err := s.LastJobs(t.Context()); err != nil || j.Failed != 0 {
		t.Errorf("after the step succeeded: %+v %v", j, err)
	}
	// A nightly backup does not tell that maintenance runs.
	if err := m.RecordJob(t.Context(), storage.Job{Kind: storage.JobBackup, StartedAt: now, EndedAt: now.Add(time.Hour), Result: storage.JobOK}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.LastJobs(t.Context()); err != nil || !j.At.Equal(now.Add(2*time.Second)) {
		t.Errorf("after a backup: %+v %v", j, err)
	}

	if _, err := m.Drop(t.Context(), storage.TypeMinute, day, storage.DropRetention); err != nil {
		t.Fatal(err)
	}
	rows := value[int](t, admin, "SELECT count(*) FROM ops.storage_day")
	for _, c := range []struct {
		before time.Time
		want   int
	}{{now.Add(-time.Hour), rows}, {time.Now().Add(time.Hour), rows - 1}} {
		if err := m.TrimHistory(t.Context(), c.before); err != nil {
			t.Fatal(err)
		}
		if n := value[int](t, admin, "SELECT count(*) FROM ops.storage_day"); n != c.want {
			t.Errorf("%d days known, want %d", n, c.want)
		}
	}
}

// A collector that was stopped for weeks prepares the coming days, drops
// what expired and keeps the rest.
//
// Requirements: 003/FR-010, 003/FR-013, 003/FR-014
func TestStoppedForDays(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	now := time.Now()
	clk := clock.NewFake(now)
	d.Options.Clock = clk
	today := storage.DateOf(now)
	s := d.open(t, today.Add(1))
	r := callAt(1, now)
	if err := s.Write(t.Context(), []writeq.Record{r}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	clk.Advance(20 * 24 * time.Hour)
	policy := maintain.PolicyOf(config.Defaults())
	runner := maintain.Runner{
		Policy: func() storage.Policy { return policy }, Clock: clk, Log: slog.New(slog.DiscardHandler), Metrics: d.Metrics,
		Events: func(e observe.Event) { t.Errorf("event %+v", e) },
	}
	s, err := Open(t.Context(), d.Options, StartOptions{Maintain: true, Run: func(ctx context.Context, m *Maintenance) error { return runner.Start(ctx, m) }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Write(t.Context(), []writeq.Record{callAt(2, clk.Now())}); err != nil {
		t.Errorf("the current day is not prepared: %v", err)
	}
	days, err := s.Days(t.Context())
	if err != nil || storage.PreparedAhead(days, clk.Now()) != 7 {
		t.Errorf("%d days ahead, %v", storage.PreparedAhead(days, clk.Now()), err)
	}
	c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: r.UUID}, access.Everything())
	if err != nil || c.State != storage.StateDetailExpired || c.Archived {
		t.Errorf("a call of 20 days ago: %+v %v", c, err)
	}
	m := d.maintenance(t)
	res, err := runner.Run(t.Context(), m)
	if err != nil || res.Failed != 0 || len(res.Jobs) != 6 { // calls, minutes and statistics of two days are frozen
		t.Errorf("daily run: %+v %v", res, err)
	}
	other := d.maintenance(t)
	release, ok, err := other.Lock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := runner.Run(t.Context(), m); err != maintain.ErrRunning {
		t.Errorf("two runs at once: %v", err)
	}
	release()
	if res, err := runner.Run(t.Context(), m); err != nil || len(res.Jobs) != 0 {
		t.Errorf("after the other run: %+v %v", res, err)
	}
}
