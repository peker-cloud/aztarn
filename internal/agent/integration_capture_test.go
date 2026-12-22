// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package agent

import (
	"context"
	"crypto/tls"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture/afpacket"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/agent/pipeline"
	"github.com/peker-cloud/aztarn/internal/capture"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// stub is a collector that keeps every batch with its arrival time.
type stub struct {
	ln      net.Listener
	mu      sync.Mutex
	batches []*agentv1.Batch
	arrived []time.Time
}

func newStub(t *testing.T, ca *pki.CA) *stub {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ca.ServerConfig(ca.Server(t, "collector.example.com"), transport.ALPN))
	if err != nil {
		t.Fatal(err)
	}
	s := &stub{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *stub) serve(c net.Conn) {
	defer c.Close()
	r := transport.NewReader(c)
	send := func(f *agentv1.Frame) {
		b, _ := transport.AppendFrame(nil, f)
		c.Write(b)
	}
	for {
		f := new(agentv1.Frame)
		if r.Read(f) != nil {
			return
		}
		switch m := f.Msg.(type) {
		case *agentv1.Frame_Hello:
			send(&agentv1.Frame{Msg: &agentv1.Frame_HelloAck{HelloAck: &agentv1.HelloAck{ProtocolVersion: 1}}})
		case *agentv1.Frame_ClockProbe:
			now := time.Now().UnixNano()
			send(&agentv1.Frame{Msg: &agentv1.Frame_ClockReply{ClockReply: &agentv1.ClockReply{Id: m.ClockProbe.Id, T1Ns: m.ClockProbe.T1Ns, T2Ns: now, T3Ns: now}}})
		case *agentv1.Frame_Batch:
			raw, _ := proto.Marshal(m.Batch)
			b, err := batch.Decode(raw)
			if err == nil {
				s.mu.Lock()
				s.batches = append(s.batches, b)
				s.arrived = append(s.arrived, time.Now())
				s.mu.Unlock()
			}
			send(&agentv1.Frame{Msg: &agentv1.Frame_Ack{Ack: &agentv1.Ack{UpToSeq: m.Batch.Seq}}})
		}
	}
}

func run(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
}

func sipSequence(batches []*agentv1.Batch) []string {
	var out []string
	for _, b := range batches {
		for _, m := range b.SipMessages {
			out = append(out, string(m.Raw))
		}
	}
	return out
}

// Requirements: 001/FR-001, 001/FR-002, 001/FR-006, 001/FR-013, 001/FR-018
func TestCaptureToCollector(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	run(t, "ip", "link", "set", "lo", "up")
	run(t, "ip", "link", "add", "az0", "type", "veth", "peer", "name", "az1")
	run(t, "ip", "link", "set", "az0", "up")
	run(t, "ip", "link", "set", "az1", "up")

	ca := pki.New(t)
	col := newStub(t, ca)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.yaml")
	os.WriteFile(cfgPath, []byte(`collector:
  addresses: ["`+col.ln.Addr().String()+`"]
  server_name: collector.example.com
capture:
  interfaces: [az1]
  rtp:
    port_ranges: ["10000-60000"]
`), 0o600)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	link := filter.LinkEthernet
	prog, err := filter.Compile(FilterConfig(cfg, link, nil))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := filter.Assemble(prog)
	src := afpacket.NewReopening(afpacket.Options{Iface: "az1", Blocks: 4, BlockBytes: 1 << 20, Filter: raw})
	rt, err := NewRuntime(cfg, Deps{
		Sources: []Source{src}, Link: link,
		TLS: transport.Config{
			TLS:    ca.ClientConfig(ca.Client(t, "node-1"), "collector.example.com", transport.ALPN),
			NodeID: "node-1", BootID: "boot-1", AgentVersion: "test",
		},
	}, "node-1", "boot-1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Run(ctx) }()
	time.Sleep(500 * time.Millisecond) //aztarn:allow-sleep real sockets and a real TLS session come up

	p := &synth.Profile{
		Seed: 3, CallMix: synth.CallMix{AnswerRatio: 0.7, FinalResponses: map[int]float64{486: 1, 487: 1}},
		Duration: synth.Duration{Mu: 1, Sigma: 0.2, CapS: 3},
		Codecs:   []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}},
		Topology: synth.Topology{B2BUALegs: 1}, Noise: synth.Noise{OptionsPerSecond: 1},
	}
	frames, sum := synth.Generate(p, synth.Options{Calls: 8, CPS: 4, Start: time.Now()})
	sink, err := replay.NewIfaceSink("az0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := replay.Run(ctx, replay.Synthetic(frames), sink, replay.Options{Speed: 1}); err != nil {
		t.Fatal(err)
	}
	sink.Close()
	time.Sleep(2 * time.Second) //aztarn:allow-sleep the last batch crosses a real network path
	cancel()
	<-done

	col.mu.Lock()
	defer col.mu.Unlock()
	// Every call ends in the collector, and the SIP sequence equals the
	// offline pipeline over the same frames.
	var closes int
	var delays []time.Duration
	for i, b := range col.batches {
		closes += len(b.DialogCloses)
		delays = append(delays, col.arrived[i].Sub(time.Unix(0, b.WindowEndNs)))
	}
	if closes != sum.Calls {
		t.Errorf("%d dialog closes for %d calls", closes, sum.Calls)
	}
	offline := offlineBatches(t, cfg, frames)
	if got, want := sipSequence(col.batches), sipSequence(offline); !slices.Equal(got, want) {
		t.Errorf("captured %d SIP messages, offline %d", len(got), len(want))
	}
	// Live counters: batch arrival within 1.5 s of its window end at p95 (SC-006).
	sort.Slice(delays, func(i, j int) bool { return delays[i] < delays[j] })
	if len(delays) == 0 {
		t.Fatal("no batches")
	}
	if p95 := delays[len(delays)*95/100]; p95 > 1500*time.Millisecond {
		t.Errorf("p95 delivery %v", p95)
	}
	if st := src.Stats(); st.KernelDrops != 0 {
		t.Errorf("kernel drops %d", st.KernelDrops)
	}
}

// offlineBatches runs the same frames through a pipeline without capture.
func offlineBatches(t *testing.T, cfg *config.Config, frames []synth.Frame) []*agentv1.Batch {
	t.Helper()
	q := transport.NewQueue(1 << 30)
	p, err := pipeline.New(PipelineConfig(cfg, "offline", "offline"), q, nil, frames[0].Time.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		pk := capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
		p.Packet(&pk)
		p.Tick(pk.TS)
	}
	p.Shutdown(frames[len(frames)-1].Time.Add(time.Second).UnixNano())
	var out []*agentv1.Batch
	for e := q.Next(); e != nil; e = q.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out
}
