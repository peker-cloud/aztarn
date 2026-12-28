// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
)

var invite = msg{req: "INVITE", cseq: 1, branch: "b1", fromTag: "f1"}

func resp(status int, toTag string) msg {
	return msg{status: status, cseq: 1, cseqMethod: "INVITE", branch: "b1", fromTag: "f1", toTag: toTag}
}

// Requirements: 002/FR-005
func TestStateEnum(t *testing.T) {
	for _, s := range []string{"trying", "early", "confirmed", "terminating", "failed", "closed"} {
		if _, err := ParseState(s); err != nil {
			t.Error(err)
		}
	}
	if _, err := ParseState("ok"); err == nil {
		t.Error("unknown state accepted")
	}
}

// Requirements: 002/FR-005
func TestBasicCallStates(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	c := e.call()
	if c.State != Trying || c.Partial || len(c.UUID.String()) != 36 {
		t.Fatalf("after INVITE: %+v", c)
	}
	e.send("node-a", 10, bob, alice, resp(100, ""))
	e.send("node-a", 20, bob, alice, resp(180, "t1"))
	if c.State != Early {
		t.Errorf("after 180: %s", c.State)
	}
	e.send("node-a", 900, bob, alice, resp(200, "t1"))
	if c.State != Confirmed || c.AnsweredNS == 0 {
		t.Errorf("after 200: %s", c.State)
	}
	e.send("node-a", 910, alice, bob, msg{req: "ACK", cseq: 1, branch: "b2", fromTag: "f1", toTag: "t1"})
	e.send("node-a", 5000, alice, bob, msg{req: "BYE", cseq: 2, branch: "b3", fromTag: "f1", toTag: "t1"})
	if c.State != Terminating || len(c.Dialogs) != 1 || c.Dialogs[0].State != Terminating {
		t.Errorf("after BYE: %s %+v", c.State, c.Dialogs)
	}
	e.sh.CloseCall(c, "bye", e.clk.Now())
	if c.State != Closed || e.sh.Len() != 0 || e.index.Part(0).Len() != 0 {
		t.Errorf("after close: %s", c.State)
	}
	for i, h := range c.Hops {
		if h.Seq != uint32(i+1) {
			t.Errorf("hop %d has seq %d", i, h.Seq)
		}
	}
}

// Requirements: 002/FR-005
func TestForkedInvite(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, proxy, invite)
	e.send("node-a", 20, proxy, alice, resp(180, "t1"))
	e.send("node-a", 25, proxy, alice, resp(180, "t2"))
	e.send("node-a", 25, proxy, alice, resp(183, "t3"))
	e.send("node-a", 900, proxy, alice, resp(200, "t2"))
	c := e.call()
	if len(c.Dialogs) != 3 || c.State != Confirmed {
		t.Fatalf("%d dialogs, state %s", len(c.Dialogs), c.State)
	}
	confirmed := 0
	for _, d := range c.Dialogs {
		if d.State == Confirmed {
			confirmed++
			if d.ToTag != "t2" {
				t.Errorf("confirmed dialog %s", d.ToTag)
			}
		}
	}
	if confirmed != 1 {
		t.Errorf("%d confirmed dialogs", confirmed)
	}
}

// Requirements: 002/FR-005
func TestDialogsCap(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, proxy, invite)
	for i := range 20 {
		e.send("node-a", int64(10+i), proxy, alice, resp(180, fmt.Sprintf("t%d", i)))
	}
	if c := e.call(); len(c.Dialogs) != 16 || e.drops(ReasonDialogsCap) != 4 {
		t.Errorf("%d dialogs, %d drops", len(c.Dialogs), e.drops(ReasonDialogsCap))
	}
}

// The final status and the reason of an answered call are those of the 2xx
// and of its BYE, whatever other branches of the fork say before or after.
//
// Requirements: 002/FR-005, 003/FR-002
func TestFinalStatusOfAnAnsweredCall(t *testing.T) {
	const elsewhere, failed, clearing = "Reason: SIP;cause=200;text=\"Call completed elsewhere\"\r\n", "Reason: Q.850;cause=38\r\n", "Reason: Q.850;cause=16\r\n"
	branch := func(m msg, id string) msg { m.branch = id; return m }
	extra := func(m msg, lines string) msg { m.extra = lines; return m }
	e := newEnv(t)
	e.send("node-a", 0, alice, proxy, invite)
	e.send("node-a", 100, proxy, alice, extra(branch(resp(503, "t0"), "b2"), failed))
	if c := e.call(); c.FinalStatus != 503 || !strings.Contains(c.Reason, "38") {
		t.Errorf("before the answer: %d %q", c.FinalStatus, c.Reason)
	}
	e.send("node-a", 900, proxy, alice, resp(200, "t2"))
	e.send("node-a", 901, proxy, bob, msg{req: "CANCEL", cseq: 1, branch: "b3", fromTag: "f1", extra: elsewhere})
	e.send("node-a", 903, bob, proxy, extra(branch(resp(487, "t1"), "b3"), elsewhere))
	if c := e.call(); c.FinalStatus != 200 || c.Reason != "" || c.State != Confirmed {
		t.Errorf("answered: %d %q, state %s", c.FinalStatus, c.Reason, c.State)
	}
	e.send("node-a", 5000, alice, proxy, msg{req: "BYE", cseq: 2, branch: "b9", fromTag: "f1", toTag: "t2", extra: clearing})
	if c := e.call(); c.FinalStatus != 200 || !strings.Contains(c.Reason, "16") {
		t.Errorf("ended: %d %q", c.FinalStatus, c.Reason)
	}
}

