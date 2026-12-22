// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// advance moves the fake clock by d in 1 s steps, ticking the shard.
func (e *env) advance(d time.Duration) {
	e.t.Helper()
	for end := e.clk.Now().Add(d); e.clk.Now().Before(end); {
		e.clk.Advance(min(time.Second, end.Sub(e.clk.Now())))
		e.sh.Tick(e.clk.Now())
	}
}

// closedWith reports the reason the single call closed with, or "" while
// it is active.
func (e *env) closedWith() string {
	e.t.Helper()
	if e.sh.Len() > 0 {
		return ""
	}
	for _, r := range CloseReasons {
		if e.reg.Counter("collector_calls_closed_total", r).Value() > 0 {
			return r
		}
	}
	e.t.Fatal("no active call and no close counted")
	return ""
}

func (e *env) invite(extra string) {
	e.send("a", 0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", extra: extra})
}

func (e *env) answer(extra string) {
	e.send("a", 10, bob, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
	e.send("a", 20, bob, alice, msg{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t", extra: extra})
	e.send("a", 30, alice, bob, msg{req: "ACK", cseq: 1, branch: "2", fromTag: "f", toTag: "t"})
}

func (e *env) media() {
	e.t.Helper()
	it, err := ingest.FromFlowSnapshot("a", &agentv1.FlowSnapshot{CallId: []byte("a84b4c76e66710@example.com")})
	if err != nil {
		e.t.Fatal(err)
	}
	e.sh.Handle(it)
}

// expectClose checks the call is still active just before after, and
// closed with reason once it passes.
func (e *env) expectClose(after time.Duration, reason string) {
	e.t.Helper()
	e.advance(after - 2*time.Second)
	if r := e.closedWith(); r != "" {
		e.t.Fatalf("closed early with %q", r)
	}
	e.advance(3 * time.Second)
	if r := e.closedWith(); r != reason {
		e.t.Fatalf("close reason %q, want %q", r, reason)
	}
}

// Each close rule of data-model.md "Active call" with the defaults of
// contracts/configuration.md, on a fake clock.
//
// Requirements: 002/FR-011, 002/FR-014
func TestCloseRules(t *testing.T) {
	t.Run("bye", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.answer("")
		e.media()
		e.send("a", 40, alice, bob, msg{req: "BYE", cseq: 2, branch: "3", fromTag: "f", toTag: "t", extra: "Reason: Q.850;cause=16\r\n"})
		e.send("a", 50, bob, alice, msg{status: 200, cseq: 2, cseqMethod: "BYE", branch: "3", fromTag: "f", toTag: "t"})
		c := e.call()
		e.expectClose(32*time.Second, CloseBye)
		if c.Outcome != Terminating || c.FinalStatus != 200 || c.Reason != "Q.850;cause=16" {
			t.Errorf("outcome %q final %d reason %q", c.Outcome, c.FinalStatus, c.Reason)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.send("a", 10, bob, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
		e.send("a", 20, alice, bob, msg{req: "CANCEL", cseq: 1, branch: "1", fromTag: "f"})
		e.send("a", 30, bob, alice, msg{status: 487, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
		e.expectClose(32*time.Second, CloseCancel)
	})
	t.Run("failure response", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.send("a", 10, bob, alice, msg{status: 486, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
		c := e.call()
		e.expectClose(32*time.Second, CloseFailureResponse)
		if c.FinalStatus != 486 {
			t.Errorf("final status %d", c.FinalStatus)
		}
	})
	t.Run("challenge then answer stays open", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.send("a", 10, bob, alice, msg{status: 401, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
		e.advance(10 * time.Second)
		e.send("a", 40, alice, bob, msg{req: "INVITE", cseq: 2, branch: "4", fromTag: "f"})
		e.send("a", 50, bob, alice, msg{status: 200, cseq: 2, cseqMethod: "INVITE", branch: "4", fromTag: "f", toTag: "u"})
		e.advance(60 * time.Second)
		if r := e.closedWith(); r != "" || e.call().FinalStatus != 200 {
			t.Fatalf("closed with %q", r)
		}
	})
	t.Run("no media after answer", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.answer("")
		e.expectClose(5*time.Minute, CloseNoMedia)
	})
	t.Run("media keeps the call", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.answer("")
		e.advance(4 * time.Minute)
		e.media()
		e.expectClose(5*time.Minute, CloseNoMedia)
	})
	t.Run("session timer", func(t *testing.T) {
		e := newEnv(t)
		e.invite("Session-Expires: 90\r\n")
		e.answer("Session-Expires: 90;refresher=uac\r\n")
		e.media()
		e.expectClose(90*time.Second+32*time.Second, CloseSessionTimer)
	})
	t.Run("session refresh", func(t *testing.T) {
		e := newEnv(t)
		e.invite("Session-Expires: 90\r\n")
		e.answer("Session-Expires: 90;refresher=uac\r\n")
		e.advance(60 * time.Second)
		e.media()
		e.send("a", 60000, alice, bob, msg{req: "UPDATE", cseq: 3, branch: "5", fromTag: "f", toTag: "t"})
		e.send("a", 60010, bob, alice, msg{status: 200, cseq: 3, cseqMethod: "UPDATE", branch: "5", fromTag: "f", toTag: "t", extra: "Session-Expires: 90\r\n"})
		e.expectClose(122*time.Second, CloseSessionTimer)
	})
	t.Run("max duration", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.answer("")
		for range 24*15 - 1 {
			e.media()
			e.advance(4 * time.Minute)
			if r := e.closedWith(); r != "" {
				t.Fatalf("closed with %q after %v", r, e.clk.Now().Sub(t0))
			}
		}
		e.media()
		e.advance(4*time.Minute + time.Second)
		if r := e.closedWith(); r != CloseMaxDuration {
			t.Fatalf("close reason %q", r)
		}
	})
	t.Run("unanswered", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.advance(time.Minute)
		e.send("a", 10, bob, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
		e.expectClose(3*time.Minute, CloseUnanswered)
	})
	t.Run("agent dialog close alone does not close", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.answer("")
		e.media()
		it, err := ingest.FromDialogClose("a", &agentv1.DialogClose{CallId: []byte("a84b4c76e66710@example.com"), ClosedAtNs: t0.UnixNano()})
		if err != nil {
			t.Fatal(err)
		}
		e.sh.Handle(it)
		e.advance(time.Minute)
		if r := e.closedWith(); r != "" {
			t.Fatalf("closed with %q", r)
		}
		if len(e.call().Closes) != 1 {
			t.Error("dialog close not kept as evidence")
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		e := newEnv(t)
		e.invite("")
		e.sh.CloseAll(CloseShutdown, e.clk.Now())
		if r := e.closedWith(); r != CloseShutdown {
			t.Fatalf("close reason %q", r)
		}
	})
}

// Configured timeouts replace the defaults; a moved deadline does not
// close a call early, and a closed call leaves no timer behind.
//
// Requirements: 002/FR-011
func TestCloseConfigAndWheel(t *testing.T) {
	e := newEnv(t)
	e.sh.SetConfig(Config{DedupWindow: 2 * time.Second, Limits: limits(), Timeouts: Timeouts{Unanswered: 10 * time.Second}})
	e.sh.cfg = <-e.sh.cfgCh
	e.sh.cfg.Timeouts = e.sh.cfg.Timeouts.withDefaults()
	e.invite("")
	for range 5 {
		e.advance(5 * time.Second)
		e.send("a", 10, bob, alice, msg{status: 100, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f"})
	}
	if r := e.closedWith(); r != "" {
		t.Fatalf("closed with %q", r)
	}
	e.expectClose(10*time.Second, CloseUnanswered)
	if n := e.sh.timers.len(); n != 0 {
		t.Errorf("%d timers left", n)
	}
	for _, r := range CloseReasons {
		if _, err := ParseCloseReason(r); err != nil {
			t.Error(err)
		}
	}
	if _, err := ParseCloseReason("hangup"); err == nil {
		t.Error("unknown close reason accepted")
	}
}

// After a burst the call map is rebuilt at its new size.
//
// Requirements: 002/FR-011
func TestCompactAfterBurst(t *testing.T) {
	e := newEnv(t)
	e.sh.cfg.Limits.ActiveCalls = 5000
	for i := range 2000 {
		e.send("a", int64(i), alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", callID: "burst-" + strconv.Itoa(i) + "@example.com"})
	}
	if e.sh.Len() != 2000 || e.sh.peak != 2000 {
		t.Fatalf("%d calls, peak %d", e.sh.Len(), e.sh.peak)
	}
	e.sh.CloseAll(CloseShutdown, e.clk.Now())
	e.sh.Tick(e.clk.Now())
	if e.sh.peak != 0 || e.sh.timers.len() != 0 {
		t.Errorf("peak %d, %d timers", e.sh.peak, e.sh.timers.len())
	}
}
