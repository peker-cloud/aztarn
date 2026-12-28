// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"bytes"
	"net/netip"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/correlation"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Requirements: 002/FR-021
func TestCorrelatorSummaries(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	if len(e.sums.got) != 1 || e.sums.got[0].Phase != PhaseStart {
		t.Fatalf("start: %+v", e.sums.got)
	}
	s := e.sums.got[0]
	if s.Leg.CallID != callID || len(s.Leg.Nodes) != 1 || s.Leg.Start == 0 || len(s.Leg.Invites) != 1 {
		t.Errorf("start summary %+v", s)
	}
	// Several changes within a second give one change summary.
	e.flow("node-a", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 1)
	e.sh.Handle(ingest.FromFingerprint("node-a", &agentv1.Fingerprint{Key: key("192.0.2.10:4000", "203.0.113.20:5000"), Hashes: []uint64{1, 2}}))
	e.flow("node-b", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 1)
	e.clk.Advance(TickEvery)
	e.sh.Tick(e.clk.Now())
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	if len(e.sums.got) != 2 || e.sums.got[1].Phase != PhaseChange || len(e.sums.got[1].Leg.Flows) != 2 || len(e.sums.got[1].Leg.Prints) != 1 || len(e.sums.got[1].Leg.Nodes) != 2 {
		t.Fatalf("change: %+v", e.sums.got)
	}
	e.sh.CloseCall(c, "bye", e.clk.Now())
	if len(e.sums.got) != 3 || e.sums.got[2].Phase != PhaseClose {
		t.Errorf("close: %+v", e.sums.got)
	}
	NopCorrelator{}.Summary(s) // the default does nothing
}

// The payloads of a stream that had already started are compared and
// forgotten; the moment of the first one is that of the collector.
//
// Requirements: 007/FR-011, 007/FR-015
func TestPrintsOfAStream(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	at := func(tms int64) int64 { return t0.UnixNano() + tms*ms }
	k := key("192.0.2.10:4000", "203.0.113.20:5000")
	e.flow("node-a", callID, k, 1)
	e.sh.Handle(ingest.FromFingerprint("node-a", &agentv1.Fingerprint{Key: k, Hashes: []uint64{1}, FirstNs: at(700), NotLookedAt: 3}))
	e.sh.Handle(ingest.FromFingerprint("node-a", &agentv1.Fingerprint{Key: k, Hashes: []uint64{2}, FirstNs: at(900), InProgress: true}))
	e.sh.Handle(ingest.FromFingerprint("node-a", &agentv1.Fingerprint{Key: k, Hashes: []uint64{3}})) // an earlier version
	src, dst := netip.MustParseAddrPort("192.0.2.10:4000"), netip.MustParseAddrPort("203.0.113.20:5000")
	want := []correlation.Print{
		{Node: "node-a", Src: src, Dst: dst, Hashes: []uint64{1}, First: at(700), Uncorrected: true, NotLookedAt: 3},
		{Node: "node-a", Src: src, Dst: dst, Hashes: []uint64{2}, First: at(900), Uncorrected: true, InProgress: true},
		{Node: "node-a", Src: src, Dst: dst, Hashes: []uint64{3}},
	}
	if l := e.last("media"); !reflect.DeepEqual(l.Prints, want) {
		t.Errorf("%+v", l.Prints)
	}
	if len(c.Fingerprints) != 2 {
		t.Errorf("%d fingerprints kept", len(c.Fingerprints))
	}
}

// last handles what is due and returns the last summary, which has to be a
// new one.
func (e *env) last(name string) correlation.Leg {
	e.t.Helper()
	n := len(e.sums.got)
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	if len(e.sums.got) != n+1 {
		e.t.Fatalf("%s: %d new summaries", name, len(e.sums.got)-n)
	}
	return e.sums.got[n].Leg
}

func (e *env) quiet(name string) {
	e.t.Helper()
	n := len(e.sums.got)
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	if len(e.sums.got) != n {
		e.t.Errorf("%s: a summary without news", name)
	}
}

