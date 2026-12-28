// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"context"
	crand "crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/bpf"

	"github.com/peker-cloud/aztarn/internal/agent/clocksync"
	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/hepout"
	"github.com/peker-cloud/aztarn/internal/agent/instr"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/pipeline"
	"github.com/peker-cloud/aztarn/internal/agent/privs"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Runtime constants (R-04, R-10, R-18).
const (
	MetricsInterval = 60 * time.Second
	StatusInterval  = 60 * time.Second
	ShutdownFlush   = 2 * time.Second
	blockQueue      = 8
	instrQueue      = 16
)

// Source is a capture source whose kernel filter can be replaced.
type Source interface {
	capture.Source
	SetFilter([]bpf.RawInstruction) error
}

// NewBootID returns a random UUID (version 4), new on every start.
func NewBootID() string {
	var b [16]byte
	_, _ = crand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Reload reads the configuration again after SIGHUP. A restart key that
// changed is logged (AZ-1042) and keeps its running value until restart;
// the memory limit applies at once. It returns the configuration now in
// effect, which Runtime.Reload hands to the pipeline.
func Reload(path string, log *slog.Logger, old *config.Config) (*config.Config, error) {
	c, err := config.Load(path)
	if err != nil {
		return old, err
	}
	if errs := config.Validate(c, nil); len(errs) > 0 {
		return old, errs
	}
	if log != nil && old != nil {
		oldF, newF := config.Fields(old), config.Fields(c)
		for i := range oldF {
			if i < len(newF) && oldF[i].Reload == "restart" && !reflect.DeepEqual(oldF[i].Value.Interface(), newF[i].Value.Interface()) {
				log.Warn(errcode.New(errcode.AgentConfigRestart, oldF[i].Key).Error(), "key", oldF[i].Key)
				newF[i].Value.Set(oldF[i].Value)
			}
		}
	}
	ApplyLimits(c)
	return c, nil
}

func ports(ps []int) []uint16 {
	out := make([]uint16, 0, len(ps))
	for _, p := range ps {
		out = append(out, uint16(p))
	}
	return out
}

func rtpRanges(c *config.Config) []filter.PortRange {
	var out []filter.PortRange
	for _, s := range c.Capture.RTP.PortRanges {
		if r, err := config.ParsePortRange(s); err == nil {
			out = append(out, filter.PortRange{Lo: uint16(r.Lo), Hi: uint16(r.Hi)})
		}
	}
	return out
}

func rules(rs []config.Rule) []filter.Rule {
	var out []filter.Rule
	for _, r := range rs {
		var p netip.Prefix
		if r.CIDR != "" {
			p, _ = netip.ParsePrefix(r.CIDR)
		}
		out = append(out, filter.Rule{Prefix: p, Port: uint16(r.Port), VLAN: uint16(r.VLAN)})
	}
	return out
}

// FilterConfig builds the kernel filter configuration.
func FilterConfig(c *config.Config, link filter.Link, full []filter.Endpoint) *filter.Config {
	return &filter.Config{
		Link: link, SIPPorts: ports(c.Capture.SIP.Ports), WSPorts: ports(c.Capture.SIP.WSPorts),
		RTPRanges: rtpRanges(c), MaxRTPHeader: c.Capture.RTP.MaxHeaderBytes, Fragments: c.Capture.Fragments,
		Include: rules(c.Capture.Include), Exclude: rules(c.Capture.Exclude), FullLength: full, VLANMetadata: true,
	}
}

// PipelineConfig maps agent.yaml to the pipeline.
func PipelineConfig(c *config.Config, agentID, bootID string) pipeline.Config {
	t := c.Dialog.Timeouts
	inProgress := 0
	if c.RTP.InProgress.Enabled {
		inProgress = c.RTP.InProgress.Streams
	}
	return pipeline.Config{
		AgentID: agentID, BootID: bootID, Interfaces: c.Capture.Interfaces,
		SIPPorts: ports(c.Capture.SIP.Ports), WSPorts: ports(c.Capture.SIP.WSPorts), RTPRanges: rtpRanges(c),
		Fragments: c.Capture.Fragments, FragmentTable: c.Capture.FragmentTable,
		MaxMessageBytes: c.SIP.MaxMessageBytes, CustomHeaders: c.SIP.CustomHeaders,
		NonInvite: summary.ParseMode(c.SIP.NonInvite.Mode), SampleEvery: c.SIP.NonInvite.SampleEvery, MaxRows: c.SIP.NonInvite.MaxRows,
		TCPStreams: c.SIP.TCP.MaxStreams, TCPBuffer: int(c.SIP.TCP.MaxBufferBytes),
		SilenceThreshold: c.RTP.SilenceThreshold.D(), FingerprintPackets: c.RTP.FingerprintPackets,
		InProgress: inProgress,
		Timeouts: dialog.Timeouts{
			NoMedia: t.NoMedia.D(), SessionTimerGrace: t.SessionTimerGrace.D(),
			MaxDuration: t.MaxDuration.D(), Unanswered: t.Unanswered.D(),
		},
		Dialogs: c.Limits.Dialogs, Flows: c.Limits.Flows, Candidates: c.Limits.Candidates,
		FullLength: c.Limits.FullLength, FullLengthFP: c.Limits.FullLengthFingerprint,
		BatchInterval: c.Batch.Interval.D(), BatchMaxBytes: int(c.Batch.MaxBytes),
	}
}

// Deps are the platform parts of the runtime.
type Deps struct {
	Log        *slog.Logger
	Registry   *metrics.Registry
	Sources    []Source
	Link       filter.Link
	TLS        transport.Config // Address is filled per attempt
	ReadKernel func() (clocksync.Status, error)
	Now        func() time.Time
	Mono       func() int64
	// Sink stores on-demand captures; nil until 010 provides the disk
	// writer (captures are then enforced and counted, not stored).
	Sink instr.CaptureSink
	// Level is the log level, changed by log.level on SIGHUP.
	Level *slog.LevelVar
}

// Enrollment states reported by the status socket (data-model.md Agent
// identity.enrollment_state).
const (
	StateUnenrolled = "unenrolled"
	StateEnrolled   = "enrolled"
	StateRejected   = "rejected"
)

// Runtime is a running agent.
type Runtime struct {
	cfgp  atomic.Pointer[config.Config] // in effect; replaced on SIGHUP
	ids   [2]string                     // agent ID, boot ID
	deps  Deps
	pipe  *pipeline.Pipeline
	queue *transport.Queue

	mu        sync.Mutex
	kernel    clocksync.Status
	offset    clocksync.Offset
	steps     clocksync.StepDetector
	lastMetr  int64
	connected atomic.Bool

	session  atomic.Pointer[transport.Session]
	failover *transport.Failover
	media    *transport.MediaQueue
	instrCh  chan *agentv1.Instruction
	lost     chan struct{}
	reload   chan *config.Config
	policy   atomic.Pointer[instr.Config]
	state    atomic.Pointer[string]
	status   statusState
	hep      *hepout.Set
}

// NewRuntime builds the pipeline and queue.
func NewRuntime(cfg *config.Config, d Deps, agentID, bootID string) (*Runtime, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Registry == nil {
		d.Registry = metrics.New()
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	q := transport.NewQueue(int(cfg.Queue.MaxBytes))
	p, err := pipeline.New(PipelineConfig(cfg, agentID, bootID), q, d.Registry, d.Now().UnixNano())
	if err != nil {
		return nil, err
	}
	r := &Runtime{
		deps: d, pipe: p, queue: q, ids: [2]string{agentID, bootID},
		media:   transport.NewMediaQueue(int(cfg.Instructions.Live.BufferBytes)),
		instrCh: make(chan *agentv1.Instruction, instrQueue),
		lost:    make(chan struct{}, 1),
		reload:  make(chan *config.Config, 1),
	}
	r.cfgp.Store(cfg)
	r.failover = transport.NewFailover(cfg.Collector.Addresses)
	r.status.started = d.Now()
	pol := instr.FromConfig(cfg)
	r.policy.Store(&pol)
	r.setState(StateEnrolled)
	r.addresses()
	p.NewInstructions(pol, instr.Deps{Sink: d.Sink, Media: r.media, Send: r.send})
	p.Clock = r.clockStatus
	p.Metrics = r.selfMetrics
	r.hep = hepout.NewSet(d.Registry, d.Log)
	p.HEP = r.hep
	d.Registry.Gauge("queue_max_bytes").Set(float64(cfg.Queue.MaxBytes))
	return r, nil
}

// addresses returns those of this node, which the pipeline uses too.
func (r *Runtime) addresses() []netip.Addr {
	l := transport.NodeAddresses()
	r.pipe.Addresses.Store(&l)
	return l
}

// config returns the configuration in effect.
func (r *Runtime) config() *config.Config { return r.cfgp.Load() }

// apply hands a reloaded configuration to every part, on the pipeline
// goroutine between blocks (T094): the pipeline values, the filter when
// its inputs changed, the instruction policy, the queue, the collector
// list, the HEP outputs and the log level.
func (r *Runtime) apply(c *config.Config) {
	old := r.cfgp.Swap(c)
	r.pipe.Reload(PipelineConfig(c, r.ids[0], r.ids[1]))
	rebuilt := !reflect.DeepEqual(FilterConfig(old, r.deps.Link, nil), FilterConfig(c, r.deps.Link, nil))
	if rebuilt {
		r.attachFilter()
	}
	pol := instr.FromConfig(c)
	r.policy.Store(&pol)
	r.pipe.Instructions().SetConfig(pol)
	r.pipe.ResizeQueue(int(c.Queue.MaxBytes))
	r.deps.Registry.Gauge("queue_max_bytes").Set(float64(c.Queue.MaxBytes))
	r.failover.SetAddresses(c.Collector.Addresses)
	r.hep.Apply(c.HEP.Destinations)
	if r.deps.Level != nil {
		r.deps.Level.Set(LogLevel(c.Log.Level))
	}
	r.deps.Log.Info("configuration reloaded", "filter_rebuilt", rebuilt)
}

// LogLevel maps log.level to a slog level (info when unknown).
func LogLevel(s string) slog.Level {
	var l slog.Level
	if l.UnmarshalText([]byte(s)) != nil {
		return slog.LevelInfo
	}
	return l
}

// send queues a frame on the current session; false without one.
func (r *Runtime) send(f *agentv1.Frame) bool {
	s := r.session.Load()
	return s != nil && s.Connected() && s.Send(f)
}

func (r *Runtime) setState(st string) { r.state.Store(&st) }

// EnrollmentState returns enrolled or rejected (AZ-1013 from the
// collector).
func (r *Runtime) EnrollmentState() string { return *r.state.Load() }

// Reload applies a reloaded configuration's instruction policy on the
// pipeline goroutine.
func (r *Runtime) Reload(c *config.Config) {
	select {
	case r.reload <- c:
	default:
		<-r.reload
		r.reload <- c
	}
}

// onInstruction runs on the session goroutine and hands the instruction
// to the pipeline. A full hand-over queue refuses it (AZ-1032).
func (r *Runtime) onInstruction(in *agentv1.Instruction) {
	select {
	case r.instrCh <- in:
	default:
		r.send(&agentv1.Frame{Msg: &agentv1.Frame_InstructionResult{InstructionResult: &agentv1.InstructionResult{
			Id: instrID(in), Status: agentv1.InstructionStatus_INSTRUCTION_STATUS_REFUSED, Code: errcode.AgentInstrTooMany.ID(),
		}}})
	}
}

func instrID(in *agentv1.Instruction) string {
	switch k := in.GetKind().(type) {
	case *agentv1.Instruction_StartCapture:
		return k.StartCapture.GetId()
	case *agentv1.Instruction_StopCapture:
		return k.StopCapture.GetId()
	case *agentv1.Instruction_StartLiveForward:
		return k.StartLiveForward.GetId()
	case *agentv1.Instruction_StopLiveForward:
		return k.StopLiveForward.GetId()
	}
	return ""
}

// Pipeline returns the pipeline, for status and tests.
func (r *Runtime) Pipeline() *pipeline.Pipeline { return r.pipe }

// Queue returns the batch queue.
func (r *Runtime) Queue() *transport.Queue { return r.queue }

func (r *Runtime) clockStatus() *agentv1.ClockStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return clocksync.Proto(r.kernel, r.offset, r.steps.Take())
}

func (r *Runtime) selfMetrics(now int64) *agentv1.AgentMetrics {
	if now-r.lastMetr < int64(MetricsInterval) {
		return nil
	}
	r.lastMetr = now
	out := &agentv1.AgentMetrics{AtNs: now}
	for _, s := range r.deps.Registry.Snapshot() {
		m := &agentv1.Metric{Name: s.Name, Value: s.Value}
		for _, l := range s.Labels {
			m.Labels = append(m.Labels, &agentv1.Label{Name: l.Name, Value: l.Value})
		}
		if s.Kind == metrics.KindCounter {
			out.Counters = append(out.Counters, m)
		} else {
			out.Gauges = append(out.Gauges, m)
		}
	}
	return out
}

type taggedBlock struct {
	b capture.Block
}

// Run starts the readers, the pipeline, the sender and the clock, and
// returns after ctx ends and the final flush (at most ShutdownFlush).
func (r *Runtime) Run(ctx context.Context) error {
	blocks := make(chan taggedBlock, blockQueue)
	readCtx, stopReaders := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, src := range r.deps.Sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.reader(readCtx, src, blocks)
		}()
	}
	sendCtx, stopSender := context.WithCancel(context.Background())
	senderDone := make(chan struct{})
	go func() {
		defer close(senderDone)
		r.sender(sendCtx)
	}()
	go r.clock(readCtx)
	r.hep.Start(context.WithoutCancel(ctx), r.config().HEP.Destinations)
	defer r.hep.Stop()

	r.attachFilter() // the full-length set starts empty
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var pk capture.Packet
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case tb := <-blocks:
			for tb.b.Next(&pk) {
				r.pipe.Packet(&pk)
			}
			tb.b.Release()
		case in := <-r.instrCh:
			r.pipe.Instruction(in)
		case <-r.lost:
			r.pipe.ConnectionLost()
		case c := <-r.reload:
			r.apply(c)
		case <-tick.C:
		}
		now := r.deps.Now()
		r.pipe.Tick(now.UnixNano())
		r.publishUsage(now)
		if r.pipe.FullLength().Due(now) {
			r.attachFilter()
		}
	}
	stopReaders()
	wg.Wait()
	// Release blocks still queued, then the final flush.
	for {
		select {
		case tb := <-blocks:
			tb.b.Release()
			continue
		default:
		}
		break
	}
	r.pipe.Shutdown(r.deps.Now().UnixNano())
	deadline := time.Now().Add(ShutdownFlush)
	for time.Now().Before(deadline) {
		if n, _ := r.queue.Len(); n == 0 || !r.connected.Load() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopSender()
	<-senderDone
	for _, s := range r.deps.Sources {
		s.Close()
	}
	return nil
}

