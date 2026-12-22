// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package collector is `aztarn collector run`: it wires configuration,
// state, observability, the assembly shards and the listeners (spec 002).
package collector

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/agentsrv"
	"github.com/peker-cloud/aztarn/internal/collector/aggregate"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/hepsrv"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/pki"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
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

	// Agents: the internal CA, tokens, persisted nodes, the agent
	// listener, the admin socket and its audit file.
	Authority *pki.Authority
	Tokens    *state.Tokens
	NodeStore *state.NodeStore
	Audit     *admin.FileSink
	Agents    *agentsrv.Server
	Admin     *admin.Server

	// HEP receives HEP v2 and v3 from the configured sources.
	HEP *hepsrv.Server

	// Storage: closed calls and late additions go through the closer,
	// per-minute aggregates through the aggregator, both into the write
	// queue in front of the sink. Until storage (003) the sink is a
	// bounded in-memory sink; tests may replace it with Queue.SetSink.
	Sink       *writeq.MemSink
	Queue      *writeq.Queue
	Closer     *closer.Closer
	Aggregates *aggregate.Aggregator
	lateLimits *closer.LateLimits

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
	if rt.Authority, err = pki.Load(st, cfg.Agents.ServerNames, cfg.Agents.CertValidity.D(), clk.Now); err != nil {
		return nil, err
	}
	if rt.NodeStore, err = state.OpenNodes(st); err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	if rt.Audit, err = admin.OpenAudit(cfg.State.Dir); err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	rt.Tokens = state.NewTokens(st, clk.Now)
	rt.loadNodes()
	rt.Router = ingest.NewRouter(ingest.LocalOwner{N: cfg.Assembly.Shards}, cfg.Assembly.Shards, cfg.Assembly.Inbox, 4*cfg.Limits.ActiveCalls)
	rt.Corrector = clockcorr.New(ClockConfig(cfg), rt.Events.Add, rt.Metrics)
	rt.Sink = writeq.NewMemSink(MemSinkRecords)
	rt.Queue = writeq.New(rt.Sink, writeq.Options{MaxBytes: int64(cfg.WriteQ.MaxBytes), Batch: cfg.WriteQ.Batch, Clock: clk, Metrics: rt.Metrics, Events: rt.Events.Add})
	if rt.Closer, err = closer.New(rt.Queue.Push, nil); err != nil {
		return nil, err
	}
	rt.Aggregates = aggregate.New(rt.Queue.Push, cfg.Limits.AggregateKeys, clk, rt.Metrics)
	rt.lateLimits = closer.NewLateLimits(cfg.Assembly.LateWindow.D(), cfg.Limits.LateIndex, cfg.Assembly.Shards)
	rt.Index = live.NewIndex(cfg.Assembly.Shards)
	rt.Hub = live.NewHub(cfg.Live.MaxSubscribers, cfg.Live.Ring, rt.Index, rt.Metrics, clk.Now)
	for i := range cfg.Assembly.Shards {
		rt.Shards = append(rt.Shards, assembly.NewShard(i, AssemblyConfig(cfg), assembly.Deps{
			Clock: clk, Corrector: rt.Corrector, Flows: rt.Router.Flows(), Index: rt.Index, Hub: rt.Hub, Metrics: rt.Metrics,
			Late: rt.Closer.NewLate(rt.lateLimits, rt.Metrics), Closed: rt.closed, NonInvite: rt.Aggregates.Item,
			Evicted: rt.Aggregates.Call, Dropped: rt.Aggregates.Dropped, Events: rt.Events.Add,
		}))
	}
	rt.Shard = assemblyShard
	rt.Agents = agentsrv.New(agentsrv.Deps{
		Authority: rt.Authority, Tokens: rt.Tokens, Store: rt.NodeStore, Nodes: rt.Nodes, Corrector: rt.Corrector,
		Router: rt.Router, Metrics: rt.Metrics, Log: rt.Log, Clock: clk, Events: rt.Events.Add, NonInvite: rt.Aggregates.Item,
	}, cfg.Agents.MaxConnections)
	if rt.HEP, err = hepsrv.New(hepsrv.Deps{Router: rt.Router, Nodes: rt.Nodes, Metrics: rt.Metrics, Log: rt.Log, Clock: clk}, cfg.HEP.Sources, cfg.HEP.Queue); err != nil {
		return nil, err
	}
	rt.Admin = admin.New(admin.Deps{
		Status: func() any { return rt.StatusView() }, Diag: func() any { return rt.DiagView() },
		Tokens: rt.Tokens, Store: rt.NodeStore, Nodes: rt.Nodes, Disconnect: rt.Agents.Disconnect, Pin: rt.Authority.Pin,
		TokenDefaults: rt.tokenDefaults, Audit: rt.Audit, Clock: clk, Log: rt.Log,
	})
	return rt, nil
}

