// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package maintain runs the maintenance steps of storage in order: migrate,
// prepare, drop, freeze and archive days (spec 003 R-09). The collector
// runs them on a schedule (Service), `aztarn storage maintain` once
// (Runner).
package maintain

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/archive"
	"github.com/peker-cloud/aztarn/internal/storage/s3"
)

// ErrRunning tells that another maintenance run is in progress.
var ErrRunning = errors.New("another maintenance run is in progress")

// DayRule returns when a storage day is complete.
func DayRule(cfg *config.Config) storage.DayRule {
	return storage.DayRule{MaxDuration: cfg.Timeouts.MaxDuration.D(), CloseGrace: cfg.Timeouts.CloseGrace.D(), LateWindow: cfg.Assembly.LateWindow.D()}
}

// ArchiveTypes are the day types of storage.archive.types.
var ArchiveTypes = map[string]storage.DayType{
	"calls": storage.TypeCall, "details": storage.TypeDetail, "minute_aggregates": storage.TypeMinute,
	"non_invite_aggregates": storage.TypeNonInvite, "non_invite_tx": storage.TypeNonInviteTx,
}

// PolicyOf returns the policy of a configuration.
func PolicyOf(cfg *config.Config) storage.Policy {
	r := &cfg.Storage.Retention
	p := storage.Policy{
		Rule: DayRule(cfg),
		Retention: map[storage.DayType]time.Duration{
			storage.TypeCall: r.Calls.D(), storage.TypeDetail: r.Details.D(), storage.TypeMinute: r.MinuteAggregates.D(),
			storage.TypeNonInvite: r.NonInviteAggregates.D(), storage.TypeNonInviteTx: r.NonInviteTx.D(),
			storage.TypeQualityMinute: r.QualityMinute.D(), storage.TypeFindingAck: r.Calls.D(), storage.TypeLegLink: r.Calls.D(),
		},
		PrepareDays: cfg.Storage.Maintenance.PrepareDays,
	}
	if d := &cfg.Storage.Disk; d.EarlyDrop {
		p.EarlyMinDays = d.EarlyDropMinDays
	}
	if a := &cfg.Storage.Archive; a.Enabled {
		p.Archive, p.BeforeDrop = map[storage.DayType]bool{}, a.BeforeDrop
		for _, t := range a.Types {
			p.Archive[ArchiveTypes[t]] = true
		}
	}
	return p
}

// DiskLimits returns the limits of a configuration.
func DiskLimits(cfg *config.Config) storage.DiskLimits {
	d := &cfg.Storage.Disk
	return storage.DiskLimits{MinFreePct: d.MinFreePct, MaxBytes: int64(d.MaxBytes)}
}

// Runner does maintenance with a connection that has the rights for it.
type Runner struct {
	Policy  func() storage.Policy
	Clock   clock.Clock
	Log     *slog.Logger
	Events  func(observe.Event)
	Metrics *metrics.Registry
	// Disk measures the storage limits; nil without them. Each run measures
	// after its drops, so that writes resume at once.
	Disk *storage.DiskGuard
	// Archive makes the uploader of a run. It is called only while the
	// policy has types to archive; nil archives nothing.
	Archive func() (Archiver, error)
}

// UploaderOf makes the Archive function of a runner for a configuration.
func UploaderOf(cfg func() *config.Config, env config.Env, clk clock.Clock, reg *metrics.Registry) func() (Archiver, error) {
	return func() (Archiver, error) {
		u, err := archive.NewUploader(cfg(), env, clk)
		if err != nil {
			return nil, err
		}
		u.Uploaded = func(n int64) { reg.Counter("collector_archive_bytes_total").Add(uint64(n)) }
		return u, nil
	}
}

// Archiver uploads types of a frozen day and marks them (archive.Uploader).
type Archiver interface {
	Day(ctx context.Context, m storage.Maintainer, d storage.Date, types []storage.DayType) (storage.DaySize, error)
}

// Result is what one run did.
type Result struct {
	Jobs    []storage.Job
	Failed  int
	Waiting int // expired days that wait for the archive
}

