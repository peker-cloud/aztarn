// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

const callID = "a84b4c76e66710@example.com"

func ep(s string) *agentv1.Endpoint {
	a := netip.MustParseAddrPort(s)
	return &agentv1.Endpoint{Ip: a.Addr().AsSlice(), Port: uint32(a.Port())}
}

func key(src, dst string) *agentv1.FlowKey { return &agentv1.FlowKey{Src: ep(src), Dst: ep(dst)} }

// answered sets up a call whose offer is 192.0.2.10:4000 and answer
// 203.0.113.20:5000.
func answered(e *env) *Call {
	inv := invite
	inv.sdp = "192.0.2.10:4000"
	e.send("node-a", 0, alice, bob, inv)
	ok := resp(200, "t1")
	ok.sdp = "203.0.113.20:5000"
	e.send("node-a", 900, bob, alice, ok)
	return e.call()
}

func (e *env) flow(node, cid string, k *agentv1.FlowKey, packets uint64) {
	e.t.Helper()
	it, err := ingest.FromFlowSnapshot(node, &agentv1.FlowSnapshot{Key: k, CallId: []byte(cid), Stats: &agentv1.RtpStats{Packets: packets}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.sh.Handle(it)
}

// Requirements: 002/FR-006
func TestFlowsFromTwoNodes(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	if want := []netip.AddrPort{netip.MustParseAddrPort("192.0.2.10:4000"), netip.MustParseAddrPort("203.0.113.20:5000")}; !slices.Equal(sorted(c.Media), want) {
		t.Fatalf("media %v", c.Media)
	}
	if sh, ok := e.flows.Lookup(ingest.FlowKey{Dst: netip.MustParseAddrPort("203.0.113.20:5000")}); !ok || sh != 0 {
		t.Error("announced endpoint not in the flow index")
	}
	e.flow("node-a", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 10)
	e.flow("node-b", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 9)
	e.flow("node-b", "", key("203.0.113.20:5000", "192.0.2.10:4000"), 8)      // by SDP endpoint
	e.flow("node-a", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 20) // update
	if len(c.Flows) != 3 || c.Flows[0].Snapshot.GetStats().GetPackets() != 20 {
		t.Errorf("%d flows", len(c.Flows))
	}
	if got := counters(c); got["packets"] != uint64(37) {
		t.Errorf("counters %v", got)
	}
	e.flow("node-a", "", key("198.51.100.9:7000", "198.51.100.8:7002"), 1)
	if e.drops(ingest.ReasonUnmatchedFlow) != 1 {
		t.Error("unknown flow not counted")
	}
	e.sh.cfg.Limits.FlowsPerCall = 3
	e.flow("node-c", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 1)
	if len(c.Flows) != 3 || e.drops(ReasonFlowsCap) != 1 {
		t.Error("flows cap")
	}
}

func sorted(s []netip.AddrPort) []netip.AddrPort {
	out := slices.Clone(s)
	slices.SortFunc(out, func(a, b netip.AddrPort) int { return a.Compare(b) })
	return out
}

// Requirements: 002/FR-006
func TestRTCPJoins(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	rtcp := func(cid string, src, dst string) {
		it, err := ingest.FromRTCP(ingest.SourceAgent, "node-a", ingest.RTCPBinary, &agentv1.RtcpReport{TsNs: t0.UnixNano() + 2000*ms, Src: ep(src), Dst: ep(dst), CallId: []byte(cid)})
		if err != nil {
			t.Fatal(err)
		}
		e.sh.Handle(it)
	}
	rtcp(callID, "192.0.2.10:4001", "203.0.113.20:5001")
	rtcp("", "203.0.113.20:5001", "192.0.2.10:4001") // by flow key (RTCP port − 1)
	rtcp("", "198.51.100.9:7001", "198.51.100.8:7003")
	if len(c.RTCP) != 2 || e.drops(ingest.ReasonUnmatchedFlow) != 1 {
		t.Errorf("%d reports", len(c.RTCP))
	}
}

// Requirements: 002/FR-006
func TestReinviteMovesMedia(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	re := msg{req: "INVITE", cseq: 2, branch: "b7", fromTag: "f1", toTag: "t1", sdp: "192.0.2.10:4100"}
	e.send("node-a", 3000, alice, bob, re)
	if slices.Contains(c.Media, netip.MustParseAddrPort("192.0.2.10:4000")) || !slices.Contains(c.Media, netip.MustParseAddrPort("192.0.2.10:4100")) {
		t.Errorf("media %v", c.Media)
	}
	if _, ok := e.flows.Lookup(ingest.FlowKey{Dst: netip.MustParseAddrPort("192.0.2.10:4000")}); ok {
		t.Error("old endpoint still routed")
	}
	e.sh.CloseCall(c, "bye", e.clk.Now())
	if e.flows.Len() != 0 {
		t.Errorf("%d endpoints left after close", e.flows.Len())
	}
}
