// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/hepsrv"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/search/saved"
)

// apiStop bounds how long a stop waits for answers in progress: the calls
// still have to be stored in the time of shutdown.timeout.
const apiStop = 2 * time.Second

// openAPI opens the access record and the listener of the API, after the
// storage. The returned function releases them when the start fails.
func (rt *Runtime) openAPI(cfg *config.Config) (func(), error) {
	if !cfg.API.Enabled {
		return func() {}, nil
	}
	log, err := accesslog.Open(accesslog.Options{
		StateDir: cfg.State.Dir, Clock: rt.Clock, Metrics: rt.Metrics, Event: rt.Events.Add,
		Retention: func() time.Duration { return rt.Config().AccessLog.Retention.D() },
		MaxBytes:  func() int64 { return int64(rt.Config().AccessLog.MaxBytes) },
	})
	if err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	key, err := search.LoadKey(rt.State)
	if err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	o := api.Options{
		Config: func() config.API { return rt.Config().API }, SourceURL: cfg.Server.SourceURL,
		Authenticate: rt.APITokens.Authenticate, AccessLog: log, Clock: rt.Clock, Metrics: rt.Metrics, Event: rt.Events.Add, Log: rt.Log,
		Opener: &search.Opener{Index: rt.Index, Shards: rt.Shards, Closer: rt.Closer, Queue: rt.Queue, Clock: rt.Clock},
		Nodes:  rt.Nodes, Admin: rt.Admin, Collector: rt, Live: rt.Hub, Token: rt.APITokens.Identity,
	}
	if rt.store != nil {
		o.Searcher = search.New(search.Options{Storage: rt.store, Key: key, Config: func() config.Search { return rt.Config().Search }, Clock: rt.Clock, Metrics: rt.Metrics})
		o.Opener.Storage, o.Transactions = rt.store, rt.store
		if o.Deep, err = deep.Open(deep.Options{
			StateDir: cfg.State.Dir, Storage: rt.store.Background(), Config: func() config.DeepSearch { return rt.Config().DeepSearch },
			DefaultRange: func() time.Duration { return rt.Config().Search.DefaultRange.D() }, Key: key, Pressure: rt.pressure,
			Clock: rt.Clock, Metrics: rt.Metrics, Log: rt.Log,
		}); err != nil {
			return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
		}
	}
	if o.Saved, err = saved.Open(saved.Options{
		State: rt.State, MaxPerOwner: func() int { return rt.Config().SavedSearches.MaxPerOwner }, MaxRange: func() time.Duration { return rt.Config().Search.MaxRange.D() },
		Token: rt.APITokens.Identity, Clock: rt.Clock,
	}); err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	s, err := api.New(o)
	if err != nil {
		return nil, err
	}
	if err := s.Listen(); err != nil {
		return nil, err
	}
	rt.API, rt.AccessLog, rt.Deep = s, log, o.Deep
	rt.APITokens.OnEnd(access.EndedStreams, s.EndStreams)
	rt.APITokens.OnEnd(access.EndedSaved, o.Saved.EndToken)
	if rt.Deep != nil {
		rt.APITokens.OnEnd(access.EndedDeepSearches, rt.Deep.EndToken)
	}
	return s.Close, nil
}

// pressure is what makes deep searches yield to the calls that arrive: only
// what is lost because there was no time or room for it.
func (rt *Runtime) pressure() deep.Pressure {
	p := deep.Pressure{Fill: rt.Queue.Fill()}
	for _, c := range []*metrics.Counter{
		rt.Metrics.Counter("collector_drops_total", writeq.ReasonQueueFull),
		rt.Metrics.Counter("collector_drops_total", assembly.ReasonActiveCallsCap),
		rt.Metrics.Counter("collector_hep_refused_total", hepsrv.ReasonQueueFull),
		rt.Metrics.Counter("collector_agent_drops_total", "queue_full"), // of an agent that could not send
	} {
		p.Dropped += c.Value()
	}
	return p
}

// serveAPI answers until stopAPI. The channel closes when everything of the
// API ended.
func (rt *Runtime) serveAPI(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if rt.API == nil {
		close(done)
		return done
	}
	// The record is written until the last answer.
	logCtx, stopLog := context.WithCancel(context.WithoutCancel(ctx))
	var record, serving sync.WaitGroup
	record.Go(func() { rt.AccessLog.Run(logCtx) })
	serving.Go(func() { rt.API.Run(ctx) })
	serving.Go(func() {
		if err := rt.API.Serve(); err != nil {
			rt.Log.Error("API listener", "error", err)
		}
	})
	go func() {
		defer close(done)
		serving.Wait()
		stopLog()
		record.Wait()
	}()
	return done
}

func (rt *Runtime) stopAPI(ctx context.Context, done <-chan struct{}) {
	if rt.API != nil {
		ctx, cancel := context.WithTimeout(ctx, apiStop)
		defer cancel()
		if err := rt.API.Shutdown(ctx); err != nil {
			rt.Log.Warn("answers of the API were cut to stop in time", "error", err)
		}
	}
	<-done
}

func (rt *Runtime) apiAddr() string {
	if rt.API == nil {
		return ""
	}
	return rt.API.Addr().String()
}