// Run does one complete run (R-09): migrate, prepare the coming days, drop
// what has expired, drop early when the disk limit is reached and that is
// allowed, freeze complete days and archive them. A failed step does not stop the
// others, except a migration or a lost connection. It returns an error
// when no step could be tried.
func (r *Runner) Run(ctx context.Context, m storage.Maintainer) (Result, error) {
	return r.run(ctx, m, true)
}

func (r *Runner) run(ctx context.Context, m storage.Maintainer, daily bool) (Result, error) {
	var res Result
	release, ok, err := m.Lock(ctx)
	if err != nil {
		return res, err
	}
	if !ok {
		return res, ErrRunning
	}
	defer release()
	if err := r.migrate(ctx, m, &res); err != nil {
		return res, err
	}
	days, err := m.Days(ctx)
	if err != nil {
		return res, err
	}
	plan := storage.MakePlan(days, r.Policy(), r.Clock.Now())
	res.Waiting = len(plan.Waiting)
	for _, d := range plan.Prepare {
		if errors.Is(r.prepare(ctx, m, &res, d), storage.ErrUnavailable) {
			return res, nil
		}
	}
	for _, d := range plan.Drop {
		if errors.Is(r.drop(ctx, m, &res, d), storage.ErrUnavailable) {
			return res, nil
		}
	}
	if r.early(ctx, m, &res) {
		return res, nil
	}
	if !daily {
		return res, nil
	}
	for _, d := range plan.Freeze {
		err := r.step(ctx, m, &res, storage.JobFreeze, d, func() (storage.DaySize, error) { return m.Freeze(ctx, d.Type, d.Day) })
		if errors.Is(err, storage.ErrUnavailable) {
			return res, nil
		}
	}
	if err := m.TrimHistory(ctx, r.Clock.Now().Add(-storage.DroppedHistory)); err != nil {
		r.Log.Warn("history of dropped days not trimmed", "error", err)
	}
	return res, r.archive(ctx, m, &res)
}

// archive uploads the complete days, oldest first. A backlog can take hours:
// between two days it does what became due meanwhile, and also drops an
// expired day that waited for its upload.
func (r *Runner) archive(ctx context.Context, m storage.Maintainer, res *Result) error {
	if r.Archive == nil || len(r.Policy().Archive) == 0 {
		return nil
	}
	var up Archiver
	tried := map[storage.TypeDay]bool{}
	for {
		days, err := m.Days(ctx)
		if err != nil {
			return err
		}
		plan := storage.MakePlan(days, r.Policy(), r.Clock.Now())
		res.Waiting = len(plan.Waiting)
		for _, d := range plan.Prepare {
			if k := (storage.TypeDay{Day: d}); !tried[k] {
				tried[k] = true
				if errors.Is(r.prepare(ctx, m, res, d), storage.ErrUnavailable) {
					return nil
				}
			}
		}
		for _, d := range plan.Drop {
			if !tried[d.TypeDay] {
				tried[d.TypeDay] = true
				if errors.Is(r.drop(ctx, m, res, d), storage.ErrUnavailable) {
					return nil
				}
			}
		}
		if up != nil && r.early(ctx, m, res) {
			return nil
		}
		d, types := nextUpload(days, plan.Archive, tried)
		if len(types) == 0 || ctx.Err() != nil {
			return nil
		}
		if up == nil {
			if up, err = r.Archive(); err != nil {
				return r.archiveFailed(ctx, m, res, d, err)
			}
		}
		err = r.step(ctx, m, res, storage.JobArchive, storage.TypeDay{Day: d}, func() (storage.DaySize, error) { return up.Day(ctx, m, d, types) })
		if errors.Is(err, storage.ErrUnavailable) {
			return nil
		}
		if e, ok := errors.AsType[*s3.Error](err); ok && !e.Refused() {
			return nil // the service does not answer: the next days would only wait for it
		}
	}
}

