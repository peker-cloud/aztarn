// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/pipeline"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// memoryCap is the hard memory cap of the agent: the unit's MemoryMax
// default (research R-13); the Go soft limit is limits.memory_soft.
const memoryCap = 64 << 20

// longOutage is the outage of TestAgentOutageLong; SC-004 names 10
// minutes: AZTARN_OUTAGE=10m runs it in full.
func longOutage() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("AZTARN_OUTAGE")); err == nil && d > 0 {
		return d
	}
	return 90 * time.Second
}

// agentProc is an `aztarn agent run` child process.
type agentProc struct {
	cmd  *exec.Cmd
	logs *strings.Builder
	sock string // status socket
}

// startAgent enrolls and runs an agent capturing on iface, with extra
// configuration lines appended.
func startAgent(t *testing.T, srv *enrolltest.Server, iface, extra string) *agentProc {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.yaml")
	cfg := fmt.Sprintf(`collector:
  addresses: [%q]
  server_name: collector.example.com
identity:
  dir: %s
enrollment:
  token: %s
capture:
  interfaces: [%s]
  rtp:
    port_ranges: ["10000-60000"]
status:
  socket: %s
run:
  user: root
%s`, srv.Addr, filepath.Join(dir, "identity"), srv.Token(time.Now().Add(time.Hour)).Encode(), iface, filepath.Join(dir, "agent.sock"), extra)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), agentChildEnv+"="+cfgPath)
	p := &agentProc{cmd: cmd, logs: &strings.Builder{}, sock: filepath.Join(dir, "agent.sock")}
	cmd.Stderr = p.logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.stop)
	deadline := time.Now().Add(20 * time.Second)
	for srv.Connected() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("agent did not connect:\n%s", p.logs.String())
		}
		time.Sleep(50 * time.Millisecond) //aztarn:allow-sleep waits for a real process to enroll and connect
	}
	return p
}

// stop ends the agent with SIGTERM; it flushes its last batch first.
func (p *agentProc) stop() {
	if p.cmd.ProcessState == nil {
		p.cmd.Process.Signal(syscall.SIGTERM)
		p.cmd.Wait()
	}
}

func (p *agentProc) procField(file, field string) uint64 {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", p.cmd.Process.Pid, file))
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && k == field {
			fs := strings.Fields(v)
			if len(fs) == 0 {
				return 0
			}
			n, _ := strconv.ParseUint(fs[0], 10, 64)
			if len(fs) > 1 && fs[1] == "kB" {
				n <<= 10
			}
			return n
		}
	}
	return 0
}

func veth(t *testing.T, a, b string) {
	t.Helper()
	run(t, "ip", "link", "add", a, "type", "veth", "peer", "name", b)
	run(t, "ip", "link", "set", a, "up")
	run(t, "ip", "link", "set", b, "up")
	t.Cleanup(func() { exec.Command("ip", "link", "del", a).Run() })
}

// traffic replays synthetic calls into iface for d, in 20 s rounds with a
// new seed each (new Call-IDs), and runs the same frames through an
// offline pipeline: the expected batches.
type traffic struct {
	mu      sync.Mutex
	offline *transport.Queue
	reg     *metrics.Registry // the offline pipeline's measurements
	pipe    *pipeline.Pipeline
	frames  int
}

func playTraffic(t *testing.T, ctx context.Context, cfgYAML, iface string, cps float64, d time.Duration) *traffic {
	t.Helper()
	path := filepath.Join(t.TempDir(), "offline.yaml")
	os.WriteFile(path, []byte(cfgYAML), 0o600)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := &traffic{offline: transport.NewQueue(1 << 30), reg: metrics.New()}
	tr.pipe, err = pipeline.New(PipelineConfig(cfg, "offline", "offline"), tr.offline, tr.reg, time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	const round = 20 * time.Second
	end := time.Now().Add(d)
	for seed := uint64(1); time.Now().Before(end) && ctx.Err() == nil; seed++ {
		p := &synth.Profile{
			Seed: seed, CallMix: synth.CallMix{AnswerRatio: 0.8, FinalResponses: map[int]float64{486: 1}},
			Duration: synth.Duration{Mu: 1.5, Sigma: 0.3, CapS: 8},
			Codecs:   []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}},
			Topology: synth.Topology{B2BUALegs: 1},
		}
		frames, _ := synth.Generate(p, synth.Options{Calls: int(cps * round.Seconds()), CPS: cps, Start: time.Now()})
		for _, f := range frames {
			pk := capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
			tr.pipe.Packet(&pk)
			tr.pipe.Tick(pk.TS)
		}
		tr.frames += len(frames)
		sink, err := replay.NewIfaceSink(iface) // Run closes it
		if err != nil {
			t.Fatal(err)
		}
		if _, err := replay.Run(ctx, replay.Synthetic(frames), sink, replay.Options{Speed: 1}); err != nil && ctx.Err() == nil {
			t.Fatal(err)
		}
	}
	tr.pipe.Shutdown(time.Now().UnixNano())
	return tr
}