func (r *Runtime) reader(ctx context.Context, src Source, out chan<- taggedBlock) {
	// Kernel ring drops are read here: the ring's statistics belong to
	// this goroutine.
	drops := r.deps.Registry.Counter("kernel_drops_total", src.Name())
	var seen uint64
	var statsAt time.Time
	for ctx.Err() == nil {
		if now := time.Now(); now.Sub(statsAt) >= time.Second {
			statsAt = now
			if k := src.Stats().KernelDrops; k > seen {
				drops.Add(k - seen)
				seen = k
			}
		}
		b, err := src.Wait(ctx)
		if err != nil {
			if ctx.Err() == nil {
				r.deps.Log.Warn("capture", "interface", src.Name(), "error", err)
				time.Sleep(100 * time.Millisecond)
			}
			continue
		}
		if b == nil {
			continue
		}
		select {
		case out <- taggedBlock{b}:
		case <-ctx.Done():
			b.Release()
			return
		}
	}
}

// attachFilter compiles the filter with the current full-length set and
// replaces it on every socket. It runs on the pipeline goroutine.
func (r *Runtime) attachFilter() {
	full := r.pipe.FullLength()
	prog, err := filter.Compile(FilterConfig(r.config(), r.deps.Link, full.Endpoints()))
	if err == nil {
		var raw []bpf.RawInstruction
		if raw, err = filter.Assemble(prog); err == nil {
			for _, s := range r.deps.Sources {
				if e := s.SetFilter(raw); e != nil {
					err = e
				}
			}
		}
	}
	if err != nil {
		r.deps.Log.Error("filter", "error", err)
	}
	full.Attached(r.deps.Now())
}