// archiveFailed records that no upload could begin. It is one failed step.
func (r *Runner) archiveFailed(ctx context.Context, m storage.Maintainer, res *Result, d storage.Date, err error) error {
	_ = r.step(ctx, m, res, storage.JobArchive, storage.TypeDay{Day: d}, func() (storage.DaySize, error) { // step reports it
		return storage.DaySize{}, errcode.Wrap(errcode.StorageArchiveFailed, err, d)
	})
	return nil
}

// nextUpload returns the oldest day that was not tried, with its types. A
// day that could not be frozen waits for the next run.
func nextUpload(days []storage.Day, plan []storage.TypeDay, tried map[storage.TypeDay]bool) (d storage.Date, types []storage.DayType) {
	for _, k := range plan {
		if len(types) > 0 && k.Day != d {
			break
		}
		frozen := slices.ContainsFunc(days, func(x storage.Day) bool {
			return x.Type == k.Type && x.Day == k.Day && x.State == storage.DayFrozen
		})
		key := storage.TypeDay{Type: "archive " + k.Type, Day: k.Day}
		if frozen && !tried[key] {
			tried[key] = true
			d, types = k.Day, append(types, k.Type)
		}
	}
	return d, types
}

// early drops the oldest days, one at a time, while the disk limit is
// reached and the policy allows it (FR-035). It reports whether the
// connection was lost.
func (r *Runner) early(ctx context.Context, m storage.Maintainer, res *Result) bool {
	if r.Disk == nil {
		return false
	}
	for {
		s := r.Disk.Check(ctx)
		p := r.Policy()
		if !s.Paused || s.Reason == storage.PauseNotMeasured || p.EarlyMinDays == 0 || ctx.Err() != nil {
			return false
		}
		days, err := m.Days(ctx)
		if err != nil {
			return errors.Is(err, storage.ErrUnavailable)
		}
		d, ok := storage.EarlyDrop(days, p, r.Clock.Now())
		if !ok {
			return false
		}
		if err := r.drop(ctx, m, res, d); err != nil { // reported; the next run tries again
			return errors.Is(err, storage.ErrUnavailable)
		}
		r.Events(observe.Event{Type: observe.EventEarlyDrop, Subject: subject("", d.TypeDay), Value: s.Value, Threshold: s.Threshold, Unit: s.Unit, Reason: s.Reason})
	}
}

// Start does what must happen before the collector listens: it migrates and
// prepares days, and fails when it cannot. Then it drops what expired while
// the service was stopped, up to the first drop that fails: the schedule
// tries again, and a long read must not delay the start.
func (r *Runner) Start(ctx context.Context, m storage.Maintainer) error {
	var res Result
	if err := r.migrate(ctx, m, &res); err != nil {
		return err
	}
	days, err := m.Days(ctx)
	if err != nil {
		return err
	}
	plan := storage.MakePlan(days, r.Policy(), r.Clock.Now())
	for _, d := range plan.Prepare {
		if err := r.prepare(ctx, m, &res, d); err != nil {
			return err
		}
	}
	release, ok, err := m.Lock(ctx)
	if err != nil || !ok {
		return err
	}
	defer release()
	for _, d := range plan.Drop {
		if r.drop(ctx, m, &res, d) != nil {
			break
		}
	}
	return ctx.Err()
}

func (r *Runner) migrate(ctx context.Context, m storage.Maintainer, res *Result) error {
	start := r.Clock.Now()
	n, err := m.Migrate(ctx)
	if n == 0 && err == nil {
		return nil
	}
	if e, ok := errors.AsType[*errcode.Error](err); err != nil && (!ok || e.Code != errcode.StorageMigrationFailed) {
		return err // nothing was tried: no connection, or a newer schema
	}
	r.finish(ctx, m, res, storage.Job{Kind: storage.JobMigrate, StartedAt: start}, err)
	if err == nil {
		r.Log.Info("storage migrated", "migrations", n)
	}
	return err
}

