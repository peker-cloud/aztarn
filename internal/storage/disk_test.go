// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// Requirements: 003/FR-012
func TestDiskDecision(t *testing.T) {
	l := DiskLimits{MinFreePct: 10, MaxBytes: 1000}
	free := func(f float64) DiskMeasure { return DiskMeasure{FreePct: &f, Stored: new(int64(1))} }
	stored := func(n int64) DiskMeasure { return DiskMeasure{FreePct: new(50.0), Stored: &n} }
	for _, c := range []struct {
		name   string
		limits DiskLimits
		steps  []DiskMeasure
		paused []bool
		reason string // after the last step
		value  float64
	}{
		{"free space", l, []DiskMeasure{free(10), free(9.99), free(10.5), free(11), free(10.5)}, []bool{false, true, true, false, false}, "", 10.5},
		{"maximum size", l, []DiskMeasure{stored(999), stored(1000), stored(991), stored(990), stored(999)}, []bool{false, true, true, false, false}, "", 50},
		{"each limit resumes on its own", l, []DiskMeasure{
			{FreePct: new(5.0), Stored: new(int64(995))},
			{FreePct: new(12.0), Stored: new(int64(995))},
		}, []bool{true, false}, "", 12},
		{"both reached", l, []DiskMeasure{
			{FreePct: new(5.0), Stored: new(int64(2000))},
			{FreePct: new(12.0), Stored: new(int64(2000))},
		}, []bool{true, true}, PauseMaxBytes, 2000},
		{"a reached limit that is not measured stays reached", l, []DiskMeasure{free(5), {Stored: new(int64(1))}, free(20)}, []bool{true, true, false}, "", 20},
		{"its value stays", l, []DiskMeasure{free(5), {Stored: new(int64(1))}}, []bool{true, true}, PauseFreeSpace, 5},
		{"no limit is known", l, []DiskMeasure{{}, stored(1)}, []bool{true, false}, "", 50},
		{"nothing measured", DiskLimits{MinFreePct: 10}, []DiskMeasure{{Stored: new(int64(1))}}, []bool{true}, PauseNotMeasured, 0},
		{"no limit is configured", DiskLimits{}, []DiskMeasure{{}}, []bool{false}, "", 0},
		{"only the size", DiskLimits{MaxBytes: 1000}, []DiskMeasure{{FreePct: new(1.0), Stored: new(int64(1000))}}, []bool{true}, PauseMaxBytes, 1000},
		{"the limit is turned off", DiskLimits{MaxBytes: 1000}, []DiskMeasure{{Stored: new(int64(10))}}, []bool{false}, "", 10},
	} {
		s := DiskState{}
		var got []bool
		for _, m := range c.steps {
			s = s.Next(c.limits, m)
			got = append(got, s.Paused)
		}
		if !slices.Equal(got, c.paused) || s.Reason != c.reason || s.Value != c.value {
			t.Errorf("%s: paused %v, want %v; last %+v", c.name, got, c.paused, s)
		}
	}
	// A new configuration without the limit that was reached.
	s := DiskState{}.Next(l, free(5)).Next(DiskLimits{MaxBytes: 1000}, free(5))
	if s.Paused {
		t.Errorf("limit off: %+v", s)
	}
}

type guarded struct {
	*DiskGuard
	clk     *clock.Fake
	volume  Volume
	freeErr error
	size    int64
	sizeErr error
	reads   int
	events  []observe.Event
	changes []bool
}

func newGuard() *guarded {
	x := &guarded{clk: clock.NewFake(time.Unix(1_700_000_000, 0)), volume: Volume{Free: 50, Total: 100}}
	x.DiskGuard = &DiskGuard{
		Limits: func() DiskLimits { return DiskLimits{MinFreePct: 10, MaxBytes: 1000} },
		Free:   func() (Volume, error) { return x.volume, x.freeErr },
		Stored: func(context.Context) (int64, error) { x.reads++; return x.size, x.sizeErr },
		Clock:  x.clk, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: metrics.New(),
		Events:  func(e observe.Event) { x.events = append(x.events, e) },
		Changed: func(p bool) { x.changes = append(x.changes, p) },
	}
	return x
}

// Requirements: 003/FR-012
func TestDiskGuard(t *testing.T) {
	x := newGuard()
	step := func() DiskState { x.clk.Advance(FreeEvery); return x.check(t.Context(), x.Paused()) }
	x.Check(t.Context())
	for range 5 {
		step()
	}
	if x.reads != 1 {
		t.Errorf("the size was read %d times in 50 s", x.reads)
	}
	if step(); x.reads != 2 {
		t.Errorf("the size was read %d times in 60 s", x.reads)
	}
	x.volume.Free = 9
	s := step()
	if !s.Paused || !x.Paused() || x.Metrics.Gauge("collector_storage_paused").Value() != 1 || x.Metrics.Gauge("collector_storage_free_ratio").Value() != 0.09 {
		t.Errorf("paused: %+v", s)
	}
	step()
	if x.reads != 3 {
		t.Errorf("the size was read %d times: while paused every measurement reads it", x.reads)
	}
	if len(x.events) != 1 || x.events[0].Type.Code().ID() != "AZ-1210" || x.events[0].Value != 9 || x.events[0].Threshold != 10 || x.events[0].Unit != "percent" || x.events[0].Reason != PauseFreeSpace {
		t.Errorf("events %+v", x.events)
	}
	x.volume.Free = 11
	if s = step(); s.Paused || x.Metrics.Gauge("collector_storage_paused").Value() != 0 || !slices.Equal(x.changes, []bool{true, false}) || len(x.events) != 1 {
		t.Errorf("resumed: %+v, changes %v", s, x.changes)
	}
}