// sipCount counts SIP messages in batches, one copy per sequence number.
func sipCount(batches []*agentv1.Batch) (sip uint64, queueFull uint64, seqs []uint64) {
	seen := map[uint64]bool{}
	for _, b := range batches {
		if seen[b.Seq] {
			continue
		}
		seen[b.Seq] = true
		seqs = append(seqs, b.Seq)
		sip += uint64(len(b.SipMessages))
		for _, d := range b.Drops {
			if d.Reason == "queue_full" && d.Kind == "sip" {
				queueFull += d.Count
			}
		}
	}
	return sip, queueFull, seqs
}

func expectedSIP(t *testing.T, q *transport.Queue) uint64 {
	t.Helper()
	var bs []*agentv1.Batch
	for e := q.Next(); e != nil; e = q.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			t.Fatal(err)
		}
		bs = append(bs, b)
	}
	n, _, _ := sipCount(bs)
	return n
}

// waitReconnect waits for a session opened after the collector came back
// (the backoff may have reached its 60 s cap during a long outage).
func waitReconnect(t *testing.T, srv *enrolltest.Server, hellosBefore int) {
	t.Helper()
	deadline := time.Now().Add(2 * transport.BackoffCap)
	for {
		var n int
		srv.Snapshot(func(s *enrolltest.Server) { n = len(s.Hellos) })
		if n > hellosBefore {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent did not reconnect")
		}
		time.Sleep(200 * time.Millisecond) //aztarn:allow-sleep waits for a real agent's backoff
	}
}

// waitQuiet waits until no SIP message or drop record has arrived for
// quiet.
func waitQuiet(srv *enrolltest.Server, quiet time.Duration) {
	// Empty batches keep arriving every second as heartbeats: watch the
	// SIP messages and drop records, not the batch count.
	last, lastChange := -1, time.Now()
	for time.Since(lastChange) < quiet {
		var n int
		srv.Snapshot(func(s *enrolltest.Server) {
			for _, b := range s.Received {
				n += len(b.SipMessages) + len(b.Drops)
			}
		})
		if n != last {
			last, lastChange = n, time.Now()
		}
		time.Sleep(200 * time.Millisecond) //aztarn:allow-sleep a real agent drains its queue over TLS
	}
}

// A 20 s outage at moderate load: every batch arrives after reconnection,
// in order, with no gap and no queue_full drop.
//
// Requirements: 001/FR-019
func TestAgentOutageShort(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	veth(t, "os0", "os1")
	srv := enrolltest.New(t)
	agent := startAgent(t, srv, "os1", "")
	ctx := context.Background()
	var hellos int
	up := make(chan struct{})
	go func() {
		time.Sleep(5 * time.Second) //aztarn:allow-sleep the outage starts while calls are running
		srv.Down()
		time.Sleep(20 * time.Second) //aztarn:allow-sleep a 20 s collector outage
		srv.Snapshot(func(s *enrolltest.Server) { hellos = len(s.Hellos) })
		if err := srv.Up(); err != nil {
			t.Error(err)
		}
		close(up)
	}()
	tr := playTraffic(t, ctx, "collector:\n  addresses: [\"192.0.2.1:4433\"]\ncapture:\n  interfaces: [os1]\n  rtp:\n    port_ranges: [\"10000-60000\"]\n", "os0", 2, 40*time.Second)
	<-up
	waitReconnect(t, srv, hellos)
	waitQuiet(srv, 3*time.Second)
	agent.stop()

	var received []*agentv1.Batch
	var reconnects int
	srv.Snapshot(func(s *enrolltest.Server) {
		received = append(received, s.Received...)
		reconnects = len(s.Hellos)
	})
	if reconnects < 2 {
		t.Fatalf("the agent did not reconnect (%d sessions)", reconnects)
	}
	sip, dropped, seqs := sipCount(received)
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			t.Fatalf("sequence %d after %d", seqs[i], seqs[i-1])
		}
	}
	if len(seqs) != len(received) {
		t.Logf("%d batches received twice (at least once delivery)", len(received)-len(seqs))
	}
	if want := expectedSIP(t, tr.offline); sip != want || dropped != 0 {
		t.Errorf("SIP delivered %d (dropped %d), offline %d", sip, dropped, want)
	}
	t.Logf("%d frames; %d batches in order over %d sessions", tr.frames, len(seqs), reconnects)
}

