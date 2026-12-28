// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	_ "github.com/peker-cloud/aztarn/internal/agent" // sets cli.AgentRun and cli.AgentEnroll
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// agentChildEnv runs this test binary as `aztarn agent run --config <value>`:
// the real 001 agent, in its own process.
const agentChildEnv = "AZTARN_IT_AGENT_CONFIG"

// commandChildEnv runs this test binary as `aztarn` with its arguments.
const commandChildEnv = "AZTARN_IT_COMMAND"

func TestMain(m *testing.M) {
	if path := os.Getenv(agentChildEnv); path != "" {
		ctx, stop := context.WithCancel(context.Background())
		go func() {
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
			<-sig
			stop()
		}()
		os.Exit(cli.Main(ctx, &cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Loc: i18n.For("en")}, []string{"agent", "run", "--config", path}))
	}
	if os.Getenv(commandChildEnv) != "" {
		os.Exit(cli.Main(context.Background(), &cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Loc: i18n.For("en")}, os.Args[1:]))
	}
	exec.Command("ip", "link", "set", "lo", "up").Run()
	os.Exit(m.Run())
}

func sh(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
}

// within polls cond every 50 ms until d passes.
func within(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond) //aztarn:allow-sleep waits for real agent processes over real sockets
	}
	return true
}

type agentProc struct {
	cmd  *exec.Cmd
	logs *syncBuf
	dir  string
}