// sender keeps one session open through the failover list (R-10).
func (r *Runtime) sender(ctx context.Context) {
	reg := r.deps.Registry
	r.failover.Session = func(ctx context.Context, a transport.Attempt) error {
		cfg := r.sessionConfig()
		cfg.Address, cfg.MoveBack = a.Address, a.MoveBack
		cfg.OnConnected = func(v uint32) {
			r.connected.Store(true)
			r.setState(StateEnrolled)
			reg.Gauge("connection_state", "connected").Set(1)
			r.deps.Log.Info("connected", "collector", a.Address, "protocol_version", v)
			a.Connected(v)
		}
		s := transport.NewSession(cfg)
		r.session.Store(s)
		err := s.Run(ctx)
		r.session.Store(nil)
		r.media.Clear()
		if r.connected.Swap(false) {
			reg.Gauge("connection_state", "connected").Set(0)
			reg.Counter("reconnects_total").Inc()
			select {
			case r.lost <- struct{}{}:
			default:
			}
		}
		reg.Counter("batches_sent_total").Add(s.SentBatches.Load())
		switch {
		case ctx.Err() != nil:
		case errcode.Is(err, errcode.AgentCertRevoked):
			// Rejected: idle with backoff, one log line per step; the other
			// addresses share the CA.
			r.setState(StateRejected)
			r.deps.Log.Error(errcode.New(errcode.AgentCertRevoked).Error(), "code", errcode.AgentCertRevoked.ID(), "address", a.Address)
		case errcode.Is(err, errcode.AgentNoCommonVersion):
			r.deps.Log.Error(err.Error(), "code", errcode.AgentNoCommonVersion.ID(), "address", a.Address, "offered", transport.Offered())
		case errors.Is(err, transport.ErrMoveBack):
			r.deps.Log.Info("moving back to the first collector address", "from", a.Address)
		default:
			r.deps.Log.Warn("collector", "address", a.Address, "error", err)
		}
		return err
	}
	r.failover.Probe = func(ctx context.Context, addr string) error {
		return transport.Probe(ctx, r.sessionConfig(), addr)
	}
	r.failover.Run(ctx)
}