func (r *Runner) prepare(ctx context.Context, m storage.Maintainer, res *Result, d storage.Date) error {
	return r.step(ctx, m, res, storage.JobPrepare, storage.TypeDay{Day: d}, func() (storage.DaySize, error) {
		return storage.DaySize{Bytes: -1}, m.Prepare(ctx, d)
	})
}

func (r *Runner) drop(ctx context.Context, m storage.Maintainer, res *Result, d storage.DropStep) error {
	return r.step(ctx, m, res, storage.JobDrop, d.TypeDay, func() (storage.DaySize, error) {
		s, err := m.Drop(ctx, d.Type, d.Day, d.Reason)
		if err != nil {
			return s, err
		}
		r.Log.Info("storage day dropped", "type", d.Type, "day", d.Day.String(), "bytes", s.Bytes, "reason", d.Reason)
		if d.Unarchived {
			r.Events(observe.Event{Type: observe.EventDropUnarchived, Subject: subject("", d.TypeDay), Value: 1})
		}
		return s, nil
	})
}

// step runs one step and records it. The error was already reported.
func (r *Runner) step(ctx context.Context, m storage.Maintainer, res *Result, kind storage.JobKind, d storage.TypeDay, fn func() (storage.DaySize, error)) error {
	j := storage.Job{Kind: kind, Type: d.Type, Day: d.Day, StartedAt: r.Clock.Now()}
	s, err := fn()
	if err == nil {
		j.Rows = s.Rows
		if s.Bytes >= 0 {
			j.Bytes = &s.Bytes
		}
	}
	return r.finish(ctx, m, res, j, err)
}

func (r *Runner) finish(ctx context.Context, m storage.Maintainer, res *Result, j storage.Job, err error) error {
	if ctx.Err() != nil {
		return errors.Join(storage.ErrUnavailable, ctx.Err()) // stopped, not failed: the next run continues
	}
	j.EndedAt, j.Result = r.Clock.Now(), storage.JobOK
	if err != nil {
		j.Result, j.Code = storage.JobFailed, errcode.StorageStepFailed.ID()
		if e, ok := errors.AsType[*errcode.Error](err); ok {
			j.Code = e.Code.ID()
		}
		res.Failed++
		e := StepFailed(string(j.Kind), storage.TypeDay{Type: j.Type, Day: j.Day}, err)
		if j.Kind == storage.JobArchive {
			e.Type = observe.EventArchiveFailed
		}
		r.Events(e)
	} else {
		r.Metrics.Gauge("collector_storage_last_success_timestamp_seconds", string(j.Kind)).Set(float64(j.EndedAt.Unix()))
	}
	r.Metrics.Histogram("collector_storage_job_seconds", string(j.Kind), j.Result).Observe(j.EndedAt.Sub(j.StartedAt).Seconds())
	res.Jobs = append(res.Jobs, j)
	if !errors.Is(err, storage.ErrUnavailable) {
		if rerr := m.RecordJob(ctx, j); rerr != nil && err == nil {
			r.Log.Warn("maintenance step not recorded", "kind", j.Kind, "error", rerr)
		}
	}
	return err
}

// StepFailed is the event AZ-1212.
func StepFailed(kind string, d storage.TypeDay, err error) observe.Event {
	return observe.Event{Type: observe.EventStorageStepFailed, Subject: subject(kind, d), Value: 1, Reason: kind, Detail: err.Error()}
}

// subject names a step or a day in an event.
func subject(kind string, d storage.TypeDay) string {
	s := kind
	add := func(v string) {
		if s != "" && v != "" {
			s += " "
		}
		s += v
	}
	add(string(d.Type))
	if d.Day != 0 {
		add(d.Day.String())
	}
	return s
}

// NextAt returns the first time after now, on the clock of now's location,
// that is at (such as 03:30).
func NextAt(at string, now time.Time) (time.Time, error) {
	t, err := time.Parse("15:04", at)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a time of the day", at)
	}
	next := func(days int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()+days, t.Hour(), t.Minute(), 0, 0, now.Location())
	}
	if n := next(0); n.After(now) {
		return n, nil
	}
	return next(1), nil
}
