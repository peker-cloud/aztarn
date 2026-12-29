// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/build"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/hepsrv"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/search/saved"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/ui"
	"github.com/peker-cloud/aztarn/internal/ui/panel"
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
		Written:   rt.Forwarder.Access,
	})
	if err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	rt.Verifier.Access = log
	key, err := search.LoadKey(rt.State)
	if err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	o := api.Options{
		Config: func() config.API { return rt.Config().API }, Search: func() config.Search { return rt.Config().Search }, SourceURL: cfg.Server.SourceURL,
		Authenticate: rt.APITokens.Authenticate, AccessLog: log, Clock: rt.Clock, Metrics: rt.Metrics, Event: rt.Events.Add, Log: rt.Log,
		Opener: &search.Opener{Index: rt.Index, Shards: rt.Shards, Closer: rt.Closer, Queue: rt.Queue, Clock: rt.Clock},
		Groups: &search.Groups{Memory: rt.correlator.engine, Said: func(id correlation.ID) []correlation.Outcome { return rt.correlator.Outcomes(assembly.UUID(id)) }, Index: rt.Index, Queue: rt.Queue},
		Nodes:  rt.Nodes, Admin: rt.Admin, Collector: rt, Live: rt.Hub, Current: rt.identity, Accounts: rt.Accounts, SSO: rt.SignOn, Audit: records{rt.Verifier, audit.NewReader(cfg.State.Dir, rt.Clock)},
		Definitions: rt.Definitions, Suppressions: rt.Suppressions, Forms: rt.Names.Forms, Alerts: rt.alerting.forAPI(), Collected: rt.Observe.ServeEncrypted,
	}
	if rt.store != nil {
		o.Groups.Storage = rt.store
		searcher := search.New(search.Options{Storage: rt.store, Legs: o.Groups.Legs, Key: key, Config: func() config.Search { return rt.Config().Search }, Clock: rt.Clock, Metrics: rt.Metrics, Forms: rt.Names.Forms})
		o.Searcher = searcher
		o.Opener.Storage, o.Transactions, o.Acknowledged = rt.store, rt.store, rt.store
		o.Quality = quality.NewViews(quality.ViewOptions{
			Storage: rt.store, Pending: rt.Quality.Pending, Read: rt.Quality.Read, Definitions: rt.Definitions.Current, Limited: searcher.Limited, Clock: rt.Clock,
			DefaultRange: func() time.Duration { return rt.Config().Search.DefaultRange.D() }, Minutes: func() time.Duration { return rt.Config().Storage.Retention.QualityMinute.D() },
		})
		if o.Deep, err = deep.Open(deep.Options{
			StateDir: cfg.State.Dir, Storage: rt.store.Background(), Config: func() config.DeepSearch { return rt.Config().DeepSearch },
			DefaultRange: func() time.Duration { return rt.Config().Search.DefaultRange.D() }, Key: key, Pressure: rt.pressure, Forms: rt.Names.Forms, Legs: o.Groups.Legs,
			Clock: rt.Clock, Metrics: rt.Metrics, Log: rt.Log,
		}); err != nil {
			return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
		}
	}
	if o.Saved, err = saved.Open(saved.Options{
		State: rt.State, MaxPerOwner: func() int { return rt.Config().SavedSearches.MaxPerOwner }, MaxRange: func() time.Duration { return rt.Config().Search.MaxRange.D() },
		Current: rt.identity, Gone: rt.gone, Clock: rt.Clock,
		Role: func(who *access.Identity, id string) bool {
			if !who.Can(access.ManageUsers) {
				return slices.Contains(who.Roles, id)
			}
			_, err := rt.Accounts.Role(id)
			return err == nil
		},
	}); err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	var s *api.Server
	if cfg.ServesUI() {
		if o.Sessions, err = session.Open(session.Options{
			State: rt.State, Config: func() config.UI { return rt.Config().UI }, Identity: rt.ofSession, Used: rt.usedBySession,
			Clock: rt.Clock, Metrics: rt.Metrics, Log: rt.Log,
			Ended: func(x session.Session, who *access.Identity, why session.Reason) {
				s.EndSession(x.ID, why)
				rt.recordEnd(log, x, who, why)
			},
		}); err != nil {
			return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
		}
	}
	if o.Sessions != nil {
		if rt.Preferences, err = session.OpenPreferences(session.PreferenceOptions{
			State: rt.State, Current: rt.identity, Gone: rt.gone, Expired: rt.expired, Log: rt.Log,
		}); err != nil {
			return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
		}
	}
	if s, err = api.New(o); err != nil {
		return nil, err
	}
	if o.Sessions != nil {
		var load deep.Load
		p := panel.Options{
			Hub: rt.Hub, Nodes: rt.Nodes.List, Pending: rt.Aggregates.Pending, Clock: rt.Clock, Metrics: rt.Metrics,
			Pressed: func() bool {
				return load.Look(rt.Clock.Now(), rt.pressure(), rt.Config().DeepSearch.PauseQueuePct) != ""
			},
		}
		if o.Searcher != nil {
			p.Counts = o.Searcher.Counts
			p.Quality = o.Quality.View
			p.Trunks = func() bool { return len(rt.Definitions.Current().Document().Trunks) > 0 }
		}
		rt.Panels = panel.New(p)
		pages, err := ui.New(ui.Options{API: s, Panels: rt.Panels, Preferences: rt.Preferences, SourceURL: cfg.Server.SourceURL, Build: build.Read(), Clock: rt.Clock, Metrics: rt.Metrics, Log: rt.Log})
		if err != nil {
			return nil, err
		}
		s.Pages(pages)
	}
	if err := s.Listen(); err != nil {
		return nil, err
	}
	rt.API, rt.AccessLog, rt.Deep, rt.Sessions = s, log, o.Deep, o.Sessions
	rt.onEnd(access.EndedStreams, s.EndStreams)
	rt.APITokens.OnOwner(func(token, owner string) {
		u, err := rt.Accounts.User(owner)
		if err != nil {
			return
		}
		from, to := access.Ref{Kind: access.KindToken, ID: token}, &access.Identity{Kind: access.KindUser, ID: u.ID, Name: u.Name}
		o.Saved.Pass(from, to)
		if rt.Preferences != nil {
			rt.Preferences.Pass(from, to.Ref())
		}
	})
	rt.onEnd(access.EndedSaved, o.Saved.EndOf)
	if rt.Sessions != nil {
		rt.onEnd(access.EndedSessions, rt.Sessions.EndOf)
		rt.onEnd(access.EndedPreferences, rt.Preferences.EndOf)
	}
	if rt.Deep != nil {
		rt.onEnd(access.EndedDeepSearches, rt.Deep.EndOf)
	}
	return s.Close, nil
}