// MemSinkRecords bounds the in-memory sink used until storage (003).
const MemSinkRecords = 10000

// closed queues a closed call's record and counts its outcome.
func (rt *Runtime) closed(c *assembly.Call) {
	rt.Closer.Closed(c)
	rt.Aggregates.Call(c)
}

// loadNodes fills the registry with the enrolled agents of the store.
func (rt *Runtime) loadNodes() {
	for _, r := range rt.NodeStore.List() {
		rt.Nodes.Update(r.ID, nodes.KindAgent, nodes.AuthCertificate, func(s *nodes.Status) {
			s.Cert = &nodes.Cert{Serial: r.Cert.Serial, NotAfter: r.Cert.NotAfter}
			s.BootID, s.LastAppliedSeq = r.BootID, r.LastAppliedSeq
			if r.Revoked != nil {
				s.Revoked, s.Connection = &nodes.Revocation{At: r.Revoked.At, Actor: r.Revoked.Actor}, nodes.Revoked
			}
		})
	}
}

// tokenDefaults are agents.token_ttl and the address embedded in tokens:
// the first server name with the agents.listen port (contracts/cli.md).
func (rt *Runtime) tokenDefaults() (time.Duration, string) {
	cfg := rt.Config()
	_, port, err := net.SplitHostPort(cfg.Agents.Listen)
	if err != nil || port == "" {
		port = "9060"
	}
	host := ""
	if len(cfg.Agents.ServerNames) > 0 {
		host = cfg.Agents.ServerNames[0]
	}
	return cfg.Agents.TokenTTL.D(), net.JoinHostPort(host, port)
}

// ClockConfig is the clock correction part of the configuration.
func ClockConfig(cfg *config.Config) clockcorr.Config {
	return clockcorr.Config{OffsetThreshold: cfg.Clock.OffsetThreshold.D(), StepThreshold: cfg.Clock.StepThreshold.D(), MinConfidence: cfg.Clock.MinConfidence}
}