// Requirements: 002/FR-005
func TestCancelRace(t *testing.T) {
	// The 200 crosses the CANCEL: the call is confirmed and the 487 that
	// follows does not undo it.
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-a", 20, bob, alice, resp(180, "t1"))
	e.send("node-a", 500, alice, bob, msg{req: "CANCEL", cseq: 1, branch: "b1", fromTag: "f1"})
	e.send("node-a", 501, bob, alice, resp(200, "t1"))
	e.send("node-a", 502, bob, alice, msg{status: 200, cseq: 1, cseqMethod: "CANCEL", branch: "b1", fromTag: "f1"})
	e.send("node-a", 503, bob, alice, resp(487, "t1"))
	if c := e.call(); c.State != Confirmed {
		t.Errorf("state %s", c.State)
	}
	// Without the race the call fails.
	e2 := newEnv(t)
	e2.send("node-a", 0, alice, bob, invite)
	e2.send("node-a", 500, alice, bob, msg{req: "CANCEL", cseq: 1, branch: "b1", fromTag: "f1"})
	e2.send("node-a", 503, bob, alice, resp(487, "t1"))
	if c := e2.call(); c.State != Failed {
		t.Errorf("cancelled: %s", c.State)
	}
}

// Requirements: 002/FR-005
func TestRedirectAndChallenge(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-a", 10, bob, alice, resp(401, "t9"))
	c := e.call()
	if c.State != Failed {
		t.Fatalf("after 401: %s", c.State)
	}
	// A new INVITE with a higher CSeq, same Call-ID: the call starts again.
	e.send("node-a", 30, alice, bob, msg{req: "INVITE", cseq: 2, branch: "b5", fromTag: "f1"})
	if c.State != Trying {
		t.Errorf("after the new INVITE: %s", c.State)
	}
	e.send("node-a", 900, bob, alice, msg{status: 200, cseq: 2, cseqMethod: "INVITE", branch: "b5", fromTag: "f1", toTag: "t1"})
	if c.State != Confirmed || e.sh.Len() != 1 {
		t.Errorf("after 200: %s", c.State)
	}
	e3 := newEnv(t)
	e3.send("node-a", 0, alice, bob, invite)
	e3.send("node-a", 10, bob, alice, resp(302, "t1"))
	if c := e3.call(); c.State != Failed {
		t.Errorf("after 302: %s", c.State)
	}
}

// Requirements: 002/FR-005
func TestInDialogRequests(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-a", 10, bob, alice, resp(183, "t1"))
	e.send("node-a", 20, alice, bob, msg{req: "PRACK", cseq: 2, branch: "b2", fromTag: "f1", toTag: "t1"})
	e.send("node-a", 30, alice, bob, msg{req: "UPDATE", cseq: 3, branch: "b3", fromTag: "f1", toTag: "t1"})
	e.send("node-a", 900, bob, alice, resp(200, "t1"))
	e.send("node-a", 2000, bob, alice, msg{req: "INVITE", cseq: 1, branch: "b9", fromTag: "t1", toTag: "f1"}) // re-INVITE from the callee
	c := e.call()
	if c.State != Confirmed || len(c.Dialogs) != 1 || len(c.Hops) != 6 {
		t.Errorf("state %s, %d dialogs, %d hops", c.State, len(c.Dialogs), len(c.Hops))
	}
}

// Requirements: 002/FR-005
func TestPartialCall(t *testing.T) {
	e := newEnv(t)
	// The collector starts mid-call: a BYE for an unknown Call-ID.
	e.send("node-a", 0, alice, bob, msg{req: "BYE", cseq: 2, branch: "b3", fromTag: "f1", toTag: "t1"})
	c := e.call()
	if !c.Partial || c.State != Terminating {
		t.Errorf("partial %v state %s", c.Partial, c.State)
	}
	// A non-INVITE outside a dialog is no call.
	var non []ingest.Item
	e2 := newEnv(t)
	e2.sh.d.NonInvite = func(it ingest.Item) { non = append(non, it) }
	e2.send("node-a", 0, alice, bob, msg{req: "OPTIONS", cseq: 1, branch: "b1", fromTag: "f1"})
	if e2.sh.Len() != 0 || len(non) != 1 {
		t.Errorf("%d calls, %d non-INVITE", e2.sh.Len(), len(non))
	}
}