func startAgent(t *testing.T, addr, token, iface string, more ...string) *agentProc {
	t.Helper()
	dir := t.TempDir()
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
clock:
  offset_interval: 10s
status:
  socket: %s
run:
  user: root
`, addr, filepath.Join(dir, "identity"), token, iface, filepath.Join(dir, "agent.sock")) + strings.Join(more, "")
	path := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &agentProc{cmd: exec.Command(os.Args[0], "-test.run=^$"), logs: &syncBuf{}, dir: dir}
	p.cmd.Env = append(os.Environ(), agentChildEnv+"="+path)
	p.cmd.Stderr = p.logs
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.cmd.Process.Signal(syscall.SIGTERM)
		p.cmd.Wait()
		if t.Failed() {
			t.Logf("agent %s logs:\n%s", iface, p.logs.String())
		}
	})
	return p
}

// isSIP reports whether an Ethernet/IPv4/UDP frame carries a SIP message.
func isSIP(f []byte) bool {
	if len(f) < 42 || f[23] != 17 {
		return false
	}
	payload := f[14+int(f[14]&0x0f)*4+8:]
	line, _, _ := bytes.Cut(payload, []byte("\r\n"))
	return bytes.HasPrefix(line, []byte("SIP/2.0 ")) || bytes.HasSuffix(line, []byte(" SIP/2.0"))
}

// User Story 5 scenarios 1–5 with real agents, and SC-004 end to end:
// two agents capture one call each on their own interface.
//
// Requirements: 002/FR-001, 002/FR-004, 002/FR-009, 002/FR-024, 002/FR-025, 002/FR-026
func TestRealAgents(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	for _, pair := range [][2]string{{"az0", "az1"}, {"az2", "az3"}} {
		sh(t, "ip", "link", "add", pair[0], "type", "veth", "peer", "name", pair[1])
		sh(t, "ip", "link", "set", pair[0], "up")
		sh(t, "ip", "link", "set", pair[1], "up")
	}

	cfg, path := testConfig(t, "")
	cfg.Agents.ServerNames = []string{"collector.example.com"}
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.Admin.Peer = func(net.Conn) (admin.Peer, error) { return admin.Peer{User: "root", Root: true, Group: true}, nil }
	// Certificates short enough that the agent renews at once (two thirds
	// of the lifetime, counted from the backdated not-before).
	rt.Authority.SetValidity(90 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	defer func() {
		cancel()
		<-done
		if t.Failed() {
			t.Logf("collector logs:\n%s", logs.String())
		}
	}()
	<-rt.StartedC()
	addr := rt.Agents.Addr().String()

	token := func(node string) string {
		reply, err := admin.Query(ctx, cfg.Admin.Socket, admin.Request{Cmd: admin.CmdTokenCreate, Node: node, Address: addr})
		if err != nil {
			t.Fatal(err)
		}
		var tr admin.TokenReply
		_ = json.Unmarshal(reply, &tr)
		return tr.Token
	}
	tokA, tokB := token("edge-a"), token("edge-b")
	a := startAgent(t, addr, tokA, "az1")
	startAgent(t, addr, tokB, "az3")

	connected := func(n string) bool { st, _ := rt.Nodes.Get(n); return st.Connection == nodes.Connected }
	if !within(30*time.Second, func() bool { return connected("edge-a") && connected("edge-b") }) {
		t.Fatal("agents did not enroll and connect")
	}

	// Scenario: renewal over the session.
	enrolled, _ := rt.NodeStore.Get("edge-a")
	renewed := within(30*time.Second, func() bool { r, _ := rt.NodeStore.Get("edge-a"); return r.Cert.Serial != enrolled.Cert.Serial })
	rt.Authority.SetValidity(90 * 24 * time.Hour)
	if !renewed {
		t.Error("certificate not renewed")
	}

	// Scenario: a used token is refused with AZ-1011.
	dec, _ := enroll.DecodeToken(tokA)
	if _, err := (&enroll.Client{Hostname: "x"}).Enroll(ctx, addr, dec); !errcode.Is(err, errcode.AgentTokenUsed) {
		t.Errorf("token reuse: %v", err)
	}

	// Scenario: the agent's measured offset is applied as measured.
	if !within(30*time.Second, func() bool {
		st, _ := rt.Nodes.Get("edge-a")
		return st.Clock != nil && st.Clock.Source == string(clockcorr.Measured)
	}) {
		t.Error("measured clock offset not applied")
	}

	// SC-004: the calls replayed at once on both agents' interfaces reach
	// a live subscriber with a p95 capture-to-subscriber delay under 2 s.
	sub, err := rt.Hub.Subscribe(nil, access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	var started sync.Map
	var delayMu sync.Mutex
	delays := map[live.EventType][]time.Duration{}
	go func() {
		for e := range sub.C {
			if e.Type == live.CallStarted {
				started.Store(e.CallUUID, time.Now())
			}
			if e.CaptureNS > 0 {
				delayMu.Lock()
				delays[e.Type] = append(delays[e.Type], e.At.Sub(time.Unix(0, e.CaptureNS)).Round(time.Millisecond))
				delayMu.Unlock()
			}
		}
	}()
	items := func() uint64 { return rt.Metrics.Counter("collector_ingest_items_total", "sip", "agent").Value() }
	sip1, wait1 := replayBoth(ctx, t, 5)
	wait1()
	if !within(20*time.Second, func() bool { return items() >= uint64(2*sip1) }) {
		t.Fatalf("%d SIP items for %d captured messages on two agents", items(), 2*sip1)
	}
	n := 0
	started.Range(func(any, any) bool { n++; return true })
	if n == 0 {
		t.Error("no call_started event")
	}
	// The histogram answers with bucket bounds (…, 1 s, 2 s, 5 s): 2 means
	// at most 2 s.
	if p95 := rt.Metrics.Histogram("collector_live_event_delay_seconds").Quantile(0.95); p95 > 2 {
		delayMu.Lock()
		t.Errorf("p95 capture-to-subscriber delay above %.0f s: %v", p95, delays)
		delayMu.Unlock()
	}

	// A forced reconnection of edge-a while calls flow: the agent resends
	// what was not acknowledged; no batch is applied twice and none is lost.
	sip2, wait2 := replayBoth(ctx, t, 6)
	time.Sleep(1500 * time.Millisecond) //aztarn:allow-sleep lets batches of the first calls flow before the reconnection
	replaceSession(t, a, addr)
	wait2()
	want := uint64(2 * (sip1 + sip2))
	if !within(20*time.Second, func() bool { return items() >= want }) {
		t.Errorf("%d SIP items for %d captured messages", items(), want)
	}
	time.Sleep(2 * time.Second) //aztarn:allow-sleep a duplicate would arrive after the resend
	if got := items(); got != want {
		t.Errorf("%d SIP items for %d captured messages: batches applied twice", got, want)
	}
	if st, _ := rt.Nodes.Get("edge-a"); st.ReplacedSessions == 0 {
		t.Error("the forced reconnection did not happen")
	}

	// Scenario: revoking an open session ends it within 60 s, and the
	// agent cannot connect again.
	if _, err := admin.Query(ctx, cfg.Admin.Socket, admin.Request{Cmd: admin.CmdAgentRevoke, Node: "edge-b"}); err != nil {
		t.Fatal(err)
	}
	if !within(60*time.Second, func() bool { st, _ := rt.Nodes.Get("edge-b"); return st.Connection == nodes.Revoked }) {
		t.Error("revoked session still open after 60 s")
	}
	if !connected("edge-a") {
		t.Error("edge-a lost its session")
	}
}

// replayBoth replays the same synthetic calls on both agents' interfaces
// at capture pace; it returns the number of SIP messages and a wait.
func replayBoth(ctx context.Context, t *testing.T, seed uint64) (int, func()) {
	t.Helper()
	p := &synth.Profile{
		Seed: seed, CallMix: synth.CallMix{AnswerRatio: 1}, Duration: synth.Duration{Mu: 1, Sigma: 0.1, CapS: 2},
		Codecs: []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}}, Topology: synth.Topology{B2BUALegs: 1},
	}
	frames, _ := synth.Generate(p, synth.Options{Calls: 4, CPS: 2, Start: time.Now()})
	sip := 0
	for _, f := range frames {
		if isSIP(f.Data) {
			sip++
		}
	}
	var wg sync.WaitGroup
	for _, iface := range []string{"az0", "az2"} {
		wg.Go(func() {
			sink, err := replay.NewIfaceSink(iface)
			if err != nil {
				t.Error(err)
				return
			}
			defer sink.Close()
			if _, err := replay.Run(ctx, replay.Synthetic(frames), sink, replay.Options{Speed: 1}); err != nil {
				t.Error(err)
			}
		})
	}
	return sip, wg.Wait
}

// replaceSession opens a session with edge-a's own identity: the
// collector replaces the agent's session (AZ-1180), then this one closes
// and the agent reconnects and resends what was not acknowledged.
func replaceSession(t *testing.T, a *agentProc, addr string) {
	t.Helper()
	id := filepath.Join(a.dir, "identity")
	cert, err := tls.LoadX509KeyPair(filepath.Join(id, transport.CertFile), filepath.Join(id, transport.KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	caPEM, _ := os.ReadFile(filepath.Join(id, transport.CAFile))
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	c, err := tls.Dial("tcp", addr, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, RootCAs: pool, ServerName: "collector.example.com", NextProtos: []string{transport.ALPN}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b, _ := transport.AppendFrame(nil, &agentv1.Frame{Msg: &agentv1.Frame_Hello{Hello: &agentv1.Hello{NodeId: "edge-a", BootId: "intruder", ProtocolVersions: []uint32{1}}}})
	c.Write(b)
	var f agentv1.Frame
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := transport.NewReader(c).Read(&f); err != nil || f.GetHelloAck() == nil {
		t.Fatalf("replacement session: %v %v", &f, err)
	}
	if strings.Contains(a.logs.String(), "panic") {
		t.Fatal("agent panicked")
	}
}
