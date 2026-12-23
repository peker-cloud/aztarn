// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package maintain

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/s3"
)

const day = 24 * time.Hour

// fake is a storage that only knows its days.
type fake struct {
	clk clock.Clock

	mu     sync.Mutex
	days   []storage.Day
	log    []string // steps in order
	jobs   []storage.Job
	fail   map[string]error
	locked bool
	opened int
	open   chan struct{} // receives each connection, when set
}

func (f *fake) do(step string) error {
	f.log = append(f.log, step)
	return f.fail[step]
}

func (f *fake) Version(context.Context) (int, int, error) { return 1, 1, nil }

func (f *fake) Migrate(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return 0, f.do("migrate")
}

func (f *fake) Prepare(_ context.Context, days ...storage.Date) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range days {
		if err := f.do("prepare " + d.String()); err != nil {
			return err
		}
		for _, t := range storage.DayTypes {
			f.days = append(f.days, storage.Day{Type: t, Day: d, State: storage.DayPrepared, Origin: storage.OriginLive})
		}
	}
	return nil
}

func (f *fake) set(t storage.DayType, d storage.Date, s storage.DayState) {
	now := f.clk.Now()
	for i := range f.days {
		if f.days[i].Type == t && f.days[i].Day == d {
			f.days[i].State = s
			if s == storage.DayDropped {
				f.days[i].DroppedAt = &now
			}
		}
	}
}

func (f *fake) Freeze(_ context.Context, t storage.DayType, d storage.Date) (storage.DaySize, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do(fmt.Sprintf("freeze %s %s", t, d)); err != nil {
		return storage.DaySize{}, err
	}
	f.set(t, d, storage.DayFrozen)
	return storage.DaySize{Rows: new(int64(3)), Bytes: 4096}, nil
}

func (f *fake) MarkArchived(context.Context, storage.DayType, storage.Date, [32]byte, []byte) error {
	return nil
}

func (f *fake) ReadDay(context.Context, *storage.DayTable, storage.Date, bool, func([]any) error) error {
	return nil
}

func (f *fake) Drop(_ context.Context, t storage.DayType, d storage.Date, _ storage.DropReason) (storage.DaySize, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do(fmt.Sprintf("drop %s %s", t, d)); err != nil {
		return storage.DaySize{}, err
	}
	f.set(t, d, storage.DayDropped)
	return storage.DaySize{Bytes: 4096}, nil
}

func (f *fake) Measure(context.Context) (map[storage.DayType]int64, error) {
	return map[storage.DayType]int64{storage.TypeCall: 7}, nil
}

func (f *fake) Days(context.Context) ([]storage.Day, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.days), nil
}

func (f *fake) Lock(context.Context) (func(), bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locked {
		return nil, false, nil
	}
	f.locked = true
	return func() { f.mu.Lock(); f.locked = false; f.mu.Unlock() }, true, nil
}

func (f *fake) RecordJob(_ context.Context, j storage.Job) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs = append(f.jobs, j)
	return nil
}

func (f *fake) TrimHistory(context.Context, time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.do("trim")
}

func (f *fake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.log
	f.log = nil
	return out
}

type fixture struct {
	*fake
	clk    *clock.Fake
	policy storage.Policy
	at     string
	mu     sync.Mutex
	events []observe.Event
	logs   strings.Builder
	*Service
}

// start is noon of a winter day in a zone that is two hours ahead of UTC.
var (
	zone  = time.FixedZone("test", 2*3600)
	start = time.Date(2026, 12, 20, 12, 0, 0, 0, zone)
)

func newFixture(credential bool) *fixture {
	cfg := config.Defaults()
	x := &fixture{clk: clock.NewFake(start), policy: PolicyOf(cfg), at: "03:30"}
	x.fake = &fake{clk: x.clk, fail: map[string]error{}}
	x.Service = NewService(&Service{
		Runner: Runner{
			Policy: func() storage.Policy { x.mu.Lock(); defer x.mu.Unlock(); return x.policy }, Clock: x.clk, Metrics: metrics.New(), Log: slog.New(slog.NewTextHandler(&x.logs, nil)),
			Events: func(e observe.Event) { x.mu.Lock(); x.events = append(x.events, e); x.mu.Unlock() },
		},
		Days: x.fake.Days, Measure: x.fake.Measure, At: func() string { return x.at }, Local: zone,
	})
	if credential {
		x.Open = func(context.Context) (storage.Maintainer, func(), error) {
			x.fake.mu.Lock()
			x.opened++
			x.fake.mu.Unlock()
			if x.open != nil {
				x.open <- struct{}{}
			}
			return x.fake, func() {}, nil
		}
	}
	return x
}

