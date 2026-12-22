// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"math"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
)

// closedStore is the sink until the storage is open: it keeps nothing, so
// no call is taken for stored.
type closedStore struct{}

func (closedStore) Write(context.Context, []writeq.Record) error { return storage.ErrUnavailable }
func (closedStore) Ready(context.Context) error                  { return storage.ErrUnavailable }

// openStorage opens the configured storage before any listener (003 R-21).
// The returned function closes it, after the write queue was drained.
func (rt *Runtime) openStorage(ctx context.Context) (func(), error) {
	cfg := rt.Config()
	if cfg.Storage.Backend != config.BackendPostgres {
		return func() {}, nil
	}
	o := postgres.FromConfig(rt.Config, config.HostEnv(), rt.Clock, rt.Metrics)
	rt.disk = &storage.DiskGuard{
		Limits: func() storage.DiskLimits { return maintain.DiskLimits(rt.Config()) },
		Clock:  rt.Clock, Log: rt.Log, Metrics: rt.Metrics, Events: rt.Events.Add,
		Changed: func(bool) { rt.maintenance.Kick() },
	}
	if path := cfg.Storage.DiskPath(); path != "" {
		rt.disk.Free = func() (storage.Volume, error) { return rt.volume(path) }
	}
	o.Paused = rt.disk.Paused
	runner := maintain.Runner{Policy: func() storage.Policy { return maintain.PolicyOf(rt.Config()) }, Clock: rt.Clock, Log: rt.Log, Events: rt.Events.Add, Metrics: rt.Metrics, Disk: rt.disk}
	var start postgres.StartOptions
	var open func(context.Context) (storage.Maintainer, func(), error)
	if m := &cfg.Storage.Postgres.Maintenance; m.DSNEnv != "" || m.DSNFile != "" {
		start = postgres.StartOptions{Maintain: true, Run: func(ctx context.Context, m *postgres.Maintenance) error { return runner.Start(ctx, m) }}
		open = func(ctx context.Context) (storage.Maintainer, func(), error) {
			m, err := postgres.OpenMaintenance(ctx, o)
			if err != nil {
				return nil, nil, err
			}
			return m, m.Close, nil
		}
	}
	s, err := postgres.Open(ctx, o, start)
	if err != nil {
		return nil, err
	}
	rt.store = s
	rt.maintenance = maintain.NewService(&maintain.Service{
		Runner: runner, Open: open, Days: s.Days, Measure: s.Measure,
		At: func() string { return rt.Config().Storage.Maintenance.At },
	})
	rt.disk.Stored = func(ctx context.Context) (int64, error) { return total(s.Measure(ctx)) }
	rt.disk.Check(ctx)
	rt.Queue.SetSink(s)
	if cfg.Storage.Archive.Enabled {
		rt.Log.Warn("this version does not upload to the archive yet; with storage.archive.before_drop, expired days of the archived types stay stored")
	}
	rt.Log.Info("storage opened", "backend", cfg.Storage.Backend, "schema", s.Schema)
	return s.Close, nil
}

func total(sizes map[storage.DayType]int64, err error) (n int64, _ error) {
	for _, b := range sizes {
		n += b
	}
	return n, err
}

// StorageStatus is the storage part of the status view (003
// contracts/cli.md). What was not measured is absent.
type StorageStatus struct {
	Backend string `json:"backend"`
	State   string `json:"state"` // ready, paused or unavailable
	Schema  int    `json:"schema,omitempty"`
	// FreePct is the free space of storage.disk.path, next to its limit.
	FreePct    *float64 `json:"free_pct,omitempty"`
	MinFreePct int      `json:"min_free_pct,omitempty"`
	Bytes      *int64   `json:"bytes,omitempty"`
	// MaxBytes is storage.disk.max_bytes, the limit of Bytes.
	MaxBytes int64 `json:"max_bytes,omitempty"`
	// Days is the number of days with stored data that can be read, by
	// type.
	Days          map[storage.DayType]int `json:"days,omitempty"`
	PreparedUntil string                  `json:"prepared_until,omitempty"`
	// WaitingArchive counts the expired days kept until their upload is
	// confirmed.
	WaitingArchive  int              `json:"waiting_archive"`
	LastMaintenance *MaintenanceDone `json:"last_maintenance,omitempty"`
}

// MaintenanceDone is the last maintenance: failed when a step of the last
// day did not succeed in its newest try.
type MaintenanceDone struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"` // ok or failed
}

// States of the storage in the status view.
const (
	StorageReady       = "ready"
	StoragePaused      = "paused"
	StorageUnavailable = "unavailable"
)

// statusTimeout bounds how long the status view waits for the database.
const statusTimeout = 2 * time.Second

func (rt *Runtime) storageStatus(sinkReady bool) *StorageStatus {
	s := &StorageStatus{Backend: rt.Config().Storage.Backend, State: StorageUnavailable}
	if sinkReady {
		s.State = StorageReady
	}
	if rt.store == nil {
		return s
	}
	s.Schema = rt.store.Schema
	s.WaitingArchive = rt.maintenance.Waiting()
	disk := rt.disk.State()
	if disk.FreePct != nil {
		s.FreePct = new(math.Round(*disk.FreePct*10) / 10)
		s.MinFreePct = rt.Config().Storage.Disk.MinFreePct
	}
	s.MaxBytes = int64(rt.Config().Storage.Disk.MaxBytes)
	if sinkReady && disk.Paused {
		s.State = StoragePaused
	}
	if !sinkReady {
		return s
	}
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	today := storage.DateOf(rt.Clock.Now())
	if days, err := rt.store.Days(ctx); err == nil {
		s.Days = map[storage.DayType]int{}
		prepared := map[storage.Date]int{}
		for _, d := range days {
			if d.State == storage.DayDropped {
				continue
			}
			if d.Day <= today {
				s.Days[d.Type]++
			}
			if d.State == storage.DayPrepared && d.Day >= today {
				prepared[d.Day]++
			}
		}
		for d := today; prepared[d] == len(storage.DayTypes); d = d.Add(1) {
			s.PreparedUntil = d.String()
		}
	}
	if j, err := rt.store.LastJobs(ctx); err == nil && j != nil {
		s.LastMaintenance = &MaintenanceDone{At: j.At, Result: storage.JobOK}
		if j.Failed > 0 {
			s.LastMaintenance.Result = storage.JobFailed
		}
	}
	if n, err := total(rt.store.Measure(ctx)); err == nil {
		s.Bytes = &n
	}
	return s
}
