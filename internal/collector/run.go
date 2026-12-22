// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package collector is `aztarn collector run`: it wires configuration,
// state, observability, the assembly shards and the listeners (spec 002).
package collector

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ratelog"
)

func init() { cli.CollectorRun = Run }

// Runtime is a running collector.
type Runtime struct {
	Log     *slog.Logger
	LogRing *ratelog.Ring
	Clock   clock.Clock
	Metrics *metrics.Registry
	Events  *observe.EventLog
	Nodes   *nodes.Registry
	State   state.State
	Router  *ingest.Router
	Observe *observe.Server
	Started time.Time

	// Assembly: clock correction, the live index and hub, and one shard
	// per router inbox.
	Corrector *clockcorr.Corrector
	Index     *live.Index
	Hub       *live.Hub
	Shards    []*assembly.Shard

	cfg     atomic.Pointer[config.Config]
	level   *slog.LevelVar
	path    string
	started chan struct{}

	// Shard runs the loop of one shard until its inbox closes: the
	// assembly by default; tests may replace it.
	Shard func(ctx context.Context, rt *Runtime, shard int)
}

// StartedC is closed once every listener is up.
func (rt *Runtime) StartedC() <-chan struct{} { return rt.started }

// Config returns the configuration in effect.
func (rt *Runtime) Config() *config.Config { return rt.cfg.Load() }

// LogLevel parses a log level; unknown values are info.
func LogLevel(s string) slog.Level {
	var l slog.Level
	if l.UnmarshalText([]byte(s)) != nil {
		return slog.LevelInfo
	}
	return l
}

// New builds the runtime without starting anything: logs, metrics, events,
// node registry and state store (AZ-1101 when the directory is not usable).
func New(cfg *config.Config, path string, stderr io.Writer, clk clock.Clock) (*Runtime, error) {
	rt := &Runtime{Clock: clk, Metrics: metrics.New(), Nodes: nodes.New(), path: path, level: new(slog.LevelVar), started: make(chan struct{})}
	rt.level.Set(LogLevel(cfg.Log.Level))
	rt.LogRing = ratelog.NewRing(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: rt.level}))
	rt.Log = slog.New(ratelog.New(rt.LogRing, clk))
	rt.Events = observe.NewEventLog(rt.Log, clk, rt.Metrics)
	rt.cfg.Store(cfg)
	st, err := state.Open(cfg.State.Dir)
	if err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	rt.State = st
	rt.Router = ingest.NewRouter(ingest.LocalOwner{N: cfg.Assembly.Shards}, cfg.Assembly.Shards, cfg.Assembly.Inbox, 4*cfg.Limits.ActiveCalls)
	rt.Corrector = clockcorr.New(ClockConfig(cfg), rt.Events.Add, rt.Metrics)
	rt.Index = live.NewIndex(cfg.Assembly.Shards)
	rt.Hub = live.NewHub(cfg.Live.MaxSubscribers, cfg.Live.Ring, rt.Index, rt.Metrics, clk.Now)
	for i := range cfg.Assembly.Shards {
		rt.Shards = append(rt.Shards, assembly.NewShard(i, AssemblyConfig(cfg), assembly.Deps{
			Clock: clk, Corrector: rt.Corrector, Flows: rt.Router.Flows(), Index: rt.Index, Hub: rt.Hub, Metrics: rt.Metrics,
		}))
	}
	rt.Shard = assemblyShard
	return rt, nil
}

// ClockConfig is the clock correction part of the configuration.
func ClockConfig(cfg *config.Config) clockcorr.Config {
	return clockcorr.Config{OffsetThreshold: cfg.Clock.OffsetThreshold.D(), StepThreshold: cfg.Clock.StepThreshold.D(), MinConfidence: cfg.Clock.MinConfidence}
}

// AssemblyConfig is the shard part of the configuration.
func AssemblyConfig(cfg *config.Config) assembly.Config {
	l := cfg.Limits
	return assembly.Config{DedupWindow: cfg.Assembly.DedupWindow.D(), Limits: assembly.Limits{
		ActiveCalls: max(1, l.ActiveCalls/cfg.Assembly.Shards), HopsPerCall: l.HopsPerCall, RawBytesPerCall: int64(l.RawBytesPerCall),
		FlowsPerCall: l.FlowsPerCall, RTCPPerCall: l.RTCPPerCall, DialogsPerCall: l.DialogsPerCall,
	}}
}