func (x *fixture) codes() (out []string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, e := range x.events {
		out = append(out, e.Type.Code().ID())
	}
	x.events = nil
	return out
}

func (x *fixture) add(ago int, types ...storage.DayType) storage.Date {
	d := storage.DateOf(x.clk.Now()).Add(-ago)
	for _, t := range types {
		x.days = append(x.days, storage.Day{Type: t, Day: d, State: storage.DayPrepared, Origin: storage.OriginLive})
	}
	return d
}

func index(l []string, prefix string) int {
	return slices.IndexFunc(l, func(s string) bool { return strings.HasPrefix(s, prefix) })
}

// Requirements: 003/FR-010, 003/FR-013, 003/FR-030
func TestRunOrder(t *testing.T) {
	x := newFixture(true)
	old, recent := x.add(40, storage.DayTypes...), x.add(5, storage.DayTypes...)
	res, err := x.Run(t.Context(), x.fake)
	if err != nil || res.Failed != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	l := x.take()
	if l[0] != "migrate" || index(l, "prepare") != 1 || index(l, "drop detail "+old.String()) != 9 || l[len(l)-1] != "trim" ||
		index(l, "drop call "+old.String()) != 10 || index(l, "freeze") < index(l, "drop") || index(l, "freeze call "+recent.String()) < 0 ||
		index(l, "freeze minute "+old.String()) < 0 || index(l, "drop minute") >= 0 {
		t.Errorf("steps:\n%s", strings.Join(l, "\n"))
	}
	if len(x.jobs) != len(l)-2 || x.jobs[0].Kind != storage.JobPrepare || x.jobs[0].Bytes != nil || x.jobs[8].Kind != storage.JobDrop || *x.jobs[8].Bytes != 4096 {
		t.Errorf("history: %+v", x.jobs)
	}
	if s := x.logs.String(); !strings.Contains(s, "type=detail day="+old.String()+" bytes=4096") {
		t.Errorf("the log does not name what was dropped:\n%s", s)
	}
	// Nothing is done twice.
	if res, err := x.Run(t.Context(), x.fake); err != nil || len(res.Jobs) != 0 {
		t.Errorf("second run: %+v %v", res, err)
	}
	if c := x.codes(); len(c) != 0 {
		t.Errorf("events %v", c)
	}
}

// Requirements: 003/FR-037
func TestTwoRuns(t *testing.T) {
	x := newFixture(true)
	release, _, _ := x.Lock(t.Context())
	if _, err := x.Run(t.Context(), x.fake); !errors.Is(err, ErrRunning) || len(x.take()) != 0 {
		t.Errorf("second run: %v", err)
	}
	// A collector that starts meanwhile still prepares its days.
	x.add(40, storage.TypeCall)
	if err := x.Start(t.Context(), x.fake); err != nil {
		t.Error(err)
	}
	if l := x.take(); index(l, "prepare") < 0 || index(l, "drop") >= 0 {
		t.Errorf("start: %v", l)
	}
	release()
	if res, err := x.Run(t.Context(), x.fake); err != nil || len(res.Jobs) != 1 {
		t.Errorf("after the first run: %+v %v", res, err)
	}
}

// A failed step does not stop the others; a lost connection does.
//
// Requirements: 003/FR-030
func TestFailedStep(t *testing.T) {
	x := newFixture(true)
	old := x.add(40, storage.TypeCall, storage.TypeDetail)
	x.fail["drop detail "+old.String()] = errors.New("lock timeout")
	res, err := x.Run(t.Context(), x.fake)
	if err != nil || res.Failed != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if l := x.take(); index(l, "drop call") < 0 {
		t.Errorf("steps after the failure: %v", l)
	}
	if j := x.jobs[8]; j.Result != storage.JobFailed || j.Code != "AZ-1212" || j.Day != old {
		t.Errorf("history: %+v", j)
	}
	if len(x.events) != 1 || x.events[0].Subject != "drop detail "+old.String() || x.events[0].Detail != "lock timeout" {
		t.Errorf("events: %+v", x.events)
	}
	if c := x.codes(); !slices.Equal(c, []string{"AZ-1212"}) {
		t.Errorf("events %v", c)
	}

	x = newFixture(true)
	first := storage.DateOf(start)
	x.fail["prepare "+first.String()] = fmt.Errorf("%w: gone", storage.ErrUnavailable)
	if res, err := x.Run(t.Context(), x.fake); err != nil || res.Failed != 1 || len(x.take()) != 2 {
		t.Errorf("lost connection: %+v %v", res, err)
	}
	if err := x.Start(t.Context(), x.fake); !errors.Is(err, storage.ErrUnavailable) {
		t.Errorf("a start without its days: %v", err)
	}
}

