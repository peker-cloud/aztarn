// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/transport"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// The agent benchmark (spec 001 SC-001) runs `aztarn agent run` on one end
// of a veth pair in the current network namespace, replays the reference
// load (profile rates.agent_concurrent_calls and agent_rtp_pps) onto the
// other end, and measures the agent process over the steady window. It
// needs CAP_NET_ADMIN and CAP_NET_RAW, for example under `unshare -rn`.
//
// AZTARN_BENCH_BINARY points at a prebuilt binary; otherwise it is built.
// AZTARN_BENCH_AGENT_WINDOW_S shortens the steady window for a smoke run;
// AZTARN_BENCH_AGENT_LOG keeps the agent's log in a file.
func init() {
	RegisterSystem(SystemBench{
		Name:    "agent",
		Budgets: []string{"agent.cpu", "agent.rss", "agent.disk_writes", "agent.net_per_call"},
		Run:     runAgentBench,
	})
}

const (
	benchIfAgent  = "azb1"
	benchIfReplay = "azb0"
	callSeconds   = 20
)

// countingListener counts the bytes the agent sends (TLS records included:
// what crosses the network).
type countingConn struct {
	net.Conn
	n *atomic.Uint64
}

func (c countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(uint64(n))
	return n, err
}

type countingListener struct {
	net.Listener
	n *atomic.Uint64
}

func (l countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return countingConn{c, l.n}, nil
}

func runAgentBench(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("agent benchmark: needs root in a network namespace (unshare -rn)")
	}
	dir, err := os.MkdirTemp("", "aztarn-bench-agent")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for _, args := range [][]string{
		{"link", "set", "lo", "up"},
		{"link", "add", benchIfReplay, "type", "veth", "peer", "name", benchIfAgent},
		{"link", "set", benchIfReplay, "up"},
		{"link", "set", benchIfAgent, "up"},
	} {
		if out, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("ip %v: %v: %s", args, err, out)
		}
	}
	defer exec.Command("ip", "link", "del", benchIfReplay).Run()

	agent, rx, stop, err := startBenchAgent(ctx, env, dir, benchIfAgent)
	if err != nil {
		return nil, err
	}
	defer stop()

	// The reference load: every call starts in the first second and lasts
	// callSeconds; the run loops until the window ends.
	r := env.Profile.Rates
	calls := r.AgentConcurrentCalls
	window := time.Duration(r.SteadyWindowS) * time.Second
	if s, err := strconv.Atoi(os.Getenv("AZTARN_BENCH_AGENT_WINDOW_S")); err == nil && s > 0 {
		window = time.Duration(s) * time.Second
	}
	warmup := 2 * callSeconds * time.Second
	prof := &synth.Profile{
		Seed: 1, CallMix: synth.CallMix{AnswerRatio: 1},
		Duration: synth.Duration{Mu: math.Log(callSeconds), Sigma: 0.01, CapS: callSeconds + 1},
		Codecs:   []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}},
		Topology: synth.Topology{B2BUALegs: 1},
	}
	frames, _ := synth.Generate(prof, synth.Options{Calls: calls, CPS: float64(calls), Start: time.Now()})
	loops := int((warmup+window)/(callSeconds*time.Second)) + 2
	sink, err := replay.NewIfaceSink(benchIfReplay)
	if err != nil {
		return nil, err
	}
	defer sink.Close()
	rctx, stopReplay := context.WithCancel(ctx)
	defer stopReplay()
	go replay.Run(rctx, replay.Synthetic(frames), sink, replay.Options{Speed: 1, Loop: loops})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(warmup):
	}
	rx0 := rx.Load()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	u, err := MeasureWindow(ctx, ProcOf(agent.Process.Pid), window, time.Second, func(ctx context.Context) bool {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	})
	if err != nil {
		return nil, err
	}
	perCall := float64(rx.Load()-rx0) / window.Seconds() / float64(calls)
	return []Measurement{
		{BudgetID: "agent.cpu", Values: u.CPUPercent, Reduce: "mean"},
		{BudgetID: "agent.rss", Values: []float64{float64(u.RSSMax) / (1 << 20)}},
		{BudgetID: "agent.disk_writes", Values: []float64{float64(u.WriteBytes)}},
		{BudgetID: "agent.net_per_call", Values: []float64{perCall}, Reduce: "last"},
	}, nil
}

