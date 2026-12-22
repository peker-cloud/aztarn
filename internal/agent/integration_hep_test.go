// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/status"
	"github.com/peker-cloud/aztarn/internal/hep"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// hepStub is a HEP decoder stub on TCP: it decodes every packet it
// receives.
type hepStub struct {
	ln      net.Listener
	mu      sync.Mutex
	packets []*hep.Packet
	bad     int
}

func newHEPStub(t *testing.T) *hepStub {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &hepStub{ln: ln}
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

func (s *hepStub) serve(c net.Conn) {
	defer c.Close()
	for {
		hdr := make([]byte, 6)
		if _, err := io.ReadFull(c, hdr); err != nil {
			return
		}
		b := make([]byte, max(6, int(binary.BigEndian.Uint16(hdr[4:]))))
		copy(b, hdr)
		if _, err := io.ReadFull(c, b[6:]); err != nil {
			return
		}
		p, err := hep.Decode(b)
		s.mu.Lock()
		if err != nil {
			s.bad++
		} else {
			s.packets = append(s.packets, p)
		}
		s.mu.Unlock()
	}
}

func (s *hepStub) count(typ uint8) (n int, corr int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.packets {
		if p.Type == typ {
			n++
			if p.CorrelationID != "" {
				corr++
			}
		}
	}
	return n, corr
}

// offlineCounts returns the SIP messages and RTCP reports of the offline
// pipeline's batches (what the collector receives), and the SIP packets
// it measured (what HEP receives: every parsed message, forwarded or
// summarized).
func offlineCounts(t *testing.T, tr *traffic) (sip, rtcp, sipPackets int) {
	t.Helper()
	for e := tr.offline.Next(); e != nil; e = tr.offline.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			t.Fatal(err)
		}
		sip += len(b.SipMessages)
		rtcp += len(b.RtcpReports)
	}
	for _, s := range tr.reg.Snapshot() {
		if s.Name == "packets_total" && slices.Contains(s.Labels, metrics.Label{Name: "type", Value: "sip"}) {
			sipPackets += int(s.Value)
		}
	}
	return sip, rtcp, sipPackets
}

func agentStatus(t *testing.T, sock string) *status.Snapshot {
	t.Helper()
	b, err := status.Query(context.Background(), sock, status.CmdStatus)
	if err != nil {
		t.Fatal(err)
	}
	var s status.Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

const hepTrafficYAML = "collector:\n  addresses: [\"192.0.2.1:4433\"]\ncapture:\n  interfaces: [%s]\n  rtp:\n    port_ranges: [\"10000-60000\"]\n"

// A HEP destination receives every SIP message and RTCP report with the
// right chunks, while the collector receives the same batches as without
// it.
//
// Requirements: 001/FR-021
func TestAgentHEPDelivery(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	veth(t, "hd0", "hd1")
	stub := newHEPStub(t)
	srv := enrolltest.New(t)
	agent := startAgent(t, srv, "hd1", fmt.Sprintf(`hep:
  destinations:
    - name: homer
      address: %s
      transport: tcp
      node_id: 2001
      password: hep-secret
`, stub.ln.Addr()))
	tr := playTraffic(t, context.Background(), fmt.Sprintf(hepTrafficYAML, "hd1"), "hd0", 2, 15*time.Second)
	waitQuiet(srv, 3*time.Second)
	agent.stop()

	wantSIP, wantRTCP, wantHEP := offlineCounts(t, tr)
	var received []*agentv1.Batch
	srv.Snapshot(func(s *enrolltest.Server) { received = append(received, s.Received...) })
	if sip, dropped, _ := sipCount(received); sip != uint64(wantSIP) || dropped != 0 {
		t.Errorf("collector: %d SIP (dropped %d), offline %d", sip, dropped, wantSIP)
	}
	gotSIP, _ := stub.count(hep.TypeSIP)
	gotRTCP, corr := stub.count(hep.TypeRTCP)
	if gotSIP != wantHEP || gotRTCP != wantRTCP || wantRTCP == 0 || corr != gotRTCP || stub.bad != 0 {
		t.Errorf("HEP: %d SIP, %d RTCP (%d with Call-ID), %d undecodable; offline %d SIP packets, %d RTCP", gotSIP, gotRTCP, corr, stub.bad, wantHEP, wantRTCP)
	}
	stub.mu.Lock()
	for _, p := range stub.packets {
		if p.NodeID != 2001 || p.AuthKey != "hep-secret" || p.Proto != 17 || p.Time.IsZero() || !p.Src.IsValid() {
			t.Errorf("chunks: node %d auth %q proto %d time %v src %v", p.NodeID, p.AuthKey, p.Proto, p.Time, p.Src)
			break
		}
	}
	stub.mu.Unlock()
	t.Logf("%d frames: %d SIP and %d RTCP over HEP", tr.frames, gotSIP, gotRTCP)
}

// With the HEP destination down, HEP drops with its own counters and the
// collector still receives every batch.
//
// Requirements: 001/FR-021
func TestAgentHEPDestinationDown(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	veth(t, "hx0", "hx1")
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	down := ln.Addr().String()
	ln.Close() // nothing listens: refused
	srv := enrolltest.New(t)
	agent := startAgent(t, srv, "hx1", fmt.Sprintf(`hep:
  destinations:
    - name: homer
      address: %s
      transport: tcp
      node_id: 2001
      queue_bytes: 4KiB
`, down))
	tr := playTraffic(t, context.Background(), fmt.Sprintf(hepTrafficYAML, "hx1"), "hx0", 2, 15*time.Second)
	waitQuiet(srv, 3*time.Second)
	s := agentStatus(t, agent.sock)
	agent.stop()

	if len(s.HEP) != 1 || s.HEP[0].State == "connected" || s.HEP[0].Sent != 0 || s.HEP[0].Dropped == 0 || s.HEP[0].Errors == 0 {
		t.Errorf("HEP status %+v", s.HEP)
	}
	if s.Connection.State != "connected" {
		t.Errorf("primary connection %q", s.Connection.State)
	}
	wantSIP, _, _ := offlineCounts(t, tr)
	var received []*agentv1.Batch
	srv.Snapshot(func(s *enrolltest.Server) { received = append(received, s.Received...) })
	sip, dropped, seqs := sipCount(received)
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			t.Fatalf("sequence %d after %d", seqs[i], seqs[i-1])
		}
	}
	if sip != uint64(wantSIP) || dropped != 0 {
		t.Errorf("collector: %d SIP (dropped %d), offline %d", sip, dropped, wantSIP)
	}
	t.Logf("HEP down: dropped %d, errors %d; collector %d SIP in %d batches", s.HEP[0].Dropped, s.HEP[0].Errors, sip, len(seqs))
}