// sessionConfig returns the session settings from the current policy.
func (r *Runtime) sessionConfig() transport.Config {
	reg := r.deps.Registry
	cfg := r.deps.TLS
	cfg.Queue = r.queue
	cfg.OffsetInterval = r.config().Clock.OffsetInterval.D()
	if sn := r.config().Collector.ServerName; cfg.TLS != nil && sn != "" && sn != cfg.TLS.ServerName {
		cfg.TLS = cfg.TLS.Clone() // a reloaded server_name applies on the next connection
		cfg.TLS.ServerName = sn
	}
	pol := r.policy.Load()
	cfg.Capture, cfg.Live = pol.Capture.Enabled, pol.Live.Enabled
	cfg.Addresses = r.addresses
	cfg.OnInstruction, cfg.Media = r.onInstruction, r.media
	cfg.OnClock = func(o clocksync.Offset) {
		r.mu.Lock()
		r.offset = o
		r.mu.Unlock()
		reg.Gauge("clock_offset_seconds").Set(float64(o.OffsetNs) / 1e9)
		reg.Gauge("clock_round_trip_seconds").Set(float64(o.RoundTripNs) / 1e9)
	}
	return cfg
}

// Connection returns the connection state: phase, active address and
// protocol version (status socket).
func (r *Runtime) Connection() transport.State { return r.failover.State() }