// AssemblyConfig is the shard part of the configuration.
func AssemblyConfig(cfg *config.Config) assembly.Config {
	l := cfg.Limits
	t := cfg.Timeouts
	return assembly.Config{DedupWindow: cfg.Assembly.DedupWindow.D(), Limits: assembly.Limits{
		ActiveCalls: max(1, l.ActiveCalls/cfg.Assembly.Shards), HopsPerCall: l.HopsPerCall, RawBytesPerCall: int64(l.RawBytesPerCall),
		FlowsPerCall: l.FlowsPerCall, RTCPPerCall: l.RTCPPerCall, DialogsPerCall: l.DialogsPerCall,
	}, Timeouts: assembly.Timeouts{
		CloseGrace: t.CloseGrace.D(), NoMedia: t.NoMedia.D(), SessionTimerExtra: t.SessionTimerExtra.D(),
		MaxDuration: t.MaxDuration.D(), Unanswered: t.Unanswered.D(),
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
	if err := rt.Agents.Listen(cfg.Agents.Listen); err != nil {
		return err
	}
	if err := rt.listenHEP(cfg); err != nil {
		return err
	}
	rt.Observe = observe.NewServer(rt.Metrics, rt.failing)
	if err := rt.Observe.Listen(cfg.Observe.Listen); err != nil {
		return err
	}
	go func() {
		if err := rt.Observe.Serve(); err != nil {
			rt.Log.Error("observability server", "error", err)
		}
	}()

	// The writer and the aggregate flush outlive ctx: they stop after
	// the shards closed their calls (graceful stop, FR-030).
	writeCtx, stopWriter := context.WithCancel(context.Background())
	defer stopWriter()
	var storage sync.WaitGroup
	writerDone := make(chan struct{})
	go func() { defer close(writerDone); rt.Queue.Run(writeCtx) }()
	aggCtx, stopAggregates := context.WithCancel(context.Background())
	defer stopAggregates()
	storage.Go(func() { rt.Aggregates.Run(aggCtx) })

	var shards sync.WaitGroup
	for i := range rt.Router.Shards() {
		shards.Go(func() { rt.Shard(ctx, rt, i) })
	}
	go rt.gauges(ctx)
	agentsDone := make(chan struct{})
	go func() {
		defer close(agentsDone)
		if err := rt.Agents.Serve(ctx); err != nil {
			rt.Log.Error("agent listener", "error", err)
		}
	}()
	hepDone := make(chan struct{})
	go func() {
		defer close(hepDone)
		rt.HEP.Serve(ctx)
	}()
	adminDone := make(chan struct{})
	if ln, err := admin.Listen(cfg.Admin.Socket, cfg.Admin.Group); err != nil {
		rt.Log.Error("admin socket not available", "code", errcode.CollectorAdminUnavailable.ID(), "socket", cfg.Admin.Socket, "error", err)
		close(adminDone)
	} else {
		go func() {
			defer close(adminDone)
			if err := rt.Admin.Serve(ctx, ln); err != nil {
				rt.Log.Error("admin socket", "error", err)
			}
		}()
	}

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	hepUDP, hepTCP, hepTLS := rt.HEP.Addrs()
	rt.Log.Info("collector started", "agents", rt.Agents.Addr().String(), "observe", rt.Observe.Addr().String(),
		"hep_udp", addrString(hepUDP), "hep_tcp", addrString(hepTCP), "hep_tls", addrString(hepTLS), "shards", rt.Router.Shards(), "state_dir", cfg.State.Dir)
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
			// Sessions end after their current batch is acknowledged; no
			// item is routed after the router closes.
			if err := rt.Agents.Shutdown(shutdown); err != nil {
				rt.Log.Error("agent sessions not stopped in time", "error", err)
			}
			<-agentsDone
			<-hepDone
			<-adminDone
			// Shards close their calls with collector_shutdown when their
			// inbox closes; the aggregates flush every open minute; the
			// queue is written until shutdown.timeout, and what is left is
			// counted as dropped.
			rt.Router.Close()
			shards.Wait()
			stopAggregates()
			storage.Wait()
			stopWriter()
			<-writerDone
			if n := rt.Queue.Drain(shutdown); n > 0 {
				rt.Log.Error("records not written before shutdown.timeout", "dropped", n)
			}
			_ = rt.Observe.Shutdown(shutdown)
			rt.Log.Info("collector stopped")
			return nil
		}
	}
}

// addrString is a listener address, or "" for a closed listener.
func addrString(a net.Addr) string {
	if a == nil {
		return ""
	}
	return a.String()
}