// Requirements: 002/FR-005
func TestCallCaps(t *testing.T) {
	e := newEnv(t)
	e.sh.cfg.Limits.HopsPerCall = 3
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-a", 10, bob, alice, resp(100, ""))
	e.send("node-a", 20, bob, alice, resp(180, "t1"))
	e.send("node-a", 30, bob, alice, resp(183, "t1"))
	e.send("node-a", 40, alice, bob, msg{req: "INFO", cseq: 2, branch: "b4", fromTag: "f1", toTag: "t1"})
	c := e.call()
	if len(c.Hops) != 3 || c.Overflow["INVITE"] != 1 || c.Overflow["INFO"] != 1 || e.drops(ReasonHopsCap) != 2 {
		t.Errorf("%d hops, overflow %v", len(c.Hops), c.Overflow)
	}
}

// Requirements: 002/FR-018
func TestLiveEventsCoalesced(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	evs := e.events()
	if len(evs) != 1 || evs[0].Type != live.CallStarted || evs[0].Row.CallID != "a84b4c76e66710@example.com" {
		t.Fatalf("start: %+v", evs)
	}
	for i := range 5 {
		e.send("node-a", int64(10*i+10), bob, alice, resp(180+i, "t1"))
	}
	e.clk.Advance(TickEvery)
	e.sh.Tick(e.clk.Now())
	if evs := e.events(); len(evs) != 0 {
		t.Errorf("hop_added before a second: %+v", evs)
	}
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	evs = e.events()
	if len(evs) != 1 || evs[0].Type != live.HopAdded || len(evs[0].Hops) != 5 || evs[0].Hops[0].Seq != 2 {
		t.Errorf("one coalesced hop_added: %+v", evs)
	}
	e.sh.CloseCall(e.call(), "bye", e.clk.Now())
	if evs := e.events(); len(evs) != 1 || evs[0].Type != live.CallClosed || evs[0].Reason != "bye" {
		t.Errorf("close: %+v", evs)
	}
	rows, _ := e.index.Query(nil, access.Everything(), 0)
	if len(rows) != 0 {
		t.Error("closed call still indexed")
	}
}

// Requirements: 002/FR-018, 004/FR-015
func TestOneUpdatePerSecond(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	tick := func() []live.Delivery {
		e.clk.Advance(EmitEvery)
		e.sh.Tick(e.clk.Now())
		return e.events()
	}
	tick()
	// A message and media of the same second are one event.
	e.send("node-a", 1000, alice, bob, msg{req: "ACK", cseq: 1, cseqMethod: "ACK", branch: "b2", fromTag: "f1", toTag: "t1"})
	e.flow("node-a", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 10)
	evs := tick()
	if len(evs) != 1 || evs[0].Type != live.HopAdded || len(evs[0].Hops) != 1 || evs[0].Hops[0].Method != "ACK" || evs[0].Counters == nil || evs[0].Counters.Packets != 10 {
		t.Fatalf("a message and media: %+v", evs)
	}
	if evs[0].Prev == nil || evs[0].Prev.Flows != 0 || evs[0].Row.Flows != 1 {
		t.Errorf("before %+v, after %+v", evs[0].Prev, evs[0].Row)
	}
	e.flow("node-a", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 20)
	if evs = tick(); len(evs) != 1 || evs[0].Type != live.CountersUpdated {
		t.Errorf("only media: %+v", evs)
	}
	// Another node saw a known message: only the nodes change. The third
	// time nothing does.
	inv, ok := invite, resp(200, "t1")
	inv.sdp, ok.sdp = "192.0.2.10:4000", "203.0.113.20:5000"
	e.send("node-b", 1, alice, bob, inv)
	if evs = tick(); len(evs) != 1 || len(evs[0].Hops) != 0 || !slices.Equal(evs[0].Row.NodeIDs, []string{"node-a", "node-b"}) || !slices.Equal(evs[0].Prev.NodeIDs, []string{"node-a"}) {
		t.Errorf("another node: %+v, row %+v, before %+v", evs[0].Hops, evs[0].Row, evs[0].Prev)
	}
	e.send("node-b", 901, bob, alice, ok)
	if evs = tick(); len(evs) != 0 {
		t.Errorf("nothing new: %+v %+v row %+v, before %+v", evs[0].Hops, evs[0].Counters, evs[0].Row, evs[0].Prev)
	}
	e.sh.CloseCall(c, "bye", e.clk.Now())
	if evs = e.events(); len(evs) != 1 || evs[0].Prev == nil || evs[0].Prev.State != live.Confirmed || evs[0].Row.State != live.Closed {
		t.Errorf("close: %+v", evs)
	}
}