// clock reads the kernel clock status every 60 s and checks for steps
// every second.
func (r *Runtime) clock(ctx context.Context) {
	read := func() {
		if r.deps.ReadKernel == nil {
			return
		}
		st, err := r.deps.ReadKernel()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.kernel = st
		r.mu.Unlock()
		v := 0.0
		if st.Synchronized {
			v = 1
		}
		r.deps.Registry.Gauge("clock_synchronized").Set(v)
	}
	read()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		wall, mono := time.Now(), r.mono()
		r.mu.Lock()
		st, step := r.steps.Observe(wall.UnixNano(), mono)
		r.mu.Unlock()
		if step {
			r.deps.Registry.Counter("clock_steps_total").Inc()
			r.status.mu.Lock()
			r.status.lastStep = &st
			r.status.mu.Unlock()
		}
		r.sampleSelf(wall)
		if wall.Sub(last) >= StatusInterval {
			last = wall
			read()
		}
	}
}

var monoStart = time.Now()

func (r *Runtime) mono() int64 {
	if r.deps.Mono != nil {
		return r.deps.Mono()
	}
	return int64(time.Since(monoStart)) // the monotonic reading of time.Now
}

// ErrNoCollector means collector.addresses is empty.
var ErrNoCollector = errors.New("agent: collector.addresses is empty")

// KernelAtLeast reports whether a kernel release string such as
// "6.1.0-18-amd64" is at least major.minor (TPACKET_V3 needs 3.2).
func KernelAtLeast(release string, major, minor int) bool {
	return privs.KernelAtLeast(release, major, minor)
}