// Requirements: 003/FR-015
func TestDropWithoutArchive(t *testing.T) {
	x := newFixture(true)
	x.policy.Archive, x.policy.BeforeDrop = map[storage.DayType]bool{storage.TypeCall: true}, true
	d := x.add(40, storage.TypeCall)
	x.Check(t.Context(), false)
	if x.Waiting() != 1 || index(x.take(), "drop") >= 0 || len(x.codes()) != 0 {
		t.Errorf("%d days wait", x.Waiting())
	}
	x.policy.BeforeDrop = false
	x.Check(t.Context(), false)
	if x.Waiting() != 0 || len(x.events) != 1 || x.events[0].Subject != "call "+d.String() || x.codes()[0] != "AZ-1215" {
		t.Errorf("events %+v", x.events)
	}
}

// Without the credential the service changes nothing and records what is
// overdue.
//
// Requirements: 003/FR-030, 003/FR-037
func TestWatchOnly(t *testing.T) {
	x := newFixture(false)
	today := storage.DateOf(start)
	for i := range 4 {
		_ = x.Prepare(t.Context(), today.Add(i))
	}
	x.take()
	x.add(32, storage.TypeCall) // expired for 34 hours at the start
	check := func(what string, want ...string) {
		t.Helper()
		x.Check(t.Context(), true)
		if c := x.codes(); !slices.Equal(c, want) {
			t.Errorf("%s: events %v, want %v", what, c, want)
		}
	}
	check("expired for less than 48 hours")
	x.clk.Advance(15 * time.Hour)
	check("expired for more than 48 hours", "AZ-1216")
	check("the same condition")
	x.clk.Advance(repeatEvent)
	check("one hour later", "AZ-1216")
	x.set(storage.TypeCall, today.Add(-32), storage.DayDropped)
	check("after the separate command ran")
	x.clk.Advance(30 * time.Hour)
	check("one day prepared", "AZ-1211", "AZ-1216")
	if len(x.take()) != 0 {
		t.Error("the service changed the storage")
	}
	if n := x.Metrics.Gauge("collector_storage_prepared_days").Value(); n != 1 {
		t.Errorf("gauge: %v days prepared", n)
	}
	if n := x.Metrics.Gauge("collector_storage_partitions", "call", "open").Value(); n != 2 {
		t.Errorf("gauge: %v open days", n)
	}
}

// Requirements: 003/FR-010, 003/FR-022, 003/FR-031
func TestSchedule(t *testing.T) {
	x := newFixture(true)
	x.open = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); x.Loop(ctx) }()
	opened := func(what string) {
		t.Helper()
		select {
		case <-x.open:
		case <-time.After(10 * time.Second):
			t.Fatalf("no run: %s", what)
		}
	}
	// settled waits until the steps of a run are finished.
	settled := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; {
			x.fake.mu.Lock()
			ok := index(x.log, want) >= 0 && !x.locked
			x.fake.mu.Unlock()
			if ok {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no step %q", want)
			}
			time.Sleep(time.Millisecond) //aztarn:allow-sleep polls a goroutine
		}
	}
	opened("at the start")
	settled("prepare " + storage.DateOf(start).Add(7).String())
	x.take()

	// Midnight UTC is 02:00 here; the day after the seventh is prepared
	// within ten minutes, long before it begins.
	midnight := storage.DateOf(start).Add(1).Time()
	for x.clk.Now().Before(midnight.Add(-CheckEvery)) {
		x.clk.Advance(CheckEvery)
	}
	x.fake.mu.Lock()
	n := x.opened
	x.fake.mu.Unlock()
	if n != 1 {
		t.Errorf("%d connections without work", n-1)
	}
	x.clk.AdvanceTo(midnight.Add(CheckEvery))
	opened("after midnight")
	settled("prepare " + storage.DateOf(midnight).Add(7).String())
	if l := x.take(); index(l, "freeze") >= 0 {
		t.Errorf("frozen outside of the schedule: %v", l)
	}

	// 03:30 local time.
	x.clk.AdvanceTo(time.Date(2026, 12, 21, 3, 30, 0, 0, zone))
	opened("at 03:30")
	settled("trim")
	x.take()

	// A shorter retention applies at once.
	x.fake.mu.Lock()
	d := x.add(5, storage.TypeCall)
	x.fake.mu.Unlock()
	x.mu.Lock()
	x.policy.Retention = map[storage.DayType]time.Duration{storage.TypeCall: day}
	x.mu.Unlock()
	x.Kick()
	opened("after the reload")
	settled("drop call " + d.String())
	cancel()
	<-done
}

