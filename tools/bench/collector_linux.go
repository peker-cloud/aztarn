// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// The collector benchmarks (spec 002 SC-001, SC-004, SC-007).
//
// collector-sustain runs the collector with an in-memory sink behind a
// simulated write latency and feeds it from synthetic agents that enroll
// and speak the agent protocol: rates.collector_concurrent_calls calls
// held at rates.collector_new_cps new calls per second, each seen by two
// nodes, with a snapshot of both media flows every second. It needs root
// for the admin socket and a loopback of its own (`unshare -rn`).
//
// collector-idle runs `aztarn collector run` without input.
//
// AZTARN_BENCH_COLLECTOR_WINDOW_S shortens the measured window (default
// rates.duration_s), AZTARN_BENCH_COLLECTOR_LOG keeps the collector's
// log. BENCH_SINK=postgres stores the calls in PostgreSQL (spec 003 SC-004)
// instead: the server of the storage tests, or AZTARN_TEST_PG_DSN. A network
// namespace of its own reaches it only through a Unix socket.
func init() {
	if path := os.Getenv(benchCollectorConfig); path != "" {
		os.Exit(collectorChild(path, os.Getenv(benchCollectorResult)))
	}
	budgets := []string{"collector.sustain_drops", "live.latency", "analysis.live_share"}
	if os.Getenv("BENCH_SINK") == "postgres" {
		budgets = append(budgets, "storage.queue_fill", "storage.write_rate")
	}
	RegisterSystem(SystemBench{Name: "collector-sustain", Budgets: budgets, Run: func(ctx context.Context, env *SystemEnv) ([]Measurement, error) { return sustain(ctx, env, nil) }})
	RegisterSystem(SystemBench{Name: "collector-idle", Budgets: []string{"collector.idle_rss"}, Run: runIdle})
}

const (
	// The environment that turns this program into the benchmarked
	// collector: its configuration file and where it writes liveResult.
	benchCollectorConfig = "AZTARN_BENCH_COLLECTOR_CONFIG"
	benchCollectorResult = "AZTARN_BENCH_COLLECTOR_RESULT"

	benchAgents   = 10
	benchRamp     = 20 * time.Second
	benchSettle   = 5 * time.Second
	benchIdle     = 60 * time.Second
	benchSinkWait = 20 * time.Millisecond // simulated latency of one batch write
	flowsPerBatch = 1000                  // about the agent's batch.max_bytes
)

