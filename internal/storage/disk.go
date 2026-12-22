// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// How often the limits are measured (R-10). While writes are paused the
// stored size is read as often as the free space, so that they resume
// within a minute (SC-009).
const (
	FreeEvery   = 10 * time.Second
	StoredEvery = time.Minute
	// measureAge is how long a measurement counts when the next ones fail.
	measureAge = 5 * time.Minute
)

// resumeMargin is how many percentage points above the free-space limit,
// or percent below the maximum size, writes resume.
const resumeMargin = 1

// Reasons of a pause.
const (
	PauseFreeSpace   = "free_space"
	PauseMaxBytes    = "max_bytes"
	PauseNotMeasured = "not_measured" // no configured limit can be measured
)

// DiskLimits are the limits of storage.disk. At zero a limit is off.
type DiskLimits struct {
	MinFreePct int   // free space of the volume, in percent
	MaxBytes   int64 // size of the stored data
}

// DiskMeasure is what is known about the limits; nil when a value could
// not be measured.
type DiskMeasure struct {
	FreePct *float64
	Stored  *int64
}

// DiskState is the decision for a measurement. Value and Threshold belong
// to the limit that Reason names, or to one that is in use while nothing
// is paused.
type DiskState struct {
	Paused    bool
	Reason    string
	Value     float64
	Threshold float64
	Unit      string   // percent or bytes
	FreePct   *float64 // the last known free space

	lowSpace, full bool // each limit resumes on its own
}

// Next returns the state that follows s when m is measured. A limit that
// is not known keeps its last decision; writes pause while no limit is
// known, because nothing would protect the disk.
func (s DiskState) Next(l DiskLimits, m DiskMeasure) DiskState {
	if l.MinFreePct <= 0 && l.MaxBytes <= 0 { // refused for a database by the configuration check
		return DiskState{FreePct: m.FreePct}
	}
	next := DiskState{lowSpace: s.lowSpace && l.MinFreePct > 0, full: s.full && l.MaxBytes > 0, FreePct: m.FreePct}
	minimum, limit := float64(l.MinFreePct), float64(l.MaxBytes)
	free, size := l.MinFreePct > 0 && m.FreePct != nil, l.MaxBytes > 0 && m.Stored != nil
	if free {
		next.lowSpace = *m.FreePct < minimum || s.lowSpace && *m.FreePct < minimum+resumeMargin
	}
	if size {
		stored := float64(*m.Stored)
		next.full = stored >= limit || s.full && stored > limit*(100-resumeMargin)/100
	}
	next.Paused = next.lowSpace || next.full || !free && !size
	set := func(reason string, value, threshold float64, unit string) {
		next.Reason, next.Value, next.Threshold, next.Unit = reason, value, threshold, unit
	}
	switch {
	case free && (next.lowSpace || !next.full):
		set(PauseFreeSpace, *m.FreePct, minimum, "percent")
	case size && (next.full || !next.lowSpace):
		set(PauseMaxBytes, float64(*m.Stored), limit, "bytes")
	case next.lowSpace || next.full: // the limit that was reached is not known now
		set(s.Reason, s.Value, s.Threshold, s.Unit)
	case l.MinFreePct > 0:
		set(PauseNotMeasured, 0, minimum, "percent")
	default:
		set(PauseNotMeasured, 0, limit, "bytes")
	}
	if !next.Paused {
		next.Reason = ""
	}
	return next
}

// Volume is the space of a volume. Free is what a process without special
// rights can use.
type Volume struct{ Free, Total uint64 }

// DiskGuard measures the limits and tells whether writes are paused.
type DiskGuard struct {
	Limits func() DiskLimits
	// Free returns the space of the watched volume; nil without a path.
	Free func() (Volume, error)
	// Stored returns the size of the stored data.
	Stored  func(ctx context.Context) (int64, error)
	Clock   clock.Clock
	Log     *slog.Logger
	Metrics *metrics.Registry
	// Events receives AZ-1210 when writes pause; may be nil.
	Events func(observe.Event)
	// Changed is called when writes pause or resume; may be nil.
	Changed func(paused bool)

	measuring sync.Mutex // one measurement at a time
	freeAt    time.Time
	storedAt  time.Time
	last      DiskMeasure

	mu    sync.Mutex
	state DiskState
}

// Paused reports whether writes are paused.
func (g *DiskGuard) Paused() bool { return g.State().Paused }

// State returns the last decision.
func (g *DiskGuard) State() DiskState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

// Check measures both limits now and returns the decision.
func (g *DiskGuard) Check(ctx context.Context) DiskState { return g.check(ctx, true) }

// Loop measures until ctx ends.
func (g *DiskGuard) Loop(ctx context.Context) {
	t := g.Clock.NewTicker(FreeEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			g.check(ctx, g.Paused())
		}
	}
}

func (g *DiskGuard) check(ctx context.Context, stored bool) DiskState {
	g.measuring.Lock()
	defer g.measuring.Unlock()
	l, now := g.Limits(), g.Clock.Now()
	var cause error
	if g.Free == nil {
		l.MinFreePct = 0
	} else if v, err := g.Free(); err != nil || v.Total == 0 {
		cause = errors.Join(err, errNoVolume)
		if now.Sub(g.freeAt) > measureAge {
			g.last.FreePct = nil
		}
	} else {
		ratio := float64(v.Free) / float64(v.Total)
		g.last.FreePct, g.freeAt = new(100*ratio), now
		g.Metrics.Gauge("collector_storage_free_ratio").Set(ratio)
	}
	if l.MaxBytes > 0 && (stored || g.last.Stored == nil || now.Sub(g.storedAt) >= StoredEvery) {
		n, err := g.Stored(ctx)
		switch {
		case err == nil:
			g.last.Stored, g.storedAt = &n, now
		case ctx.Err() != nil:
			return g.State() // stopped, not measured
		default:
			cause = errors.Join(cause, err)
			// A database that does not answer takes no writes either: its
			// last size stays valid.
			if !errors.Is(err, ErrUnavailable) && now.Sub(g.storedAt) > measureAge {
				g.last.Stored = nil
			}
		}
	}
	if cause != nil {
		g.Log.Warn("storage limit not measured", "error", cause)
	}

	g.mu.Lock()
	was := g.state
	g.state = was.Next(l, g.last)
	s := g.state
	g.mu.Unlock()
	value := 0.0
	if s.Paused {
		value = 1
	}
	g.Metrics.Gauge("collector_storage_paused").Set(value)
	if s.Paused == was.Paused {
		return s
	}
	if s.Paused && g.Events != nil {
		e := observe.Event{Type: observe.EventStoragePaused, Subject: "storage", Value: s.Value, Threshold: s.Threshold, Unit: s.Unit, Reason: s.Reason, At: now}
		if cause != nil {
			e.Detail = cause.Error()
		}
		g.Events(e)
	}
	if !s.Paused {
		g.Log.Info("storage writes resumed", "value", s.Value, "threshold", s.Threshold, "unit", s.Unit)
	}
	if g.Changed != nil {
		g.Changed(s.Paused)
	}
	return s
}

var errNoVolume = errors.New("the free space of the volume is not known")