// Requirements: 003/FR-031
func TestNextAt(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Skip("no time zone data: ", err)
	}
	for _, c := range []struct{ now, at, want string }{
		{"2026-12-20T12:00:00+01:00", "03:30", "2026-12-21T03:30:00+01:00"},
		{"2026-12-20T03:00:00+01:00", "03:30", "2026-12-20T03:30:00+01:00"},
		{"2026-12-20T03:30:00+01:00", "03:30", "2026-12-21T03:30:00+01:00"},
		{"2026-12-31T23:00:00+01:00", "00:10", "2027-01-01T00:10:00+01:00"},
		// The day that has 23 hours, and the one that has 25.
		{"2026-03-29T01:00:00+01:00", "03:30", "2026-03-29T03:30:00+02:00"},
		{"2026-10-24T12:00:00+02:00", "03:30", "2026-10-25T03:30:00+01:00"},
	} {
		now, _ := time.Parse(time.RFC3339, c.now)
		got, err := NextAt(c.at, now.In(madrid))
		if err != nil || got.Format(time.RFC3339) != c.want {
			t.Errorf("%s after %s: %s %v, want %s", c.at, c.now, got.Format(time.RFC3339), err, c.want)
		}
	}
	if _, err := NextAt("25:00", start); err == nil {
		t.Error("25:00 accepted")
	}
}

// With early dropping, the oldest days go one at a time until the limit is
// no longer reached; each one is an event.
//
// Requirements: 003/FR-035, 003/FR-012
func TestEarlyDropping(t *testing.T) {
	x := newFixture(true)
	x.policy.Retention = nil // nothing expires
	for ago := range 8 {
		x.add(ago, storage.DayTypes...)
	}
	oldest := storage.DateOf(start).Add(-7)
	paused := []bool{}
	size := func() (n int64) {
		x.fake.mu.Lock()
		defer x.fake.mu.Unlock()
		for _, d := range x.days {
			if d.State != storage.DayDropped && d.Type == storage.TypeDetail && d.Day <= storage.DateOf(start) {
				n += 100
			}
		}
		return n
	}
	x.Disk = &storage.DiskGuard{
		Limits: func() storage.DiskLimits { return storage.DiskLimits{MaxBytes: 700} },
		Stored: func(context.Context) (int64, error) { return size(), nil },
		Clock:  x.clk, Log: x.Log, Metrics: x.Metrics, Events: x.Events, Changed: func(p bool) { paused = append(paused, p) },
	}
	x.Disk.Check(t.Context())
	x.codes()
	x.Check(t.Context(), false)
	if l := x.take(); index(l, "drop") >= 0 || !x.Disk.Paused() {
		t.Errorf("early dropping is off: %v", l)
	}
	x.policy.EarlyMinDays = 3
	x.Check(t.Context(), false)
	// 800 bytes, limit 700: at 600 after two details writes resume. The
	// rows of the oldest day go before the next detail.
	var drops []string
	for _, s := range x.take() {
		if strings.HasPrefix(s, "drop") {
			drops = append(drops, s)
		}
	}
	want := []string{"drop detail " + oldest.String(), "drop call " + oldest.String(), "drop non_invite_tx " + oldest.String(), "drop detail " + oldest.Add(1).String()}
	if !slices.Equal(drops, want) || x.Disk.Paused() || !slices.Equal(paused, []bool{true, false}) {
		t.Errorf("dropped %v, paused %v", drops, paused)
	}
	if len(x.events) != 4 || x.events[0].Type.Code().ID() != "AZ-1214" || x.events[0].Subject != "detail "+oldest.String() || x.events[0].Value != 800 || x.events[0].Threshold != 700 || x.events[3].Value != 700 {
		t.Errorf("events %+v", x.events)
	}
	x.codes()
	// Never below the minimum, and a drop that fails ends the run.
	x.Disk.Limits = func() storage.DiskLimits { return storage.DiskLimits{MaxBytes: 1} }
	x.fail["drop call "+oldest.Add(1).String()] = errors.New("lock timeout")
	x.Disk.Check(t.Context())
	x.codes()
	x.Check(t.Context(), false)
	if c := x.codes(); !slices.Equal(c, []string{"AZ-1212"}) {
		t.Errorf("after a failed drop: events %v", c)
	}
	clear(x.fail)
	x.Check(t.Context(), false)
	if n := size(); n != 300 || !x.Disk.Paused() {
		t.Errorf("%d bytes stay, paused %v", n, x.Disk.Paused())
	}
	x.take()
	n := x.opened
	x.Check(t.Context(), false)
	if x.opened != n {
		t.Error("connected without a day to drop")
	}
}

