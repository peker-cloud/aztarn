// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package collector is `aztarn collector run`: it wires configuration,
// state, observability, the assembly shards and the listeners (spec 002).
package collector

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/audit"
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
	"github.com/peker-cloud/aztarn/internal/collector/noninvite"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/pki"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/ratelog"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
	"github.com/peker-cloud/aztarn/internal/ui/panel"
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
	page    *metrics.Page // of /metrics
	Started time.Time

	// Assembly: clock correction, the live index and hub, and one shard
	// per router inbox.
	Corrector *clockcorr.Corrector
	Index     *live.Index
	Hub       *live.Hub
	Series    *assembly.SeriesBudget
	Coverage  *assembly.Coverage
	Drops     *nodes.DropLog // when each agent lost data
	Shards    []*assembly.Shard

	// Agents: the internal CA, tokens, persisted nodes, the agent
	// listener, the admin socket and its audit file.
	Authority *pki.Authority
	Tokens    *state.Tokens
	APITokens *access.Tokens
	Accounts  *accounts.Store
	SignOn    *signOn // the providers of accounts
	NodeStore *state.NodeStore
	Audit     *admin.FileSink
	// Definitions are the trunks and rules that calls are analyzed with.
	Definitions *definitions.Store
	// Suppressions of rules.
	Suppressions *definitions.Suppressions
	Agents       *agentsrv.Server
	Admin        *admin.Server

	// API is the REST API, which Serve opens unless api.enabled is false,
	// and AccessLog its record.
	API       *api.Server
	AccessLog *accesslog.Log
	// Forwarder copies both records to syslog, and Verifier checks them.
	Forwarder *audit.Forwarder
	Verifier  *audit.Verifier
	Sessions  *session.Store // nil without the web interface
	Panels    *panel.Boards  // with Sessions
	// Preferences of each person, with Sessions.
	Preferences *session.Preferences
	// Deep has the deep searches: nil without the API or without a database.
	Deep *deep.Manager

	// HEP receives HEP v2 and v3 from the configured sources.
	HEP *hepsrv.Server

	// Storage: closed calls and late additions go through the closer,
	// per-minute aggregates through the aggregator, both into the write
	// queue in front of the sink: the database, which Serve opens, or with
	// storage.backend memory the bounded Sink (nil otherwise). Tests may
	// replace it with Queue.SetSink.
	Sink        *writeq.MemSink
	store       database
	schema      int                // applied version of the stored schema
	maintenance *maintain.Service  // nil with storage.backend memory
	disk        *storage.DiskGuard // likewise
	// volume measures the volume of a path; tests replace it.
	volume       func(path string) (storage.Volume, error)
	transactions []*noninvite.Tracker // one per shard
	Queue        *writeq.Queue
	Closer       *closer.Closer
	Names        *assembly.Names
	Aggregates   *aggregate.Aggregator
	Quality      *quality.Collector
	correlator   *correlator
	alerting     *alerting
	Alerts       *alerts.Engine
	Destinations *notify.Hub // of the alerts
	lateLimits   *closer.LateLimits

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
	rt := &Runtime{Clock: clk, Metrics: metrics.New(), Nodes: nodes.New(), path: path, level: new(slog.LevelVar), started: make(chan struct{}), volume: storage.FreeSpace}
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
	rt.watchAudit()
	rt.Tokens = state.NewTokens(st, clk.Now)
	if rt.APITokens, err = access.OpenTokens(st, func() int { return rt.Config().API.MaxTokens }, clk, rt.Metrics); err != nil {
		return nil, errcode.Wrap(errcode.CollectorStateDir, err, cfg.State.Dir)
	}
	rt.loadNodes()
	rt.loadAccounts(st)
	if rt.SignOn, err = rt.newSignOn(cfg); err != nil {
		return nil, err
	}
	rt.APITokens.Owners(rt.Accounts.Owner)
	rt.loadDefinitions(st)
	rt.Router = ingest.NewRouter(ingest.LocalOwner{N: cfg.Assembly.Shards}, cfg.Assembly.Shards, cfg.Assembly.Inbox, FlowCap(cfg))
	rt.Corrector = clockcorr.New(ClockConfig(cfg), rt.Events.Add, rt.Metrics)
	var sink writeq.CallSink = closedStore{}
	switch cfg.Storage.Backend {
	case config.BackendPostgres, config.BackendSQLite:
	case config.BackendMemory:
		rt.Sink = writeq.NewMemSink(MemSinkRecords)
		sink = rt.Sink
	default:
		// Never accept calls for a backend and then keep them in memory.
		return nil, errcode.New(errcode.StorageUnreachable, "storage.backend "+cfg.Storage.Backend+" is not known")
	}
	rt.Queue = writeq.New(sink, writeq.Options{MaxBytes: int64(cfg.WriteQ.MaxBytes), Batch: cfg.WriteQ.Batch, Clock: clk, Metrics: rt.Metrics, Events: rt.Events.Add})
	looks, names := rt.newAnalysis(), assembly.NewNames(rt.Definitions.Current)
	rt.Names = names
	if rt.Closer, err = closer.New(rt.Queue.Push, looks, rt.Metrics); err != nil {
		return nil, err
	}
	rt.Closer.SetDayRule(DayRule(cfg))
	rt.correlator = rt.newCorrelator()
	rt.Closer.SetOutcomes(rt.correlator.Outcomes)
	rt.Aggregates = aggregate.New(rt.Queue.Push, cfg.Limits.AggregateKeys, clk, rt.Metrics)
	rt.Quality = rt.newQuality(cfg.Limits.QualityKeys)
	rt.lateLimits = closer.NewLateLimits(cfg.Assembly.LateWindow.D(), cfg.Limits.LateIndex, cfg.Assembly.Shards)
	rt.Index = live.NewIndex(cfg.Assembly.Shards)
	rt.Hub = live.NewHub(cfg.Live.MaxSubscribers, cfg.Live.Ring, rt.Index, rt.Metrics, clk.Now)
	rt.Hub.SetLegs(rt.correlator.engine)
	rt.Series = assembly.NewSeriesBudget(int64(cfg.Analysis.SeriesMaxBytes), rt.Metrics)
	rt.Coverage = assembly.NewCoverage(assembly.CoverageEntries, rt.Metrics)
	rt.Drops = nodes.NewDropLog(rt.Metrics)
	quota := noninvite.NewQuota(func() int { return rt.Config().Storage.NonInviteTx.MaxPerDay }, clk)
	for i := range cfg.Assembly.Shards {
		tx := noninvite.New(func() bool { return rt.Config().NonInvite.StoreFull }, quota, rt.transaction, clk, rt.Metrics)
		rt.transactions = append(rt.transactions, tx)
		rt.Shards = append(rt.Shards, assembly.NewShard(i, AssemblyConfig(cfg), assembly.Deps{
			Clock: clk, Corrector: rt.Corrector, Flows: rt.Router.Flows(), Index: rt.Index, Hub: rt.Hub, Metrics: rt.Metrics,
			Late: rt.Closer.NewLate(rt.lateLimits, rt.Metrics), Closed: rt.closed,
			NonInvite: func(it ingest.Item) { rt.Aggregates.Item(it); tx.Item(it) },
			Evicted:   rt.Aggregates.Call, Dropped: rt.Aggregates.Dropped, Events: rt.Events.Add,
			Correlator: rt.correlator,
			Series:     rt.Series, Coverage: rt.Coverage, Drops: rt.Drops.Between, Heard: rt.Drops.Heard, Looks: looks, Names: names,
			Moved: func(before, after *assembly.Presence) {
				rt.Quality.Moved((*quality.Presence)(before), (*quality.Presence)(after))
			},
		}))
	}
	rt.Shard = assemblyShard
	rt.Agents = agentsrv.New(agentsrv.Deps{
		Authority: rt.Authority, Tokens: rt.Tokens, Store: rt.NodeStore, Nodes: rt.Nodes, Drops: rt.Drops, Corrector: rt.Corrector,
		Router: rt.Router, Metrics: rt.Metrics, Log: rt.Log, Clock: clk, Events: rt.Events.Add, NonInvite: rt.Aggregates.Item,
		Addresses: func(node string, a []netip.Addr) { rt.correlator.engine.SetNode(node, a) },
	}, cfg.Agents.MaxConnections)
	if rt.HEP, err = hepsrv.New(hepsrv.Deps{Router: rt.Router, Nodes: rt.Nodes, Metrics: rt.Metrics, Log: rt.Log, Clock: clk}, cfg.HEP.Sources, cfg.HEP.Queue); err != nil {
		return nil, err
	}
	rt.Admin = admin.New(admin.Deps{
		Status: func() any { return rt.StatusView() }, Diag: func() any { return rt.DiagView() },
		Tokens: rt.Tokens, APITokens: rt.APITokens, Accounts: rt.Accounts, Definitions: rt.Definitions, Store: rt.NodeStore, Nodes: rt.Nodes, Disconnect: rt.Agents.Disconnect, Pin: rt.Authority.Pin,
		Alerts: func() admin.AlertsReply { return rt.alerting.list() },
		TestDestination: func(ctx context.Context, name string, record func() error) (notify.Tested, error) {
			return rt.alerting.hub.Test(ctx, name, record)
		},
		Recompute: rt.recompute, TokenDefaults: rt.tokenDefaults, Audit: rt.Audit, Clock: clk, Log: rt.Log,
	})
	if rt.alerting, err = rt.newAlerting(); err != nil {
		return nil, err
	}
	rt.page = rt.countCalls()
	rt.Alerts, rt.Destinations = rt.alerting.engine, rt.alerting.hub
	return rt, nil
}