// A measurement that fails keeps the last one for a while; then writes
// pause unless the other limit is known.
//
// Requirements: 003/FR-012
func TestDiskMeasureFails(t *testing.T) {
	x := newGuard()
	x.Check(t.Context())
	x.freeErr = errors.New("no such directory")
	x.clk.Advance(measureAge)
	if s := x.Check(t.Context()); s.Paused || *s.FreePct != 50 {
		t.Errorf("after %s: %+v", measureAge, s)
	}
	x.clk.Advance(measureAge)
	if s := x.Check(t.Context()); s.Paused || s.FreePct != nil {
		t.Errorf("the size is still known: %+v", s)
	}
	x.sizeErr = fmt.Errorf("%w: gone", ErrUnavailable)
	x.clk.Advance(time.Hour)
	if s := x.Check(t.Context()); s.Paused {
		t.Errorf("a database that is away is not the limit: %+v", s)
	}
	x.sizeErr = ErrTimeout
	if s := x.Check(t.Context()); !s.Paused || s.Reason != PauseNotMeasured || len(x.events) != 1 || x.events[0].Detail == "" {
		t.Errorf("nothing is known: %+v, events %+v", s, x.events)
	}
	x.sizeErr = nil
	if s := x.Check(t.Context()); s.Paused {
		t.Errorf("measured again: %+v", s)
	}

	x = newGuard()
	x.volume = Volume{}
	x.sizeErr = errors.New("refused")
	if s := x.Check(t.Context()); !s.Paused || s.Reason != PauseNotMeasured {
		t.Errorf("never measured: %+v", s)
	}
}

// Requirements: 003/FR-012
func TestFreeSpace(t *testing.T) {
	v, err := FreeSpace(t.TempDir())
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil || v.Total == 0 || v.Free > v.Total {
		t.Errorf("%+v %v", v, err)
	}
	if _, err := FreeSpace(t.TempDir() + "/missing"); err == nil {
		t.Error("a path that does not exist was measured")
	}
}

// Requirements: 003/FR-015, 003/FR-035
func TestEarlyDrop(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	today := DateOf(now)
	var days []Day
	for ago := -2; ago <= 6; ago++ {
		for _, typ := range DayTypes {
			days = append(days, Day{Type: typ, Day: today.Add(-ago), State: DayPrepared, Origin: OriginLive})
		}
	}
	days = append(days, Day{Type: TypeCall, Day: today.Add(-90), State: DayFrozen, Origin: OriginRehydrated})
	p := Policy{EarlyMinDays: 3}
	drops := func(p Policy) (out []string) {
		left := slices.Clone(days)
		for {
			d, ok := EarlyDrop(left, p, now)
			if !ok {
				return out
			}
			if d.Reason != DropEarly {
				t.Errorf("reason %q", d.Reason)
			}
			out = append(out, fmt.Sprintf("%s-%d", d.Type, int(today)-int(d.Day)))
			for i := range left {
				if left[i].Type == d.Type && left[i].Day == d.Day {
					left[i].State = DayDropped
				}
			}
		}
	}
	want := []string{"detail-6", "call-6", "non_invite_tx-6", "detail-5", "call-5", "non_invite_tx-5", "detail-4", "call-4", "non_invite_tx-4", "detail-3", "call-3", "non_invite_tx-3"}
	if got := drops(p); !slices.Equal(got, want) {
		t.Errorf("dropped %v\nwant    %v", got, want)
	}
	if got := drops(Policy{}); got != nil {
		t.Errorf("off: dropped %v", got)
	}
	// Today, and yesterday until its last call can have closed, stay.
	if got := drops(Policy{EarlyMinDays: 1, Rule: DayRule{MaxDuration: 24 * time.Hour}}); len(got) != 15 || got[14] != "non_invite_tx-2" {
		t.Errorf("one day: dropped %v", got)
	}
	// Days that wait for the archive stay; the others go.
	p.Archive, p.BeforeDrop = map[DayType]bool{TypeDetail: true}, true
	if got := drops(p); len(got) != 8 || slices.ContainsFunc(got, func(s string) bool { return s[0] == 'd' }) {
		t.Errorf("with the archive: dropped %v", got)
	}
	p.BeforeDrop = false
	if d, ok := EarlyDrop(days, p, now); !ok || !d.Unarchived {
		t.Errorf("without before_drop: %+v", d)
	}
}