// assemblyShard runs shard i's assembly loop.
func assemblyShard(ctx context.Context, rt *Runtime, i int) {
	rt.Shards[i].Run(ctx, rt.Router.Inbox(i))
}

// Run is `aztarn collector run` after the configuration was validated.
func Run(ctx context.Context, env *cli.Env, cfg *config.Config, path string) int {
	rt, err := New(cfg, path, env.Stderr, clock.Real())
	if err != nil {
		return cli.Fail(env, err, cli.CollectorExitRuntime)
	}
	if err := rt.Serve(ctx); err != nil {
		rt.Log.Error("collector stopped", "error", err)
		return cli.CollectorExitRuntime
	}
	return cli.ExitOK
}

// Serve starts observability and the shards, reloads on SIGHUP and stops
// when ctx ends (SIGTERM).
func (rt *Runtime) Serve(ctx context.Context) error {
	cfg := rt.Config()
	rt.Started = rt.Clock.Now()
	rt.Observe = observe.NewServer(rt.Metrics, nil)
	if err := rt.Observe.Listen(cfg.Observe.Listen); err != nil {
		return err
	}
	go func() {
		if err := rt.Observe.Serve(); err != nil {
			rt.Log.Error("observability server", "error", err)
		}
	}()

	var shards sync.WaitGroup
	for i := range rt.Router.Shards() {
		shards.Go(func() { rt.Shard(ctx, rt, i) })
	}
	go rt.gauges(ctx)

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	rt.Log.Info("collector started", "observe", rt.Observe.Addr().String(), "shards", rt.Router.Shards(), "state_dir", cfg.State.Dir)
	close(rt.started)

	for {
		select {
		case <-hup:
			if _, err := rt.Reload(); err != nil {
				rt.Log.Error("reload refused", "error", err)
			}
		case <-ctx.Done():
			rt.Log.Info("collector stopping")
			shutdown, cancel := context.WithTimeout(context.Background(), rt.Config().Shutdown.Timeout.D())
			defer cancel()
			rt.Router.Close()
			shards.Wait()
			_ = rt.Observe.Shutdown(shutdown)
			rt.Log.Info("collector stopped")
			return nil
		}
	}
}

func (rt *Runtime) gauges(ctx context.Context) {
	t := rt.Clock.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C():
			for i := range rt.Router.Shards() {
				rt.Metrics.Gauge("collector_shard_inbox_items", strconv.Itoa(i)).Set(float64(rt.Router.InboxLen(i)))
			}
			rt.Nodes.Sweep(now)
		}
	}
}

// ErrReload wraps the errors of a reload that was refused; the running
// configuration stays in effect.
var ErrReload = errors.New("configuration not reloaded")

// Reload re-reads the configuration file. Restart keys keep their
// running value (AZ-1142, one log line per key); the new configuration
// is returned when it applied.
func (rt *Runtime) Reload() (*config.Config, error) {
	next, err := config.Load(rt.path)
	if err == nil {
		if errs := config.Check(next, config.HostEnv(), 0); len(errs) > 0 {
			err = errs
		}
	}
	if err != nil {
		return nil, errors.Join(ErrReload, err)
	}
	old := rt.Config()
	for _, key := range config.KeepRestartKeys(old, next) {
		rt.Log.Warn("key needs a restart; running value kept", "code", errcode.CollectorConfigRestart.ID(), "key", key)
	}
	rt.level.Set(LogLevel(next.Log.Level))
	rt.Corrector.SetConfig(ClockConfig(next))
	rt.Hub.SetLimits(next.Live.MaxSubscribers, next.Live.Ring)
	for _, sh := range rt.Shards {
		sh.SetConfig(AssemblyConfig(next))
	}
	rt.cfg.Store(next)
	rt.Log.Info("configuration reloaded")
	return next, nil
}