// liveResult is what the subscriber inside the collector process saw
// between SIGUSR1 and SIGUSR2.
type liveResult struct {
	Events int     `json:"events"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	P99    float64 `json:"p99_ms"`
	Gaps   uint64  `json:"gaps"`  // events the subscriber lost
	Clock  string  `json:"clock"` // the steps of the clock, if any
}

// collectorChild is the benchmarked collector process.
func collectorChild(path, result string) int {
	fail := func(err error) int { fmt.Fprintln(os.Stderr, "bench collector:", err); return 1 }
	cfg, err := config.Load(path)
	if err != nil {
		return fail(err)
	}
	if errs := config.Check(cfg, config.HostEnv(), 0); len(errs) > 0 {
		return fail(errs)
	}
	rt, err := collector.New(cfg, path, os.Stderr, clock.Real())
	if err != nil {
		return fail(err)
	}
	if cfg.Storage.Backend == config.BackendMemory {
		rt.Queue.SetSink(&writeq.SlowSink{Sink: writeq.NewMemSink(collector.MemSinkRecords), Latency: benchSinkWait})
	}
	sub, err := rt.Hub.Subscribe(nil, access.Everything())
	if err != nil {
		return fail(err)
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		h, raw, gaps, on := new(delayHist), new(delayHist), uint64(0), false
		steps := newClockSteps()
		go steps.run(context.Background())
		minute, tick := new(delayHist), time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-tick.C: // to the collector's log: when a delay happened
				if on && minute.N > 0 {
					fmt.Fprintf(os.Stderr, "bench: %s live delay of the last minute: p50 %.0f, p99 %.0f, highest %.0f ms, %d events\n", time.Now().UTC().Format(time.TimeOnly), minute.percentile(50), minute.percentile(99), minute.percentile(100), minute.N)
				}
				*minute = delayHist{}
			case s := <-sig:
				if s == syscall.SIGUSR1 {
					on = true
					continue
				}
				on = false
				b, _ := json.Marshal(liveResult{Events: h.N, P50: h.percentile(50), P95: h.percentile(95), P99: h.percentile(99), Gaps: gaps, Clock: steps.note(raw)})
				if err := os.WriteFile(result+".tmp", b, 0o600); err == nil {
					os.Rename(result+".tmp", result)
				}
			case ev, ok := <-sub.C:
				switch {
				case !ok:
					return
				case !on:
				case ev.Type == live.Gap:
					gaps += ev.Lost
				case ev.CaptureNS > 0:
					at := time.Unix(0, ev.CaptureNS)
					d := steps.since(at)
					h.add(d)
					raw.add(time.Since(at))
					minute.add(d)
				}
			}
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := rt.Serve(ctx); err != nil {
		return fail(err)
	}
	return 0
}

// limited wraps argv in the collector limits: a systemd scope when a user
// manager answers, otherwise pinned to that many CPUs, with the memory
// limit checked against the peak after the run.
func limited(l CollectorLimits, argv []string) ([]string, error) {
	if probe := CgroupCommand(l, []string{"true"}, exec.LookPath); probe != nil && exec.Command(probe[0], probe[1:]...).Run() == nil {
		fmt.Fprintf(os.Stderr, "bench: collector in a systemd scope of %d CPUs and %d GB\n", l.CPUs, l.MemoryGB)
		return CgroupCommand(l, argv, exec.LookPath), nil
	}
	if _, err := exec.LookPath("taskset"); err != nil {
		return nil, fmt.Errorf("no systemd user manager and no taskset: run in a container with %v", ContainerFlags(l))
	}
	fmt.Fprintf(os.Stderr, "bench: collector pinned to %d CPUs; its peak memory is checked against %d GB\n", l.CPUs, l.MemoryGB)
	return append([]string{"taskset", "-c", "0-" + strconv.Itoa(l.CPUs-1)}, argv...), nil
}

// benchCollector is a collector process under the limits.
type benchCollector struct {
	cmd                   *exec.Cmd
	dir                   string
	agents, observe, sock string
	api                   string
	limits                CollectorLimits
	exited                chan struct{}
}

func freePort() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}

// startCollector writes a configuration, starts argv(config path) and
// waits for /readyz.
func startCollector(ctx context.Context, env *SystemEnv, dir string, argv func(cfg string) []string, storageYAML string, vars ...string) (*benchCollector, error) {
	c := &benchCollector{dir: dir, sock: filepath.Join(dir, "admin.sock"), limits: env.Profile.CollectorLimits, exited: make(chan struct{})}
	var err error
	if c.agents, err = freePort(); err != nil {
		return nil, err
	}
	if c.observe, err = freePort(); err != nil {
		return nil, err
	}
	if c.api, err = freePort(); err != nil {
		return nil, err
	}
	stateDir := filepath.Join(dir, "state")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		return nil, err
	}
	if n := env.Profile.Rates.Trunks; n > 0 {
		if err := defineTrunks(stateDir, n, env.Profile.Rates.Tenants, env.Profile.Rates.AlertRules); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, "collector.yaml")
	y := fmt.Sprintf("storage: %s\nagents: {listen: %q, server_names: [collector.example.com]}\nstate: {dir: %q}\nobserve: {listen: %q}\napi: {listen: %q}\nadmin: {socket: %q}\n",
		storageYAML, c.agents, stateDir, c.observe, c.api, c.sock)
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		return nil, err
	}
	args, err := limited(c.limits, argv(path))
	if err != nil {
		return nil, err
	}
	c.cmd = exec.Command(args[0], args[1:]...)
	c.cmd.Env = append(append(os.Environ(), benchCollectorConfig+"="), vars...)
	if p := os.Getenv("AZTARN_BENCH_COLLECTOR_LOG"); p != "" {
		f, err := os.Create(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		c.cmd.Stderr = f
	}
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	go func() { c.cmd.Wait(); close(c.exited) }()
	ready := func() bool {
		resp, err := http.Get("http://" + c.observe + "/readyz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
	for end := time.Now().Add(15 * time.Second); !ready(); {
		if err := c.wait(ctx, 100*time.Millisecond); err != nil || time.Now().After(end) {
			c.stop()
			return nil, fmt.Errorf("collector not ready (AZTARN_BENCH_COLLECTOR_LOG keeps its log): %v", err)
		}
	}
	return c, nil
}

// defineTrunks writes the trunks of the called side, their tenants and the alert
// rules, before the start.
func defineTrunks(dir string, n, tenants, rules int) error {
	files, err := state.Open(dir)
	if err != nil {
		return err
	}
	s := definitions.Open(files, clock.Real())
	d := s.Current().Document().Clone()
	d.Trunks = benchTrunks(n)
	if tenants > 0 {
		d.Tenants = benchTenants(d.Trunks, tenants)
	}
	d.Alerts.Rules = benchRules(rules)
	_, err = s.Change(d.Version, "bench", d, func(_, _ *definitions.Document) error { return nil })
	return err
}

// wait sleeps; it fails when ctx ends or the collector exits.
func (c *benchCollector) wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.exited:
		return fmt.Errorf("the collector exited: %v", c.cmd.ProcessState)
	case <-t.C:
		return nil
	}
}

func (c *benchCollector) stop() {
	c.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.exited:
	case <-time.After(40 * time.Second):
		c.cmd.Process.Kill()
		<-c.exited
	}
}

func (c *benchCollector) metrics() (samples, error) {
	resp, err := http.Get("http://" + c.observe + "/metrics")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return parseMetrics(resp.Body)
}

// checkMemory fails when the peak resident memory exceeded the limit.
func (c *benchCollector) checkMemory() (uint64, error) {
	st, err := ProcOf(c.cmd.Process.Pid).Status()
	if err != nil {
		return 0, err
	}
	peak, err := ParseVmHWM(st)
	if err == nil && peak > uint64(c.limits.MemoryGB)<<30 {
		err = fmt.Errorf("the collector used %d MiB, above its limit of %d GB", peak>>20, c.limits.MemoryGB)
	}
	return peak, err
}

func runIdle(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	dir, err := os.MkdirTemp("", "aztarn-bench-collector")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	exec.Command("ip", "link", "set", "lo", "up").Run() // a new network namespace has it down
	bin := os.Getenv("AZTARN_BENCH_BINARY")
	if bin == "" {
		bin = filepath.Join(dir, "aztarn")
		cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/aztarn")
		cmd.Dir, cmd.Env = env.Root, append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("build: %v: %s", err, out)
		}
	}
	c, err := startCollector(ctx, env, dir, func(cfg string) []string { return []string{bin, "collector", "run", "--config", cfg} }, "{backend: memory}")
	if err != nil {
		return nil, err
	}
	defer c.stop()
	if err := c.wait(ctx, benchIdle); err != nil {
		return nil, err
	}
	m, err := c.metrics()
	if err != nil {
		return nil, err
	}
	rss := m.sum("collector_process_resident_bytes")
	if rss <= 0 {
		return nil, fmt.Errorf("no collector_process_resident_bytes")
	}
	return []Measurement{{BudgetID: "collector.idle_rss", Values: []float64{rss / (1 << 20)}}}, nil
}

// benchMsg is one SIP message of the load, captured by its call's nodes.
type benchMsg struct {
	at       time.Time
	src, dst *agentv1.Endpoint
	raw      []byte
}

// benchCall is one call: its media exists between up and down.
type benchCall struct {
	id       []byte
	msgs     []benchMsg
	up, down time.Time
	a, b     *agentv1.Endpoint // media
	oneWay   bool              // only from a to b
	heard    [2][]uint64       // the first payloads of each direction, equal in both legs
}

// audioOf is where a message says that its sender receives audio.
func audioOf(msg []byte) *agentv1.Endpoint {
	addr, err := netip.ParseAddr(sipHeader(msg, "c=IN IP4 "))
	port, _, _ := strings.Cut(sipHeader(msg, "m=audio "), " ")
	n, _ := strconv.Atoi(port)
	if err != nil || n == 0 {
		return nil
	}
	return &agentv1.Endpoint{Ip: addr.AsSlice(), Port: uint32(n)}
}

// leg gives a call the audio of its pair, that the PBX between both receives
// and sends on.
func (c *benchCall) leg(pair int) {
	for d := range c.heard {
		for i := range 20 {
			c.heard[d] = append(c.heard[d], uint64(pair<<8|d<<7|i)*0x9E3779B97F4A7C15+1)
		}
	}
}

// benchLoad generates the calls of the run and their messages. A share of
// them, oneWay, has media in one direction. With legs 2, every two of them are
// one call through a PBX, and half of these keep an identifier.
func benchLoad(calls int, hold time.Duration, shape loadShape, cps, oneWay float64, legs int) ([]*benchCall, error) {
	prof := &synth.Profile{
		Seed: 1, CallMix: synth.CallMix{AnswerRatio: 1}, Duration: synth.Duration{Mu: math.Log(hold.Seconds()), CapS: hold.Seconds()},
		Codecs: []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}}, Topology: synth.Topology{Nodes: 1, B2BUALegs: max(legs, 1), Identifier: "X-CID", RelayMedia: legs == 2},
		Quality: synth.Quality{NoMedia: 1}, // media reaches the collector as snapshots
	}
	origin := synth.Epoch
	if legs == 2 {
		calls, cps = calls/2, cps/2
	} else {
		prof.Topology.Identifier = ""
	}
	frames, _ := synth.Generate(prof, synth.Options{Calls: calls, CPS: cps, Start: origin})
	byID, pairs := map[string]*benchCall{}, map[string]int{}
	var out []*benchCall
	for _, f := range frames {
		p, err := netpkt.Decode(netpkt.LinkEthernet, f.Data)
		if err != nil {
			return nil, err
		}
		id := sipHeader(p.Payload, "Call-ID: ")
		c := byID[id]
		if c == nil {
			n := len(out)
			c = &benchCall{
				id: []byte(id), oneWay: int(float64(n+1)*oneWay) > int(float64(n)*oneWay),
				a: &agentv1.Endpoint{Ip: []byte{192, 0, 2, byte(1 + n%250)}, Port: uint32(10000 + 2*(n/250%20000))},
				b: &agentv1.Endpoint{Ip: []byte{198, 51, 100, byte(1 + n%250)}, Port: uint32(10000 + 2*(n/250%20000))},
			}
			if v := sipHeader(p.Payload, "X-CID: "); v != "" {
				pair, second := pairs[v]
				if !second {
					pair = len(pairs)
					pairs[v] = pair
				}
				c.leg(pair)
			}
			byID[id] = c
			out = append(out, c)
		}
		if v := sipHeader(p.Payload, "X-CID: "); v != "" && pairs[v]%2 == 1 {
			p.Payload = bytes.Replace(p.Payload, []byte("X-CID: "), []byte("X-Bench: "), 1) // the media alone joins these
		}
		if e := audioOf(p.Payload); legs == 2 && e != nil {
			if sipHeader(p.Payload, "INVITE ") != "" {
				c.a = e
			} else {
				c.b = e
			}
		}
		at := shape.at(f.Time.Sub(origin))
		switch sipHeader(p.Payload, "CSeq: ") {
		case "1 ACK":
			c.up = at
		case "2 BYE":
			if c.down.IsZero() {
				c.down = at
			}
		}
		src, _ := p.IP.Src.MarshalBinary()
		dst, _ := p.IP.Dst.MarshalBinary()
		c.msgs = append(c.msgs, benchMsg{
			at: at, raw: p.Payload,
			src: &agentv1.Endpoint{Ip: src, Port: uint32(p.UDP.SrcPort)}, dst: &agentv1.Endpoint{Ip: dst, Port: uint32(p.UDP.DstPort)},
		})
	}
	return out, nil
}

func sipHeader(msg []byte, name string) string {
	s := string(msg)
	i := indexLine(s, name)
	if i < 0 {
		return ""
	}
	s = s[i+len(name):]
	for j := range len(s) {
		if s[j] == '\r' {
			return s[:j]
		}
	}
	return s
}

func indexLine(s, name string) int {
	for i := 0; i+len(name) <= len(s); i++ {
		if s[i:i+len(name)] == name && (i == 0 || s[i-1] == '\n') {
			return i
		}
	}
	return -1
}

// benchAgent is a synthetic agent: it batches what its node captured once
// a second and sends it with the real agent's session and queue.
type benchAgent struct {
	node, boot string
	views      [2]benchView
	queue      *transport.Queue
	seq        uint64
	enc        *zstd.Encoder
	dropped    atomic.Uint64
}

// benchView are the calls an agent sees as their first or second node.
type benchView struct {
	calls  []*benchCall  // by first message
	offset time.Duration // capture time after the first node's
	next   []int         // next message of each call
	first  int           // calls before it are finished
}

// tick sends what was captured between the last tick and now.
func (a *benchAgent) tick(now time.Time) error {
	b := &agentv1.Batch{}
	flush := func() error {
		if len(b.SipMessages)+len(b.FlowSnapshots) == 0 {
			return nil
		}
		a.seq++
		b.AgentId, b.BootId, b.Seq = a.node, a.boot, a.seq
		b.WindowStartNs, b.WindowEndNs = now.Add(-time.Second).UnixNano(), now.UnixNano()
		raw, err := proto.Marshal(b)
		if err != nil {
			return err
		}
		env, err := proto.Marshal(&agentv1.BatchEnvelope{Seq: a.seq, Codec: agentv1.Codec_CODEC_ZSTD, UncompressedSize: uint32(len(raw)), Data: a.enc.EncodeAll(raw, nil)})
		if err != nil {
			return err
		}
		_, n := a.queue.Push(&transport.Entry{Seq: a.seq, Encoded: env, At: now.UnixNano()})
		a.dropped.Add(uint64(n))
		b = &agentv1.Batch{}
		return nil
	}
	for n := range a.views {
		v := &a.views[n]
		for i := v.first; i < len(v.calls); i++ {
			c := v.calls[i]
			if c.msgs[0].at.Add(v.offset).After(now) {
				break
			}
			for v.next[i] < len(c.msgs) {
				m := &c.msgs[v.next[i]]
				at := m.at.Add(v.offset)
				if at.After(now) {
					break
				}
				b.SipMessages = append(b.SipMessages, &agentv1.SipMessage{
					Raw: m.raw, TsNs: at.UnixNano(), Src: m.src, Dst: m.dst, Transport: agentv1.Transport_TRANSPORT_UDP, CallId: c.id,
				})
				v.next[i]++
			}
			if i == v.first && v.next[i] == len(c.msgs) {
				v.first++
			}
			if !c.up.IsZero() && now.After(c.up) && now.Before(c.down) {
				packets := uint64(now.Sub(c.up)/(20*time.Millisecond)) + 1
				for d, k := range [2]*agentv1.FlowKey{{Src: c.a, Dst: c.b}, {Src: c.b, Dst: c.a}} {
					if d == 1 && c.oneWay {
						continue
					}
					b.FlowSnapshots = append(b.FlowSnapshots, &agentv1.FlowSnapshot{
						Key: k, CallId: c.id, Stats: &agentv1.RtpStats{
							Packets: packets, Bytes: packets * 172, FirstAtNs: c.up.UnixNano(), LastAtNs: now.UnixNano(), Ssrc: uint32(2*i + d + 1),
							ExtHighestSeq: packets, BaseSeq: 1, Expected: packets, Received: packets, ClockRate: 8000,
						},
					})
					if c.heard[d] != nil && now.Sub(c.up) <= time.Second {
						b.Fingerprints = append(b.Fingerprints, &agentv1.Fingerprint{Key: k, FirstSeq: 1, Hashes: c.heard[d], Complete: true, FirstNs: c.up.Add(v.offset).UnixNano()})
					}
				}
			}
			if len(b.FlowSnapshots) >= flowsPerBatch {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	return flush()
}

// run ticks until ctx ends and keeps a session open.
func (a *benchAgent) run(ctx context.Context, cfg transport.Config, start time.Time, sessions *atomic.Int64) error {
	go func() {
		for ctx.Err() == nil {
			sessions.Add(1)
			if err := transport.NewSession(cfg).Run(ctx); ctx.Err() == nil {
				fmt.Fprintf(os.Stderr, "bench: %s reconnects: %v\n", a.node, err)
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
			}
		}
	}()
	for next := start; ; next = next.Add(time.Second) {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Until(next)):
			if err := a.tick(next); err != nil {
				return err
			}
		}
	}
}

// followers are clients of the collector during the measured window.
type followers interface {
	start(context.Context, *benchCollector) error
	measure(on bool)
	end() // may be called again
}

// sustainWindow is how long the load is measured.
func sustainWindow(env *SystemEnv) time.Duration {
	if s, err := strconv.Atoi(os.Getenv("AZTARN_BENCH_COLLECTOR_WINDOW_S")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return time.Duration(env.Profile.Rates.DurationS) * time.Second
}

// sustain runs the load, followed by clients unless it is nil.
func sustain(ctx context.Context, env *SystemEnv, clients followers) ([]Measurement, error) {
	var db *benchDB
	switch s := os.Getenv("BENCH_SINK"); s {
	case "", "mem":
	case "postgres":
		var err error
		if db, err = startBenchDB(); err != nil {
			return nil, err
		}
		defer db.stop()
	default:
		return nil, fmt.Errorf("BENCH_SINK=%q is not mem or postgres", s)
	}
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("collector-sustain: needs root in a network namespace (unshare -rn)")
	}
	if out, err := exec.CommandContext(ctx, "ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ip: %v: %s", err, out)
	}
	r := env.Profile.Rates
	if r.CollectorConcurrentCalls <= 0 || r.CollectorNewCPS <= 0 {
		return nil, fmt.Errorf("the profile has no collector rates")
	}
	window := sustainWindow(env)
	dir, err := os.MkdirTemp("", "aztarn-bench-collector")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	result := filepath.Join(dir, "live.json")
	vars := []string{benchCollectorConfig + "=" + filepath.Join(dir, "collector.yaml"), benchCollectorResult + "=" + result}
	storageYAML, preloaded := "{backend: memory}", 0
	if db != nil {
		if preloaded, err = db.preload(ctx); err != nil {
			return nil, err
		}
		yaml, dsns := db.config()
		storageYAML, vars = yaml, append(vars, dsns...)
	}
	c, err := startCollector(ctx, env, dir, func(string) []string { return []string{self} }, storageYAML, vars...)
	if err != nil {
		return nil, err
	}
	defer c.stop()

	// Enroll the synthetic agents with single-use tokens.
	agents := make([]*benchAgent, benchAgents)
	cfgs := make([]transport.Config, benchAgents)
	for i := range agents {
		node := fmt.Sprintf("bench-%d", i)
		reply, err := admin.Query(ctx, c.sock, admin.Request{Cmd: admin.CmdTokenCreate, Node: node, Address: c.agents})
		if err != nil {
			return nil, err
		}
		var tr admin.TokenReply
		if err := json.Unmarshal(reply, &tr); err != nil {
			return nil, err
		}
		tok, err := enroll.DecodeToken(tr.Token)
		if err != nil {
			return nil, err
		}
		cr, err := (&enroll.Client{Hostname: node}).Enroll(ctx, c.agents, tok)
		if err != nil {
			return nil, err
		}
		id := filepath.Join(dir, node)
		if err := enroll.Write(id, cr); err != nil {
			return nil, err
		}
		tlsCfg, _, err := transport.LoadTLS(id, "collector.example.com")
		if err != nil {
			return nil, err
		}
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		agents[i] = &benchAgent{node: cr.NodeID, boot: "bench", queue: transport.NewQueue(0), enc: enc}
		cfgs[i] = transport.Config{Address: c.agents, TLS: tlsCfg, NodeID: cr.NodeID, BootID: "bench", Queue: agents[i].queue}
	}

	hold := time.Duration(float64(r.CollectorConcurrentCalls) / float64(r.CollectorNewCPS) * float64(time.Second))
	total := int((hold + benchSettle + window + 10*time.Second).Seconds() * float64(r.CollectorNewCPS))
	// Round(0) leaves the wall clock only: calls are sent and stamped by the
	// same clock. With the monotonic one, a host whose wall clock is being
	// corrected would show the correction as live delay.
	shape := loadShape{Start: time.Now().Add(5 * time.Second).Round(0), Hold: hold, Ramp: benchRamp}
	calls, err := benchLoad(total, hold, shape, float64(r.CollectorNewCPS), r.OneWay, r.Legs)
	if err != nil {
		return nil, err
	}
	if late := time.Since(shape.Start); late > 0 { // generating took longer: move the load
		for _, call := range calls {
			call.up, call.down = call.up.Add(late+time.Second), call.down.Add(late+time.Second)
			for i := range call.msgs {
				call.msgs[i].at = call.msgs[i].at.Add(late + time.Second)
			}
		}
		shape.Start = shape.Start.Add(late + time.Second)
	}
	slices.SortFunc(calls, func(a, b *benchCall) int { return cmp.Compare(a.msgs[0].at.UnixNano(), b.msgs[0].at.UnixNano()) })
	for n, call := range calls { // each call crosses two nodes, the second 1 ms later
		first, second := &agents[n%benchAgents].views[0], &agents[(n+benchAgents/2)%benchAgents].views[1]
		first.calls, second.calls = append(first.calls, call), append(second.calls, call)
	}
	actx, stopAgents := context.WithCancel(ctx)
	defer stopAgents()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stopAgents()
	var sessions atomic.Int64
	errs := make(chan error, benchAgents)
	for i, a := range agents {
		a.views[1].offset = time.Millisecond
		for v := range a.views {
			a.views[v].next = make([]int, len(a.views[v].calls))
		}
		start := shape.Start.Add(time.Duration(i) * time.Second / benchAgents)
		wg.Go(func() {
			if err := a.run(actx, cfgs[i], start, &sessions); err != nil {
				errs <- err
			}
		})
	}

	if err := c.wait(ctx, time.Until(shape.Start.Add(benchRamp+benchSettle))); err != nil {
		return nil, err
	}
	if clients != nil {
		defer clients.end()
		if err := clients.start(ctx, c); err != nil {
			return nil, err
		}
		clients.measure(true)
	}
	c.cmd.Process.Signal(syscall.SIGUSR1)
	proc := ProcOf(c.cmd.Process.Pid)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	lowest := math.Inf(1)
	var fullest float64 // write queue, percent
	var written int64
	if db != nil {
		if written, err = db.written(ctx); err != nil {
			return nil, err
		}
	}
	measured := time.Now()
	const live = `when="live"`
	began, err := c.metrics()
	if err != nil {
		return nil, err
	}
	var series float64 // memory of the streams over time
	var runErr error
	u, err := MeasureWindow(ctx, proc, window, time.Second, func(ctx context.Context) bool {
		select {
		case <-ctx.Done():
			return false
		case <-c.exited:
			runErr = fmt.Errorf("the collector exited: %v", c.cmd.ProcessState)
			return false
		case runErr = <-errs:
			return false
		case <-t.C:
		}
		if m, err := c.metrics(); err == nil {
			lowest = min(lowest, m.sum("collector_active_calls"))
			series = max(series, m.sum("collector_series_bytes"))
			fullest = max(fullest, 100*m.sum("collector_write_queue_bytes")/float64(config.Defaults().WriteQ.MaxBytes))
		}
		return true
	})
	if err = cmp.Or(runErr, err); err != nil {
		return nil, err
	}
	ended, err := c.metrics()
	if err != nil {
		return nil, err
	}
	const spent = "collector_analysis_seconds_sum"
	span := time.Since(measured).Seconds()
	share := 100 * (ended.sum(spent, live) - began.sum(spent, live)) / span
	const comparing = "collector_correlation_seconds_sum"
	compared := 100 * (ended.sum(comparing) - began.sum(comparing)) / span
	c.cmd.Process.Signal(syscall.SIGUSR2)
	if clients != nil {
		clients.measure(false)
		clients.end()
	}
	var rate float64
	if db != nil {
		end, err := db.written(ctx)
		if err != nil {
			return nil, err
		}
		rate = float64(end-written) / time.Since(measured).Seconds()
	}
	stopAgents()
	wg.Wait()
	if err := c.wait(ctx, 2*time.Second); err != nil {
		return nil, err
	}
	m, err := c.metrics()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(result)
	if err != nil {
		return nil, err
	}
	var lr liveResult
	if err := json.Unmarshal(b, &lr); err != nil {
		return nil, err
	}
	peak, err := c.checkMemory()
	if err != nil {
		return nil, err
	}
	var queued, lost uint64
	for _, a := range agents {
		n, _ := a.queue.Len()
		queued += uint64(n)
		lost += a.dropped.Load()
	}
	var cpu float64
	for _, v := range u.CPUPercent {
		cpu += v / float64(len(u.CPUPercent))
	}
	fmt.Fprintf(os.Stderr, "bench: collector-sustain: %v window, at least %.0f active calls, %.0f items, CPU %.0f %% of one core, peak memory %d MiB, %d live events (p50 %.0f, p95 %.0f, p99 %.0f ms, %d lost by the subscriber), %d sessions for %d agents%s\n",
		window, lowest, m.sum("collector_ingest_items_total"), cpu, peak>>20, lr.Events, lr.P50, lr.P95, lr.P99, lr.Gaps, sessions.Load(), benchAgents, lr.Clock)
	fmt.Fprintf(os.Stderr, "bench: collector-sustain: %d trunks of %d tenants, %.1f %% of the calls with media in one direction; evaluating the calls in progress took %.2f %% of one core, %.0f findings stored, series at most %.1f MiB, %.0f streams without one\n",
		r.Trunks, r.Tenants, 100*r.OneWay, share, m.sum("collector_findings_total"), series/(1<<20), m.sum("collector_series_refused_total"))
	links := map[string]float64{}
	for _, method := range []string{"header", "media_fingerprint"} {
		links[method] = m.sum("collector_links_total", `method="`+method+`"`)
	}
	if r.Legs == 2 {
		fmt.Fprintf(os.Stderr, "bench: collector-sustain: every two calls are the legs of one: %.0f linked by header and %.0f by media, which took %.2f %% of one core; correlation has %.0f legs in %.1f MiB, and %.0f summaries were lost\n",
			links["header"], links["media_fingerprint"], compared, m.sum("collector_correlation_legs"), m.sum("collector_correlation_bytes")/(1<<20), m.sum("collector_correlation_dropped_total"))
	}
	for k, v := range m {
		if strings.HasPrefix(k, "collector_drops_total{") && v > 0 {
			fmt.Fprintf(os.Stderr, "bench: collector-sustain: %s %.0f\n", k, v)
		}
	}
	// The result counts only when the load was there.
	switch {
	case r.Legs == 2 && (links["header"] == 0 || links["media_fingerprint"] == 0):
		return nil, errors.New("no legs were linked")
	case lowest < 0.95*float64(r.CollectorConcurrentCalls):
		return nil, fmt.Errorf("the load was not reached: %.0f active calls, want %d", lowest, r.CollectorConcurrentCalls)
	case lost > 0:
		return nil, fmt.Errorf("the synthetic agents dropped %d batches: the collector did not take the load", lost)
	case queued > 2*benchAgents:
		return nil, fmt.Errorf("%d batches still queued at the agents", queued)
	case lr.Events == 0:
		return nil, fmt.Errorf("the subscriber saw no live event")
	case r.OneWay > 0 && window >= time.Minute && m.sum("collector_findings_total") == 0:
		return nil, fmt.Errorf("no call with media in one direction has a finding")
	}
	out := []Measurement{
		{BudgetID: "collector.sustain_drops", Values: []float64{m.sustainDrops()}},
		{BudgetID: "live.latency", Values: []float64{lr.P99}},
		{BudgetID: "analysis.live_share", Values: []float64{share}},
	}
	if db != nil {
		fmt.Fprintf(os.Stderr, "bench: storage: write queue at most %.2f %% full, %.2f MB/s written, %.0f calls stored of %.0f bytes on average before indexes, %d calls in the day before the run; %.0f rows of counts and %.0f of statistics per minute\n",
			fullest, rate/1e6, m.sum("collector_storage_rows_total", `type="call"`), m.sum("collector_storage_bytes_per_call"), preloaded, m.sum("collector_storage_rows_total", `type="minute"`), m.sum("collector_storage_rows_total", `type="quality_minute"`))
		out = append(out, Measurement{BudgetID: "storage.queue_fill", Values: []float64{fullest}}, Measurement{BudgetID: "storage.write_rate", Values: []float64{rate}})
	}
	return out, nil
}
