// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/hepsrv"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/replay"
	"github.com/peker-cloud/aztarn/internal/synth"
)

const hepTestKey = "hep-integration-key"

// hepCalls generates a few answered calls and counts their SIP and RTCP
// packets, as the HEP sink sends them.
func hepCalls(seed uint64, start time.Time) (frames []synth.Frame, sip, rtcp int) {
	p := &synth.Profile{
		Seed: seed, CallMix: synth.CallMix{AnswerRatio: 1}, Duration: synth.Duration{Mu: 1, Sigma: 0.1, CapS: 2},
		Codecs: []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}}, Topology: synth.Topology{B2BUALegs: 1},
	}
	frames, _ = synth.Generate(p, synth.Options{Calls: 3, CPS: 3, Start: start})
	for _, f := range frames {
		pk, err := netpkt.Decode(netpkt.LinkEthernet, f.Data)
		if err != nil {
			continue
		}
		switch hep.PayloadType(pk.Payload) {
		case hep.TypeSIP:
			sip++
		case hep.TypeRTCP:
			rtcp++
		}
	}
	return frames, sip, rtcp
}

// sendHEP replays frames as HEP from a local address over a transport.
func sendHEP(ctx context.Context, t *testing.T, scheme, target, from, key string, node uint32, frames []synth.Frame, startAt time.Time, speed float64) {
	t.Helper()
	sink, err := replay.NewHEPSink(replay.HEPOptions{
		URL: scheme + "://" + target, NodeID: node, Password: key, StartAt: startAt,
		TLS: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the collector's internal CA certificate
		Dial: func(network, addr string) (net.Conn, error) {
			d := net.Dialer{Timeout: 5 * time.Second}
			if network == "udp" {
				d.LocalAddr = &net.UDPAddr{IP: net.ParseIP(from)}
			} else {
				d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(from)}
			}
			return d.Dial(network, addr)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	if _, err := replay.Run(ctx, replay.Synthetic(frames), sink, replay.Options{Speed: speed}); err != nil {
		t.Fatal(err)
	}
}

// listeningPorts returns the local ports of every listening TCP and UDP
// socket in the network namespace.
func listeningPorts(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("ss", "-lntuH").CombinedOutput()
	if err != nil {
		t.Fatalf("ss: %v: %s", err, out)
	}
	var ports []string
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) >= 5 {
			ports = append(ports, f[4][strings.LastIndexByte(f[4], ':')+1:])
		}
	}
	return ports
}