// outageLong is the long outage run shared by the Long and NoDisk tests.
var outageLong struct {
	once       sync.Once
	skip       string
	sip, drops uint64
	want       uint64
	gaps       int
	logs       string
	rssMax     uint64
	hwm        uint64
	writeStart uint64
	writeEnd   uint64
	outage     time.Duration
	err        error
}

func runOutageLong(t *testing.T) {
	o := &outageLong
	o.once.Do(func() {
		if os.Geteuid() != 0 {
			o.skip = "needs root in a network namespace (unshare -rn)"
			return
		}
		veth(t, "ol0", "ol1")
		srv := enrolltest.New(t)
		// The smallest queue (256 KiB) and a higher load fill it within
		// seconds of the outage.
		agent := startAgent(t, srv, "ol1", "queue:\n  max_bytes: 256KiB\n")
		o.outage = longOutage()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var wg sync.WaitGroup
		var hellos int
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(5 * time.Second) //aztarn:allow-sleep the outage starts while calls are running
			o.writeStart = agent.procField("io", "write_bytes")
			srv.Down()
			deadline := time.Now().Add(o.outage)
			for time.Now().Before(deadline) {
				o.rssMax = max(o.rssMax, agent.procField("status", "VmRSS"))
				time.Sleep(time.Second) //aztarn:allow-sleep samples the agent's memory once a second
			}
			o.writeEnd = agent.procField("io", "write_bytes")
			srv.Snapshot(func(s *enrolltest.Server) { hellos = len(s.Hellos) })
			if err := srv.Up(); err != nil {
				o.err = err
			}
		}()
		tr := playTraffic(t, ctx, "collector:\n  addresses: [\"192.0.2.1:4433\"]\ncapture:\n  interfaces: [ol1]\n  rtp:\n    port_ranges: [\"10000-60000\"]\n", "ol0", 20, o.outage+10*time.Second)
		wg.Wait()
		waitReconnect(t, srv, hellos)
		waitQuiet(srv, 3*time.Second)
		o.hwm = agent.procField("status", "VmHWM")
		agent.stop()
		o.logs = agent.logs.String()
		var received []*agentv1.Batch
		srv.Snapshot(func(s *enrolltest.Server) { received = append(received, s.Received...) })
		var seqs []uint64
		o.sip, o.drops, seqs = sipCount(received)
		for i := 1; i < len(seqs); i++ {
			if seqs[i] != seqs[i-1]+1 {
				o.gaps++
			}
		}
		o.want = expectedSIP(t, tr.offline)
	})
	if o.skip != "" {
		t.Skip(o.skip)
	}
	if o.err != nil {
		t.Fatal(o.err)
	}
}

// A long outage overflows the queue: the oldest batches are dropped and
// the queue_full drop count reported after reconnection, plus what was
// delivered, equals what was captured; memory stays under the cap
// (SC-004).
//
// Requirements: 001/FR-019, 001/FR-028
func TestAgentOutageLong(t *testing.T) {
	runOutageLong(t)
	o := &outageLong
	if o.gaps == 0 || o.drops == 0 {
		t.Fatalf("the queue did not overflow (gaps %d, sip dropped %d, delivered %d of %d); agent log:\n%s", o.gaps, o.drops, o.sip, o.want, tail(o.logs, 3000))
	}
	if o.sip+o.drops != o.want {
		t.Errorf("SIP delivered %d + reported dropped %d = %d, captured %d", o.sip, o.drops, o.sip+o.drops, o.want)
	}
	if o.rssMax == 0 || o.hwm > memoryCap {
		t.Errorf("RSS max %d during the outage, peak %d, cap %d", o.rssMax, o.hwm, memoryCap)
	}
	t.Logf("outage %v: delivered %d SIP, dropped %d in %d gaps; RSS max %.1f MiB, peak %.1f MiB",
		o.outage, o.sip, o.drops, o.gaps, float64(o.rssMax)/(1<<20), float64(o.hwm)/(1<<20))
}

// The agent writes nothing to disk during the outage (SC-004).
//
// Requirements: 001/FR-019
func TestAgentOutageNoDisk(t *testing.T) {
	runOutageLong(t)
	o := &outageLong
	if o.writeStart == 0 && o.writeEnd == 0 && o.rssMax == 0 {
		t.Fatal("the outage was not measured")
	}
	if o.writeEnd != o.writeStart {
		t.Errorf("write_bytes %d → %d during the outage", o.writeStart, o.writeEnd)
	}
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
