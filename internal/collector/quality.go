// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// repeatFoldedEvent is how often the limit of combinations is told. The
// metric counts each one.
const repeatFoldedEvent = time.Hour

// completeWithin is how long the start of the statistics may wait for the
// quarters of the last run. The collector receives calls meanwhile.
const completeWithin = time.Minute

func (rt *Runtime) newQuality(limit int) *quality.Collector {
	started := rt.Clock.Now()
	var last atomic.Int64
	last.Store(-int64(repeatFoldedEvent))
	return quality.NewCollector(quality.Options{
		Push: rt.Queue.Push, Waits: rt.Queue.Waits, Limit: limit, Clock: rt.Clock, Metrics: rt.Metrics,
		Folded: func(n, limit int) {
			if at, before := int64(rt.Clock.Now().Sub(started)), last.Load(); at-before >= int64(repeatFoldedEvent) && last.CompareAndSwap(before, at) {
				rt.Events.Add(observe.Event{Type: observe.EventQualityFolded, Subject: "limits.quality_keys", Value: float64(n), Threshold: float64(limit), Unit: "items"})
			}
		},
	})
}

// runQuality counts until the shards closed their calls. First it completes
// the quarters that a stop without warning left behind.
func (rt *Runtime) runQuality(ctx, until context.Context) {
	if rt.store != nil {
		rt.Quality.Hold()
		go func() {
			ctx, cancel := context.WithTimeout(ctx, completeWithin)
			defer cancel()
			n, err := rt.Quality.Complete(ctx, rt.store)
			switch {
			case err != nil && !errors.Is(err, context.Canceled):
				rt.Log.Warn("quarters of the last run not completed", "error", err)
			case n > 0:
				rt.Log.Info("quarters of the last run completed", "rows", n)
			}
		}()
	}
	rt.Quality.Run(until)
}

// recomputeBusy is the part of the write queue, in percent of the threshold
// of the deep searches, over which computing statistics again waits.
const recomputeBusy = 0.5

// recompute computes a part of the statistics of a day again. It returns
// quality.ErrBusy while calls arrive faster than they are stored.
func (rt *Runtime) recompute(ctx context.Context, day storage.Date, from int, dry bool) (quality.Recomputed, error) {
	if rt.store == nil {
		return quality.Recomputed{}, quality.ErrNoCalls
	}
	cfg := rt.Config()
	if 100*rt.Queue.Fill() > recomputeBusy*float64(cfg.DeepSearch.PauseQueuePct) || rt.Queue.Failing() {
		return quality.Recomputed{Next: from}, quality.ErrBusy
	}
	out, err := rt.Quality.Recompute(ctx, rt.store, DayRule(cfg), day, from, dry)
	if errors.Is(err, storage.ErrTimeout) || errors.Is(err, storage.ErrUnavailable) {
		err = errcode.Wrap(errcode.StorageUnreachable, err, err.Error())
	}
	return out, err
}