// serveStub answers Hello, clock probes and batches.
func serveStub(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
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
					send(&agentv1.Frame{Msg: &agentv1.Frame_Ack{Ack: &agentv1.Ack{UpToSeq: m.Batch.Seq}}})
				}
			}
		}()
	}
}

// writeIdentity creates a throwaway CA, the agent's credential files in
// dir and the stub collector's TLS configuration.
func writeIdentity(dir string) (*tls.Config, error) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "bench CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	ca, _ := x509.ParseCertificate(caDER)
	issue := func(cn string, usage x509.ExtKeyUsage, serial int64, names []string) ([]byte, *ecdsa.PrivateKey, error) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn}, DNSNames: names,
			NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &k.PublicKey, caKey)
		return der, k, err
	}
	agentDER, agentKey, err := issue("bench-node", x509.ExtKeyUsageClientAuth, 2, nil)
	if err != nil {
		return nil, err
	}
	srvDER, srvKey, err := issue("collector", x509.ExtKeyUsageServerAuth, 3, []string{"collector.example.com"})
	if err != nil {
		return nil, err
	}
	keyDER, _ := x509.MarshalECPrivateKey(agentKey)
	files := map[string][]byte{
		transport.CertFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: agentDER}),
		transport.KeyFile:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		transport.CAFile:   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			return nil, err
		}
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return &tls.Config{
		MinVersion: tls.VersionTLS13, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert,
		Certificates: []tls.Certificate{{Certificate: [][]byte{srvDER}, PrivateKey: srvKey}},
		NextProtos:   []string{transport.ALPN},
	}, nil
}

// startBenchAgent builds (or takes) the binary, writes a throwaway
// identity, starts a stub collector that counts what it receives, and
// runs `aztarn agent run` capturing on iface. stop ends the agent.
func startBenchAgent(ctx context.Context, env *SystemEnv, dir, iface string) (*exec.Cmd, *atomic.Uint64, func(), error) {
	bin := os.Getenv("AZTARN_BENCH_BINARY")
	if bin == "" {
		bin = filepath.Join(dir, "aztarn")
		cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/aztarn")
		cmd.Dir, cmd.Env = env.Root, append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, nil, nil, fmt.Errorf("build: %v: %s", err, out)
		}
	}
	serverCfg, err := writeIdentity(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	rx := new(atomic.Uint64)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, nil, err
	}
	ln := tls.NewListener(countingListener{tcp, rx}, serverCfg)
	go serveStub(ln)

	cfg := fmt.Sprintf(`collector:
  addresses: ["%s"]
  server_name: collector.example.com
identity:
  dir: %s
capture:
  interfaces: [%s]
  rtp:
    port_ranges: ["10000-60000"]
status:
  socket: %s
run:
  user: root
`, tcp.Addr(), dir, iface, filepath.Join(dir, "agent.sock"))
	cfgPath := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		return nil, nil, nil, err
	}
	agent := exec.CommandContext(ctx, bin, "agent", "run", "--config", cfgPath)
	agent.Stderr = io.Discard
	var logFile *os.File
	if path := os.Getenv("AZTARN_BENCH_AGENT_LOG"); path != "" {
		if logFile, err = os.Create(path); err != nil {
			return nil, nil, nil, err
		}
		agent.Stderr = logFile
	}
	if err := agent.Start(); err != nil {
		ln.Close()
		return nil, nil, nil, err
	}
	stop := func() {
		agent.Process.Signal(os.Interrupt)
		agent.Wait()
		ln.Close()
		if logFile != nil {
			logFile.Close()
		}
	}
	return agent, rx, stop, nil
}
