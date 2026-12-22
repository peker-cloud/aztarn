// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

type recLate struct{ closed []string }

func (l *recLate) Closed(c *Call, _ time.Time) { l.closed = append(l.closed, c.CallID) }
func (l *recLate) Message(*ingest.Item, int64, clockcorr.Record, time.Time) bool {
	return false
}

func info(cseq uint32, extra string) msg {
	return msg{req: "INFO", cseq: cseq, branch: "i" + strconv.Itoa(int(cseq)), fromTag: "f", toTag: "t", extra: extra}
}

// `Active call.hops`: beyond the cap messages are counted by method, and
// the call still follows its dialog: a BYE that is not kept ends it.
//
// Requirements: 002/FR-014
func TestHopsCap(t *testing.T) {
	e := newEnv(t)
	e.sh.cfg.Limits.HopsPerCall = 10
	e.invite("")
	e.answer("") // 4 hops
	for i := range 20 {
		e.send("a", 100+int64(i), alice, bob, info(uint32(10+i), ""))
	}
	c := e.call()
	if len(c.Hops) != 10 || c.Overflow["INFO"] != 14 || e.drops(ReasonHopsCap) != 14 {
		t.Fatalf("%d hops, overflow %v, %d drops", len(c.Hops), c.Overflow, e.drops(ReasonHopsCap))
	}
	e.send("a", 5000, alice, bob, msg{req: "BYE", cseq: 90, branch: "bye", fromTag: "f", toTag: "t"})
	if c.State != Terminating || c.Overflow["BYE"] != 1 || len(c.Hops) != 10 || c.LastNS != t0.UnixNano()+5000*ms {
		t.Errorf("state %s, overflow %v, last %d", c.State, c.Overflow, c.LastNS)
	}
	e.expectClose(32*time.Second, CloseBye)
}

// `Active call.raw_bytes` covers every kept copy of a message, also the
// copies other nodes captured.
//
// Requirements: 002/FR-014
func TestRawBytesCap(t *testing.T) {
	e := newEnv(t)
	e.invite("")
	one := e.call().RawBytes
	e.send("b", 5, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f"})
	c := e.call()
	if len(c.Hops) != 1 || len(c.Hops[0].Observations) != 2 || c.RawBytes != 2*one {
		t.Fatalf("%d hops, %d raw bytes for two copies of %d", len(c.Hops), c.RawBytes, one)
	}
	e.sh.cfg.Limits.RawBytesPerCall = 2*one + 10
	e.send("c", 6, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f"})
	e.send("a", 20, bob, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
	if c.RawBytes != 2*one || len(c.Hops) != 1 || c.Overflow["INVITE"] != 2 || e.drops(ReasonHopsCap) != 2 || c.State != Early {
		t.Errorf("%d raw bytes, %d hops, overflow %v, state %s", c.RawBytes, len(c.Hops), c.Overflow, c.State)
	}
}

// `Active call.flows`, `Active call.rtcp` and `Active call.dialogs`.
//
// Requirements: 002/FR-014
func TestFlowsRTCPDialogsCaps(t *testing.T) {
	e := newEnv(t)
	e.sh.cfg.Limits.FlowsPerCall, e.sh.cfg.Limits.RTCPPerCall, e.sh.cfg.Limits.DialogsPerCall = 3, 4, 2
	e.invite("")
	id := []byte("a84b4c76e66710@example.com")
	ep := func(port int) *agentv1.Endpoint {
		return &agentv1.Endpoint{Ip: netip.MustParseAddr("192.0.2.10").AsSlice(), Port: uint32(port)}
	}
	for i := range 5 {
		key := &agentv1.FlowKey{Src: ep(20000 + 2*i), Dst: ep(30000 + 2*i)}
		f, err := ingest.FromFlowSnapshot("a", &agentv1.FlowSnapshot{CallId: id, Key: key})
		if err != nil {
			t.Fatal(err)
		}
		e.sh.Handle(f)
		r, err := ingest.FromRTCP(ingest.SourceAgent, "a", ingest.RTCPBinary, &agentv1.RtcpReport{CallId: id, TsNs: t0.UnixNano() + int64(i), Src: ep(20001), Dst: ep(30001)})
		if err != nil {
			t.Fatal(err)
		}
		e.sh.Handle(r)
		e.send("a", 10+int64(i), bob, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t" + strconv.Itoa(i)})
	}
	c := e.call()
	if len(c.Flows) != 3 || e.drops(ReasonFlowsCap) != 2 {
		t.Errorf("%d flows, %d drops", len(c.Flows), e.drops(ReasonFlowsCap))
	}
	if len(c.RTCP) != 4 || e.drops(ReasonRTCPCap) != 1 {
		t.Errorf("%d reports, %d drops", len(c.RTCP), e.drops(ReasonRTCPCap))
	}
	if len(c.Dialogs) != 2 || e.drops(ReasonDialogsCap) != 3 {
		t.Errorf("%d dialogs, %d drops", len(c.Dialogs), e.drops(ReasonDialogsCap))
	}
}

// Dialog close records and fingerprints are bounded too.
//
// Requirements: 002/FR-014
func TestEvidenceCaps(t *testing.T) {
	e := newEnv(t)
	e.send("a", 0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", sdp: "192.0.2.10:40000"})
	c := e.call()
	for range MaxCloses + 3 {
		it, err := ingest.FromDialogClose("a", &agentv1.DialogClose{CallId: []byte(c.CallID), ClosedAtNs: t0.UnixNano()})
		if err != nil {
			t.Fatal(err)
		}
		e.sh.Handle(it)
	}
	key := &agentv1.FlowKey{
		Src: &agentv1.Endpoint{Ip: []byte{203, 0, 113, 20}, Port: 50000}, Dst: &agentv1.Endpoint{Ip: []byte{192, 0, 2, 10}, Port: 40000},
	}
	for range MaxFingerprints + 2 {
		e.sh.Handle(ingest.FromFingerprint("a", &agentv1.Fingerprint{Key: key}))
	}
	if len(c.Closes) != MaxCloses || e.drops(ReasonClosesCap) != 3 {
		t.Errorf("%d close records, %d drops", len(c.Closes), e.drops(ReasonClosesCap))
	}
	if len(c.Fingerprints) != MaxFingerprints || e.drops(ReasonFingerprintsCap) != 2 {
		t.Errorf("%d fingerprints, %d drops", len(c.Fingerprints), e.drops(ReasonFingerprintsCap))
	}
}