// listenHEP opens the HEP listeners that have an address; none opens
// without a source. TLS uses hep.tls when set, else the internal CA's
// server certificate; no client certificate is asked for.
func (rt *Runtime) listenHEP(cfg *config.Config) error {
	var tlsCfg *tls.Config
	if cfg.HEP.Listen.TLS != "" {
		cert := rt.Authority.ServerCertificate()
		if cfg.HEP.TLS.CertFile != "" {
			var err error
			if cert, err = tls.LoadX509KeyPair(cfg.HEP.TLS.CertFile, cfg.HEP.TLS.KeyFile); err != nil {
				return errcode.Wrap(errcode.CollectorConfigInvalid, err, "hep.tls")
			}
		}
		tlsCfg = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	return rt.HEP.Listen(cfg.HEP.Listen.UDP, cfg.HEP.Listen.TCP, cfg.HEP.Listen.TLS, tlsCfg)
}

func (rt *Runtime) gauges(ctx context.Context) {
	t := rt.Clock.NewTicker(time.Second)
	defer t.Stop()
	cleanup := rt.Clock.NewTicker(time.Hour)
	defer cleanup.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-cleanup.C():
			if n, err := rt.Tokens.Cleanup(); err != nil {
				rt.Log.Error("enrollment token cleanup", "error", err)
			} else if n > 0 {
				rt.Log.Info("enrollment tokens removed after retention", "count", n)
			}
		case now := <-t.C():
			for i := range rt.Router.Shards() {
				rt.Metrics.Gauge("collector_shard_inbox_items", strconv.Itoa(i)).Set(float64(rt.Router.InboxLen(i)))
			}
			rt.Nodes.Sweep(now)
			rt.hepClocks()
		}
	}
}

// hepClocks copies the passive offset estimates of HEP nodes (R-10) into
// node status: measured offsets reach agent nodes with each batch, but a
// HEP node's estimate changes in the shards.
func (rt *Runtime) hepClocks() {
	for _, n := range rt.Nodes.List() {
		if n.Kind != nodes.KindHEP {
			continue
		}
		rec, ok := rt.Corrector.Get(n.ID)
		if !ok {
			continue
		}
		c := &nodes.Clock{OffsetNS: rec.OffsetNS, Source: string(rec.Source), Confidence: rec.Confidence, EstimatedAgainst: rec.EstimatedAgainst}
		rt.Nodes.Update(n.ID, nodes.KindHEP, n.Auth, func(s *nodes.Status) { s.Clock = c })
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
		rt.auditReload(errcode.CollectorConfigInvalid)
		return nil, errors.Join(ErrReload, err)
	}
	old := rt.Config()
	for _, key := range config.KeepRestartKeys(old, next) {
		rt.Log.Warn("key needs a restart; running value kept", "code", errcode.CollectorConfigRestart.ID(), "key", key)
	}
	rt.level.Set(LogLevel(next.Log.Level))
	rt.Corrector.SetConfig(ClockConfig(next))
	rt.Hub.SetLimits(next.Live.MaxSubscribers, next.Live.Ring)
	rt.Agents.SetMaxConnections(next.Agents.MaxConnections)
	if err := rt.HEP.SetSources(next.HEP.Sources); err != nil {
		rt.Log.Error("HEP sources not reloaded", "error", err)
	}
	rt.Authority.SetValidity(next.Agents.CertValidity.D())
	for _, sh := range rt.Shards {
		sh.SetConfig(AssemblyConfig(next))
	}
	rt.lateLimits.Set(next.Assembly.LateWindow.D(), next.Limits.LateIndex, old.Assembly.Shards)
	rt.Queue.SetLimits(int64(next.WriteQ.MaxBytes), next.WriteQ.Batch)
	rt.Aggregates.SetKeyCap(next.Limits.AggregateKeys)
	rt.cfg.Store(next)
	rt.auditReload(errcode.Code{})
	rt.Log.Info("configuration reloaded")
	return next, nil
}

// auditReload records a reload in the audit file; the zero code is a
// reload that applied. The signal's sender is not known: the actor is the
// collector process.
func (rt *Runtime) auditReload(code errcode.Code) {
	rec := admin.Record{At: rt.Clock.Now(), Actor: processActor(), Action: admin.ActionConfigReload, Target: rt.path, Result: admin.ResultOK}
	if code.Number != 0 {
		rec.Result, rec.Code = admin.ResultRefused, code.ID()
	}
	if err := rt.Audit.Write(rec); err != nil {
		rt.Log.Error("audit record not written", "code", errcode.CollectorAuditUnwritable.ID(), "action", admin.ActionConfigReload, "error", err)
	}
}

func processActor() state.Actor {
	a := state.Actor{User: "collector"}
	if uid := os.Getuid(); uid >= 0 {
		a.UID = uint32(uid)
	}
	return a
}