// MemSinkRecords bounds the in-memory sink of storage.backend memory.
const MemSinkRecords = 10000

// closed queues a closed call's record and counts its outcome.
func (rt *Runtime) closed(c *assembly.Call) {
	rt.Quality.Call(rt.Closer.Closed(c))
	rt.Aggregates.Call(c)
}

// transaction queues the record of an ended non-INVITE transaction.
func (rt *Runtime) transaction(t *noninvite.Transaction) {
	rt.Closer.Transaction(t, rt.Clock.Now(), rt.Corrector.Correct)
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

// loadAccounts reads the people and their roles. Without them the collector
// works, and nobody signs in with an account until somebody looks.
func (rt *Runtime) loadAccounts(st state.State) {
	rt.Accounts = accounts.Open(accounts.Options{
		State: st, Config: func() config.SignIn { return rt.Config().SignIn }, Clock: rt.Clock, Metrics: rt.Metrics,
		MaxUnchecked: func() time.Duration { return rt.Config().SSO.TokenMaxUnchecked.D() },
		FirstAdmin: func(u accounts.User) error {
			return rt.Audit.Write(admin.Record{
				At: rt.Clock.Now(), Actor: state.Actor{Kind: state.ActorUser, ID: u.ID, User: u.Name}, Action: admin.ActionSignInTokens, Target: string(accounts.Monitoring), Result: admin.ResultOK,
				Changes: []string{"sign_in.tokens: " + string(accounts.UntilFirstAdmin) + " -> " + string(accounts.Monitoring)},
			})
		},
	})
	if err := rt.Accounts.Unreadable(); err != nil {
		rt.Events.Add(observe.Event{Type: observe.EventAccountsUnreadable, Subject: state.FileAccounts, Value: 1, Unit: "items", Detail: err.Error()})
	}
}

// loadDefinitions reads the trunks and rules. A collector works without them:
// a file that cannot be read is reported and left as it is.
func (rt *Runtime) loadDefinitions(st state.State) {
	rt.Definitions = definitions.Open(st, rt.Clock)
	rt.Definitions.Watch(func(s *definitions.Set) {
		rt.Metrics.Gauge("collector_definitions_version").Set(float64(s.Document().Version))
	})
	if err := rt.Definitions.Unreadable(); err != nil {
		rt.Events.Add(observe.Event{Type: observe.EventDefinitionsDefaulted, Subject: state.FileDefinitions, Value: 1, Unit: "items", Detail: err.Error()})
	}
	rt.Suppressions = definitions.OpenSuppressions(st, rt.Clock)
	if err := rt.Suppressions.Unreadable(); err != nil {
		rt.Events.Add(observe.Event{Type: observe.EventDefinitionsDefaulted, Subject: state.FileSuppressions, Value: 1, Unit: "items", Detail: err.Error()})
	}
}

// ClockConfig is the clock correction part of the configuration.
func ClockConfig(cfg *config.Config) clockcorr.Config {
	return clockcorr.Config{OffsetThreshold: cfg.Clock.OffsetThreshold.D(), StepThreshold: cfg.Clock.StepThreshold.D(), MinConfidence: cfg.Clock.MinConfidence}
}

// DayRule returns when a storage day is complete.
func DayRule(cfg *config.Config) storage.DayRule { return maintain.DayRule(cfg) }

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
	}, SeriesStep: cfg.Analysis.SeriesStep.D()}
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
	// The storage opens before any port: a collector that cannot store
	// accepts nothing. It closes last.
	closeStorage, err := rt.openStorage(ctx)
	if err != nil {
		return err
	}
	defer closeStorage()
	if err := rt.Agents.Listen(cfg.Agents.Listen); err != nil {
		return err
	}
	if err := rt.listenHEP(cfg); err != nil {
		return err
	}
	rt.Observe = observe.NewServer(rt.Metrics, rt.failing)
	rt.Observe.Log = rt.Log
	rt.Observe.SetPage(rt.page)
	rt.setNames(cfg)
	closeAPI, err := rt.openAPI(cfg)
	if err != nil {
		return err
	}
	defer closeAPI()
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
	var flush sync.WaitGroup
	writerDone := make(chan struct{})
	go func() { defer close(writerDone); rt.Queue.Run(writeCtx) }()
	aggCtx, stopAggregates := context.WithCancel(context.Background())
	defer stopAggregates()
	flush.Go(func() { rt.Aggregates.Run(aggCtx) })
	rt.Quality.Begin()
	flush.Go(func() { rt.runQuality(ctx, aggCtx) })

	correlated := make(chan struct{})
	go func() { defer close(correlated); rt.correlator.run(ctx) }()

	var shards sync.WaitGroup
	for i := range rt.Router.Shards() {
		shards.Go(func() { rt.Shard(ctx, rt, i) })
	}
	go rt.gauges(ctx)
	var tokens sync.WaitGroup
	defer tokens.Wait()
	tokens.Go(func() { rt.APITokens.Run(ctx) })
	tokens.Go(func() { rt.Accounts.Run(ctx) })
	tokens.Go(func() { rt.SignOn.run(ctx) })
	tokens.Go(func() { rt.Forwarder.Run(ctx) })
	tokens.Go(func() { rt.Verifier.Run(ctx) })
	tokens.Go(func() { rt.alerting.run(ctx) })
	// Deep searches stop with ctx; closing the storage waits for them.
	var searches sync.WaitGroup
	defer searches.Wait()
	if rt.Deep != nil {
		searches.Go(func() { rt.Deep.Run(ctx) })
	}
	// Maintenance stops with ctx; closing the storage waits for it.
	var maintenance sync.WaitGroup
	defer maintenance.Wait()
	if rt.maintenance != nil {
		maintenance.Go(func() { rt.maintenance.Loop(ctx) })
		maintenance.Go(func() { rt.disk.Loop(ctx) })
	}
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

	apiDone := rt.serveAPI(ctx)

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	hepUDP, hepTCP, hepTLS := rt.HEP.Addrs()
	rt.Log.Info("collector started", "agents", rt.Agents.Addr().String(), "observe", rt.Observe.Addr().String(),
		"hep_udp", addrString(hepUDP), "hep_tcp", addrString(hepTCP), "hep_tls", addrString(hepTLS), "api", rt.apiAddr(), "shards", rt.Router.Shards(), "state_dir", cfg.State.Dir)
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
			// Nobody asks for calls that are about to be closed.
			rt.stopAPI(shutdown, apiDone)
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
			// The links of the calls that just closed follow them.
			rt.correlator.queue.Close()
			<-correlated
			for _, tx := range rt.transactions {
				tx.Flush()
			}
			stopAggregates()
			flush.Wait()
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
	minute := rt.Clock.NewTicker(time.Minute)
	defer minute.Stop()
	rt.auditSizes()
	for {
		select {
		case <-ctx.Done():
			return
		case <-minute.C():
			rt.auditSizes()
		case now := <-cleanup.C():
			if err := rt.Audit.Clean(now.UTC()); err != nil {
				rt.Log.Error("old audit records were not deleted", "error", err)
			}
			if n, err := rt.Tokens.Cleanup(); err != nil {
				rt.Log.Error("enrollment token cleanup", "error", err)
			} else if n > 0 {
				rt.Log.Info("enrollment tokens removed after retention", "count", n)
			}
		case now := <-t.C():
			for i := range rt.Router.Shards() {
				rt.Metrics.Gauge("collector_shard_inbox_items", strconv.Itoa(i)).Set(float64(rt.Router.InboxLen(i)))
			}
			for _, tx := range rt.transactions {
				tx.Expire(now)
			}
			rt.Nodes.Sweep(now)
			rt.hepClocks()
			rt.correlator.gauges()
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