// onEnd registers what a token or an account leaves when it ends.
func (rt *Runtime) onEnd(kind string, fn func(who access.Ref, why access.TokenState) int) {
	of := func(k access.Kind) func(string, access.TokenState) int {
		return func(id string, why access.TokenState) int { return fn(access.Ref{Kind: k, ID: id}, why) }
	}
	rt.APITokens.OnEnd(kind, of(access.KindToken))
	rt.Accounts.OnEnd(kind, func(id string, why access.TokenState) int {
		n := of(access.KindUser)(id, why)
		if kind == access.EndedSaved || kind == access.EndedPreferences {
			return n // which their tokens keep until they are revoked
		}
		// What a token does ends with what its owner can do.
		for _, t := range rt.APITokens.Of(id) {
			n += of(access.KindToken)(t.ID, why)
		}
		return n
	})
}

// identity returns who somebody is now, false when they are not valid.
func (rt *Runtime) identity(who access.Ref) (*access.Identity, bool) {
	switch who.Kind {
	case access.KindToken:
		return rt.APITokens.Identity(who.ID)
	case access.KindUser:
		return rt.Accounts.Identity(who.ID)
	}
	return nil, false
}

// gone tells whether somebody does not come back.
func (rt *Runtime) gone(who access.Ref) bool {
	switch who.Kind {
	case access.KindToken:
		return rt.APITokens.Gone(who.ID)
	case access.KindUser:
		// While the file of accounts cannot be read, nothing of theirs is
		// deleted.
		return rt.Accounts.Unreadable() == nil && !rt.Accounts.Exists(who.ID)
	}
	return true
}

// ofSession is identity for a session. That of a token goes on only while
// tokens open what it shows (008 FR-016).
func (rt *Runtime) ofSession(who access.Ref, kind session.Kind) (*access.Identity, bool) {
	return rt.behind(who, kind, rt.APITokens.Identity)
}

func (rt *Runtime) usedBySession(who access.Ref, kind session.Kind) (*access.Identity, bool) {
	return rt.behind(who, kind, rt.APITokens.Used)
}

func (rt *Runtime) behind(who access.Ref, kind session.Kind, token func(string) (*access.Identity, bool)) (*access.Identity, bool) {
	switch {
	case who.Kind == access.KindUser && kind == session.Setup:
		return rt.Accounts.Setup(who.ID)
	case who.Kind == access.KindUser:
		return rt.Accounts.Identity(who.ID)
	case kind == session.Monitoring || kind == session.Normal && rt.Accounts.TokensOpenAll():
		return token(who.ID)
	}
	return nil, false
}

// expired returns when the API tokens that are not valid any more ended.
func (rt *Runtime) expired() map[string]time.Time {
	out := map[string]time.Time{}
	for _, t := range rt.APITokens.List(true) {
		if _, ok := rt.APITokens.Identity(t.ID); !ok {
			out[t.ID] = t.ExpiresAt
		}
	}
	return out
}

// recordEnd writes the end of a session that no request asked for; signing
// out leaves the record of its request. The session is over whether or not
// it can be recorded.
func (rt *Runtime) recordEnd(log *accesslog.Log, x session.Session, who *access.Identity, why session.Reason) {
	if why == session.SignOut {
		return
	}
	r := accesslog.Record{
		Action: accesslog.SessionEnd, Who: accesslog.WhoIs(who), Result: accesslog.OK,
		Object: &accesslog.Object{Session: string(x.Kind), Reason: string(why)},
	}
	if r.Who == nil { // its token or account is not valid any more
		r.Who = &accesslog.Who{Kind: x.Identity.Kind, ID: x.Identity.ID}
	}
	if err := log.Write(r); err != nil {
		rt.Log.Error("the end of a session was not recorded", "error", err)
	}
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
	if rt.Sessions != nil {
		serving.Go(func() { rt.Sessions.Run(ctx) })
		serving.Go(func() { rt.Panels.Run(ctx) })
	}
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