// uploads is an Archiver that only marks the day.
type uploads struct {
	f    *fake
	fail map[storage.Date]error
	done []string
	hook func()
}

func (u *uploads) Day(_ context.Context, _ storage.Maintainer, d storage.Date, types []storage.DayType) (storage.DaySize, error) {
	u.done = append(u.done, d.String())
	if u.hook != nil {
		u.hook()
	}
	if err := u.fail[d]; err != nil {
		return storage.DaySize{}, errcode.Wrap(errcode.StorageArchiveFailed, err, d)
	}
	u.f.mu.Lock()
	defer u.f.mu.Unlock()
	for _, t := range types {
		u.f.set(t, d, storage.DayArchived)
	}
	return storage.DaySize{Bytes: 1}, nil
}

// Requirements: 003/FR-018, 003/FR-024, 003/FR-030
func TestArchiveOrder(t *testing.T) {
	x := newFixture(true)
	x.policy.Archive = map[storage.DayType]bool{storage.TypeCall: true, storage.TypeDetail: true}
	x.policy.BeforeDrop = true
	up := &uploads{f: x.fake, fail: map[storage.Date]error{}}
	x.Archive = func() (Archiver, error) { return up, nil }
	oldest := x.add(40, storage.TypeCall, storage.TypeDetail)
	refused := x.add(5, storage.TypeCall, storage.TypeDetail)
	last := x.add(4, storage.TypeCall, storage.TypeDetail)
	age := func() float64 { return x.Metrics.Gauge("collector_archive_pending_age_seconds").Value() }

	// Oldest first, one job for each day. A day that the service refuses
	// does not stop the next one, and an expired day is dropped as soon as
	// its archive is confirmed.
	up.fail[refused] = &s3.Error{Op: "PutObject", Status: 403}
	x.Check(t.Context(), true)
	if want := []string{oldest.String(), refused.String(), last.String()}; !slices.Equal(up.done, want) {
		t.Errorf("uploads %q, want %q", up.done, want)
	}
	if l := x.take(); index(l, "drop call "+oldest.String()) < 0 || x.Waiting() != 0 {
		t.Errorf("steps %q, %d wait", l, x.Waiting())
	}
	if c := x.codes(); !slices.Equal(c, []string{"AZ-1213"}) {
		t.Errorf("events %q", c)
	}
	if a := age(); a < 4*86400 || a > 6*86400 {
		t.Errorf("the oldest day waits for %v s", a)
	}

	// Without an answer of the service the next days wait too.
	x.add(3, storage.TypeCall)
	up.done, up.fail[refused] = nil, &s3.Error{Op: "PutObject", Err: errors.New("no answer")}
	x.Check(t.Context(), true)
	if !slices.Equal(up.done, []string{refused.String()}) || !slices.Equal(x.codes(), []string{"AZ-1213"}) {
		t.Errorf("uploads %q", up.done)
	}

	// Credentials that cannot be read are one failed step.
	up.done = nil
	x.Archive = func() (Archiver, error) { return nil, errors.New("no credentials") }
	x.Check(t.Context(), true)
	if len(up.done) != 0 || !slices.Equal(x.codes(), []string{"AZ-1213"}) {
		t.Errorf("uploads %q", up.done)
	}

	x.Archive, up.fail = func() (Archiver, error) { return up, nil }, nil
	x.Check(t.Context(), true)
	if len(up.done) != 2 || age() != 0 {
		t.Errorf("uploads %q, age %v", up.done, age())
	}
}