// What correlation compares is told while the call goes on, whatever saw it.
//
// Requirements: 007/FR-001, 007/FR-013
func TestSummaryOfEachMoment(t *testing.T) {
	for _, source := range []ingest.Source{ingest.SourceAgent, ingest.SourceHEP} {
		e := newEnv(t)
		at := func(tms int64) int64 { return t0.UnixNano() + tms*ms }
		send := func(tms int64, src, dst netip.AddrPort, raw []byte) {
			t.Helper()
			it, err := ingest.NewSIP(source, "node-a", at(tms), src, dst, agentv1.Transport_TRANSPORT_UDP, raw)
			if err != nil {
				t.Fatal(err)
			}
			e.sh.Handle(it)
		}
		invite := msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "a", sdp: "192.0.2.10:4000", extra: "X-CID: 7\r\n"}
		send(0, alice, bob, invite.raw())
		l := e.sums.got[0].Leg
		if l.Start != at(0) || l.Src != alice || l.Dst != bob || l.End+l.Ringing+l.Answer+l.Refer != 0 || !bytes.Contains(l.Invites[0].Raw, []byte("X-CID: 7")) || l.Invites[0].Seq != 1 {
			t.Errorf("start: %+v", l)
		}

		send(10, bob, alice, msg{status: 401, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "a", toTag: "c"}.raw())
		if l = e.last("challenge"); l.End != at(10) {
			t.Errorf("refused: %+v", l)
		}
		invite.cseq, invite.branch = 2, "2"
		send(20, alice, bob, invite.raw())
		if l = e.last("second INVITE"); l.End != 0 || len(l.Invites) != 1 || l.Invites[0].Seq != 3 {
			t.Errorf("again: end %d, %+v", l.End, l.Invites)
		}
		send(100, bob, alice, msg{status: 180, cseq: 2, cseqMethod: "INVITE", branch: "2", fromTag: "a", toTag: "b"}.raw())
		send(150, bob, alice, msg{status: 183, cseq: 2, cseqMethod: "INVITE", branch: "2", fromTag: "a", toTag: "b"}.raw())
		if l = e.last("ringing"); l.Ringing != at(100) || !slices.Contains(l.Dialogs, correlation.Tags{From: "a", To: "b"}) {
			t.Errorf("ringing: %+v", l)
		}
		ok := msg{status: 200, cseq: 2, cseqMethod: "INVITE", branch: "2", fromTag: "a", toTag: "b", sdp: "203.0.113.20:5000"}
		send(900, bob, alice, bytes.Replace(ok.raw(), []byte("RTP/AVP"), []byte("RTP/SAVP"), 1))
		if l = e.last("answer"); l.Answer != at(900) {
			t.Errorf("answer: %+v", l)
		}
		send(910, alice, bob, msg{req: "ACK", cseq: 2, branch: "3", fromTag: "a", toTag: "b"}.raw())
		e.quiet("an ACK")

		snap := func(src, dst string) {
			f := &agentv1.FlowSnapshot{Key: key(src, dst), CallId: []byte(callID), Stats: &agentv1.RtpStats{Packets: 5, PayloadType: 0}}
			it, err := ingest.FromFlowSnapshot("node-a", f)
			if err != nil {
				t.Fatal(err)
			}
			it.Source = source
			e.sh.Handle(it)
		}
		snap("192.0.2.10:4000", "203.0.113.20:5000")
		snap("203.0.113.20:5000", "192.0.2.10:4000")
		l = e.last("media")
		want := []correlation.Flow{
			{Node: "node-a", Src: netip.MustParseAddrPort("192.0.2.10:4000"), Dst: netip.MustParseAddrPort("203.0.113.20:5000"), Codec: "PCMU", Encrypted: true},
			{Node: "node-a", Src: netip.MustParseAddrPort("203.0.113.20:5000"), Dst: netip.MustParseAddrPort("192.0.2.10:4000"), Codec: "PCMU", Encrypted: true},
		}
		if !reflect.DeepEqual(l.Flows, want) {
			t.Errorf("flows %+v", l.Flows)
		}
		snap("192.0.2.10:4000", "203.0.113.20:5000")
		e.quiet("more packets")

		send(5000, alice, bob, msg{req: "REFER", cseq: 3, branch: "4", fromTag: "a", toTag: "b", extra: "Refer-To: <sip:5550003@example.org>\r\n"}.raw())
		if l = e.last("REFER"); l.Refer != at(5000) || l.End != 0 {
			t.Errorf("REFER: %+v", l)
		}
		send(6000, alice, bob, msg{req: "BYE", cseq: 4, branch: "5", fromTag: "a", toTag: "b"}.raw())
		if l = e.last("BYE"); l.End != at(6000) || l.Closed {
			t.Errorf("BYE: %+v", l)
		}
		send(6010, bob, alice, msg{status: 200, cseq: 4, cseqMethod: "BYE", branch: "5", fromTag: "a", toTag: "b"}.raw())
		e.quiet("the answer to it")
		e.clk.Advance(time.Minute)
		e.sh.Tick(e.clk.Now())
		if s := e.sums.got[len(e.sums.got)-1]; s.Phase != PhaseClose || !s.Leg.Closed || s.Leg.Discarded || s.Leg.End != at(6000) || !s.At.Equal(e.clk.Now()) {
			t.Errorf("close: %+v", s)
		}
	}
}
