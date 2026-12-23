// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package maintain

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// CheckEvery is how often the service looks for days to prepare or drop.
const CheckEvery = 10 * time.Minute

// repeatEvent is how often a condition that lasts is recorded again.
const repeatEvent = time.Hour

// Service is the maintenance of a running collector.
type Service struct {
	Runner
	// Open connects with the maintenance role for one run. It is nil when
	// the service has no such credential: a separate command does the work,
	// and the service only watches it (FR-037).
	Open func(ctx context.Context) (storage.Maintainer, func(), error)
	// Days and Measure read with the rights of the service.
	Days    func(ctx context.Context) ([]storage.Day, error)
	Measure func(ctx context.Context) (map[storage.DayType]int64, error)
	At      func() string  // storage.maintenance.at
	Local   *time.Location // of At; nil is the zone of the host

	kick    chan struct{}
	waiting atomic.Int64
	raised  map[observe.EventType]time.Time
}

// NewService makes s ready to run and returns it.
func NewService(s *Service) *Service {
	s.kick, s.raised = make(chan struct{}, 1), map[observe.EventType]time.Time{}
	if s.Local == nil {
		s.Local = time.Local
	}
	return s
}

// Kick makes the service apply a changed configuration now.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Waiting is the number of expired days that are kept until their upload
// is confirmed.
func (s *Service) Waiting() int { return int(s.waiting.Load()) }

func (s *Service) untilDaily() time.Duration {
	now := s.Clock.Now().In(s.Local)
	next, err := NextAt(s.At(), now)
	if err != nil { // refused by the configuration check
		return 24 * time.Hour
	}
	return next.Sub(now)
}

// Loop works until ctx ends. A run that ctx interrupts is continued by the
// next one.
func (s *Service) Loop(ctx context.Context) {
	ticker := s.Clock.NewTicker(CheckEvery)
	defer ticker.Stop()
	daily := s.Clock.NewTimer(s.untilDaily())
	defer func() { daily.Stop() }()
	s.Check(ctx, false)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			s.Check(ctx, false)
		case <-s.kick:
			daily.Stop()
			daily = s.Clock.NewTimer(s.untilDaily())
			s.Check(ctx, false)
		case <-daily.C():
			daily = s.Clock.NewTimer(s.untilDaily())
			s.Check(ctx, true)
		}
	}
}

// Check prepares and drops the days that are due, and daily also freezes
// and archives them. It connects with the maintenance role only when there is work, and
// records the conditions that need attention.
func (s *Service) Check(ctx context.Context, daily bool) {
	days, err := s.Days(ctx)
	if err != nil {
		s.unread(ctx, err)
		return
	}
	plan := storage.MakePlan(days, s.Policy(), s.Clock.Now())
	early := false
	if s.Disk != nil && s.Disk.Paused() {
		_, early = storage.EarlyDrop(days, s.Policy(), s.Clock.Now())
	}
	if s.Open != nil && (daily || early || len(plan.Prepare)+len(plan.Drop) > 0) {
		if err := s.work(ctx, daily); err != nil {
			s.Events(StepFailed("maintain", storage.TypeDay{}, err))
		}
		if days, err = s.Days(ctx); err != nil {
			s.unread(ctx, err)
			return
		}
	}
	if ctx.Err() == nil {
		s.watch(ctx, days)
	}
}

// unread reports that the days could not be read. An unreachable database
// is already an event of the write queue.
func (s *Service) unread(ctx context.Context, err error) {
	if ctx.Err() == nil {
		s.Log.Warn("storage days not read", "error", err)
	}
}

// work does one run. What it returns was not reported yet.
func (s *Service) work(ctx context.Context, daily bool) error {
	m, done, err := s.Open(ctx)
	if err == nil {
		defer done()
		var res Result
		res, err = s.run(ctx, m, daily)
		if res.Failed > 0 {
			return nil
		}
	}
	switch {
	case ctx.Err() != nil:
		return nil
	case errors.Is(err, ErrRunning):
		s.Log.Info("storage maintenance is already running")
		return nil
	}
	return err
}

// watch sets the gauges and compares the stored days with their limits.
func (s *Service) watch(ctx context.Context, days []storage.Day) {
	now, p := s.Clock.Now(), s.Policy()
	plan := storage.MakePlan(days, p, now)
	s.waiting.Store(int64(len(plan.Waiting)))
	age := 0.0
	if len(plan.Archive) > 0 {
		age = now.Sub(plan.Archive[0].Day.Add(1).Time()).Seconds()
	}
	s.Metrics.Gauge("collector_archive_pending_age_seconds").Set(age)
	ahead := storage.PreparedAhead(days, now)
	s.Metrics.Gauge("collector_storage_prepared_days").Set(float64(ahead))
	type key struct {
		t storage.DayType
		s storage.DayState
	}
	count := map[key]int{}
	for _, d := range days {
		count[key{d.Type, p.Rule.State(d, now)}]++
	}
	for _, t := range storage.DayTypes {
		for _, st := range []storage.DayState{storage.DayPrepared, storage.DayOpen, storage.DayComplete, storage.DayFrozen, storage.DayArchived} {
			s.Metrics.Gauge("collector_storage_partitions", string(t), string(st)).Set(float64(count[key{t, st}]))
		}
	}
	if sizes, err := s.Measure(ctx); err == nil {
		for t, n := range sizes {
			s.Metrics.Gauge("collector_storage_bytes", string(t)).Set(float64(n))
		}
	}

	delay := storage.DropDelay(days, p, now)
	few, late := ahead < storage.MinPreparedDays, delay > storage.MaxDropDelay
	prepared := observe.Event{Subject: "storage", Value: float64(ahead), Threshold: storage.MinPreparedDays, Unit: "days", Reason: "days_not_prepared"}
	prepared.Type = observe.EventDaysNotPrepared
	s.raise(few, prepared, now)
	overdue := prepared
	if !few {
		overdue = observe.Event{Subject: "storage", Value: delay.Hours(), Threshold: storage.MaxDropDelay.Hours(), Unit: "hours", Reason: "expired_days"}
	}
	overdue.Type = observe.EventMaintenanceOverdue
	s.raise(s.Open == nil && (few || late), overdue, now)
}

// raise records a condition when it begins, and again while it lasts.
func (s *Service) raise(holds bool, e observe.Event, now time.Time) {
	last, seen := s.raised[e.Type]
	switch {
	case !holds:
		delete(s.raised, e.Type)
	case !seen || now.Sub(last) >= repeatEvent:
		s.raised[e.Type] = now
		s.Events(e)
	}
}