// User Story 2 scenarios 1–5 and SC-008 with real sockets, and a HEP node
// whose offset is estimated against a real agent node.
//
// Requirements: 002/FR-002, 002/FR-003, 002/FR-027, 002/FR-009
func TestCollectorHEP(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	for _, a := range []string{"192.0.2.5", "192.0.2.10", "198.51.100.3", "203.0.113.9"} {
		sh(t, "ip", "addr", "add", a+"/32", "dev", "lo")
	}
	sh(t, "ip", "link", "add", "hz0", "type", "veth", "peer", "name", "hz1")
	sh(t, "ip", "link", "set", "hz0", "up")
	sh(t, "ip", "link", "set", "hz1", "up")

	// Scenario 4: with no source configured, no HEP port is open.
	{
		cfg, path := testConfig(t, "")
		rt, err := New(cfg, path, &syncBuf{}, clock.Real())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- rt.Serve(ctx) }()
		<-rt.StartedC()
		own := []string{portOf(rt.Agents.Addr()), portOf(rt.Observe.Addr()), portOf(rt.API.Addr())}
		for _, p := range listeningPorts(t) {
			if !strings.Contains(strings.Join(own, " "), p) {
				t.Errorf("port %s open without HEP sources (collector ports %v)", p, own)
			}
		}
		cancel()
		<-done
	}

	keyFile := filepath.Join(t.TempDir(), "edge-proxy.key")
	if err := os.WriteFile(keyFile, []byte(hepTestKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, path := testConfig(t, `hep:
  listen: {udp: "192.0.2.5:9064", tcp: "192.0.2.5:9064", tls: "192.0.2.5:9065"}
  sources:
    - {name: edge-proxy, addresses: [192.0.2.10/32], node_ids: [2001, 2002], key_file: `+keyFile+`}
    - {name: old-pbx, addresses: [198.51.100.3/32], no_key: true}
clock: {min_confidence: 0.05}
`)
	cfg.Agents.ServerNames = []string{"collector.example.com"}
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	rt.Admin.Peer = func(net.Conn) (admin.Peer, error) { return admin.Peer{User: "root", Root: true, Group: true}, nil }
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
	ports := strings.Join(listeningPorts(t), " ")
	if !strings.Contains(ports, "9064") || !strings.Contains(ports, "9065") {
		t.Errorf("HEP listeners not open: %s", ports)
	}

	items := func(kind string) uint64 {
		return rt.Metrics.Counter("collector_ingest_items_total", kind, "hep").Value()
	}
	refused := func(r string) uint64 { return rt.Metrics.Counter("collector_hep_refused_total", r).Value() }
	unmatched := func() uint64 { return rt.Metrics.Counter("collector_drops_total", "unmatched_flow").Value() }

	// Scenarios 1 and SC-008: every message of a keyed source joins its
	// call over UDP, TCP and TLS.
	for i, tr := range []struct{ scheme, port string }{{"udp", "9064"}, {"tcp", "9064"}, {"tls", "9065"}} {
		frames, sip, rtcp := hepCalls(uint64(100+i), time.Now())
		s0, r0, u0 := items("sip"), items("rtcp"), unmatched()
		sendHEP(ctx, t, tr.scheme, "192.0.2.5:"+tr.port, "192.0.2.10", hepTestKey, 2001, frames, time.Time{}, 0)
		if !within(10*time.Second, func() bool { return items("sip")-s0 == uint64(sip) && items("rtcp")-r0 == uint64(rtcp) }) {
			t.Errorf("%s: %d of %d SIP and %d of %d RTCP messages joined", tr.scheme, items("sip")-s0, sip, items("rtcp")-r0, rtcp)
		}
		if unmatched() != u0 {
			t.Errorf("%s: RTCP reports without their call", tr.scheme)
		}
	}
	if st, _ := rt.Nodes.Get("edge-proxy/2001"); st.Auth != nodes.AuthHEPKey || st.Connection != nodes.Receiving {
		t.Errorf("keyed node %+v", st)
	}

	// Scenario 2: wrong key, unknown source and HEP v2 from a keyed source
	// are refused and counted; none is accepted.
	frames, sip, rtcp := hepCalls(200, time.Now())
	s0 := items("sip")
	sendHEP(ctx, t, "udp", "192.0.2.5:9064", "192.0.2.10", "not-the-key", 2001, frames, time.Time{}, 0)
	// A stream from an unknown source is closed at once.
	if c, err := (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("203.0.113.9")}}).Dial("tcp", "192.0.2.5:9064"); err != nil {
		t.Fatal(err)
	} else {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Error("stream from an unknown source kept open")
		}
		c.Close()
	}
	sendHEP(ctx, t, "udp", "192.0.2.5:9064", "203.0.113.9", hepTestKey, 2001, frames, time.Time{}, 0)
	v2 := func(src string, node uint32) {
		b, err := hep.EncodeV2(&hep.Packet{
			Version: 2, Proto: 17, Src: netip.MustParseAddr("192.0.2.10"), Dst: netip.MustParseAddr("198.51.100.20"), SrcPort: 5060, DstPort: 5060,
			Time: time.Now(), NodeID: node, Payload: []byte("OPTIONS sip:ping@example.com SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-v2\r\n" +
				"From: <sip:a@example.com>;tag=1\r\nTo: <sip:ping@example.com>\r\nCall-ID: v2-" + src + "@example.com\r\nCSeq: 1 OPTIONS\r\nContent-Length: 0\r\n\r\n"),
		})
		if err != nil {
			t.Fatal(err)
		}
		c, err := (&net.Dialer{LocalAddr: &net.UDPAddr{IP: net.ParseIP(src)}}).Dial("udp", "192.0.2.5:9064")
		if err != nil {
			t.Fatal(err)
		}
		c.Write(b)
		c.Close()
	}
	v2("192.0.2.10", 2001)
	want := uint64(sip + rtcp)
	if !within(10*time.Second, func() bool {
		return refused(hepsrv.ReasonWrongKey) == want && refused(hepsrv.ReasonUnknownSource) >= want+1 && refused(hepsrv.ReasonV2NeedsNoKey) == 1
	}) {
		t.Errorf("refusals: wrong key %d of %d, unknown source %d, keyed v2 %d", refused(hepsrv.ReasonWrongKey), want,
			refused(hepsrv.ReasonUnknownSource), refused(hepsrv.ReasonV2NeedsNoKey))
	}
	if items("sip") != s0 {
		t.Errorf("%d refused messages accepted", items("sip")-s0)
	}

	// Scenario 3: a no_key source sends HEP v2; it is accepted and shown as
	// unauthenticated.
	v2("198.51.100.3", 7)
	if !within(10*time.Second, func() bool { st, ok := rt.Nodes.Get("old-pbx/7"); return ok && st.LastDataAt.After(time.Time{}) }) {
		t.Fatal("no_key HEP v2 not accepted")
	}
	if st, _ := rt.Nodes.Get("old-pbx/7"); st.Auth != nodes.AuthNone {
		t.Errorf("no_key node auth %q", st.Auth)
	}
	var shown bool
	for _, h := range rt.StatusView().HEP {
		shown = shown || h.Name == "old-pbx/7" && h.Auth == nodes.AuthNone
	}
	if !shown {
		t.Error("no_key node not in the status view as unauthenticated")
	}

	// Scenario 5: a HEP node 300 ms ahead of a real agent that sees the
	// same calls is estimated against it, with a confidence.
	addr := rt.Agents.Addr().String()
	reply, err := admin.Query(ctx, cfg.Admin.Socket, admin.Request{Cmd: admin.CmdTokenCreate, Node: "edge-a", Address: addr})
	if err != nil {
		t.Fatal(err)
	}
	var tr admin.TokenReply
	_ = json.Unmarshal(reply, &tr)
	startAgent(t, addr, tr.Token, "hz1")
	if !within(40*time.Second, func() bool {
		st, _ := rt.Nodes.Get("edge-a")
		return st.Clock != nil && st.Clock.Source == string(clockcorr.Measured)
	}) {
		t.Fatal("agent not connected with a measured offset")
	}
	const ahead = 300 * time.Millisecond
	frames, _, _ = hepCalls(300, time.Now())
	var wg sync.WaitGroup
	start := time.Now()
	wg.Go(func() {
		sink, err := replay.NewIfaceSink("hz0")
		if err != nil {
			t.Error(err)
			return
		}
		defer sink.Close()
		if _, err := replay.Run(ctx, replay.Synthetic(frames), sink, replay.Options{Speed: 1}); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		sendHEP(ctx, t, "udp", "192.0.2.5:9064", "192.0.2.10", hepTestKey, 2002, frames, start.Add(ahead), 1)
	})
	wg.Wait()
	var st nodes.Status
	if !within(20*time.Second, func() bool {
		st, _ = rt.Nodes.Get("edge-proxy/2002")
		return st.Clock != nil && st.Clock.Source == string(clockcorr.Estimated)
	}) {
		t.Fatalf("HEP node clock %+v", st.Clock)
	}
	off := time.Duration(st.Clock.OffsetNS)
	if st.Clock.EstimatedAgainst != "edge-a" || st.Clock.Confidence <= 0 || off < ahead-100*time.Millisecond || off > ahead+100*time.Millisecond {
		t.Errorf("estimate %+v (%v), want about %v against edge-a", st.Clock, off, ahead)
	}
}

func portOf(a net.Addr) string { return a.String()[strings.LastIndexByte(a.String(), ':')+1:] }
