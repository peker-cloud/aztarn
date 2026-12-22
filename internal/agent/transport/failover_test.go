// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

var errRefused = errors.New("connection refused")

// harness drives a Failover with the fake clock and scripted sessions: an
// address in fail returns that error; any other connects and stays up
// until moved back, dropped or cancelled.
type harness struct {
	t        *testing.T
	f        *Failover
	clk      *clock.Fake
	attempts chan string
	mu       sync.Mutex
	fail     map[string]error
	down     map[string]bool // probe answers
	drop     chan struct{}   // one value drops one connected session
	active   atomic.Int32
	maxAct   atomic.Int32
	probes   atomic.Int32
	cancel   context.CancelFunc
}

func newHarness(t *testing.T, addrs ...string) *harness {
	h := &harness{
		t: t, clk: clock.NewFake(time.Unix(1_700_000_000, 0)), attempts: make(chan string, 64),
		fail: map[string]error{}, down: map[string]bool{}, drop: make(chan struct{}, 1),
	}
	h.f = NewFailover(addrs)
	h.f.Clock = h.clk
	h.f.Rand = func() float64 { return 0.5 } // no jitter
	h.f.Session = h.session
	h.f.Probe = func(_ context.Context, addr string) error {
		h.probes.Add(1)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.down[addr] {
			return errRefused
		}
		return nil
	}
	return h
}

func (h *harness) session(ctx context.Context, a Attempt) error {
	if n := h.active.Add(1); n > h.maxAct.Load() {
		h.maxAct.Store(n)
	}
	defer h.active.Add(-1)
	h.mu.Lock()
	err := h.fail[a.Address]
	h.mu.Unlock()
	select {
	case h.attempts <- a.Address:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	a.Connected(ProtocolVersion)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.MoveBack:
		return ErrMoveBack
	case <-h.drop:
		return errors.New("connection lost")
	}
}

func (h *harness) start() {
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	done := make(chan struct{})
	go func() { h.f.Run(ctx); close(done) }()
	h.t.Cleanup(func() { cancel(); <-done })
}

func (h *harness) set(addr string, err error, down bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil {
		delete(h.fail, addr)
	} else {
		h.fail[addr] = err
	}
	h.down[addr] = down
}

func (h *harness) expect(addrs ...string) {
	h.t.Helper()
	for _, want := range addrs {
		select {
		case got := <-h.attempts:
			if got != want {
				h.t.Fatalf("attempt %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			h.t.Fatalf("no attempt, want %s", want)
		}
	}
}

func (h *harness) noAttempt() {
	h.t.Helper()
	select {
	case got := <-h.attempts:
		h.t.Fatalf("unexpected attempt %s", got)
	default:
	}
}

// waitTimer waits until the failover goroutine has armed a timer and
// returns how far ahead it fires.
func (h *harness) waitTimer() time.Duration {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if next, ok := h.clk.Next(); ok {
			return next.Sub(h.clk.Now())
		}
		if time.Now().After(deadline) {
			h.t.Fatal("no timer armed")
		}
		runtime.Gosched()
	}
}

func (h *harness) waitPhase(phase string, index int) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for st := h.f.State(); st.Phase != phase || st.Index != index; st = h.f.State() {
		if time.Now().After(deadline) {
			h.t.Fatalf("state %+v, want %s at %d", st, phase, index)
		}
		runtime.Gosched()
	}
}

// Requirements: 001/FR-017
func TestBackoffSequence(t *testing.T) {
	h := newHarness(t, "a", "b", "c")
	for _, a := range []string{"a", "b", "c"} {
		h.set(a, errRefused, true)
	}
	h.start()
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		// The whole list is walked in order before every wait.
		h.expect("a", "b", "c")
		if got := h.waitTimer(); got != want*time.Second {
			t.Fatalf("backoff %v, want %v", got, want*time.Second)
		}
		if st := h.f.State(); st.Phase != PhaseBackoff {
			t.Fatalf("state %+v", st)
		}
		h.noAttempt()
		h.clk.Advance(want * time.Second)
	}
}

// Requirements: 001/FR-017
func TestJitter(t *testing.T) {
	d := 10 * time.Second
	if Jitter(d, 0) != 8*time.Second || Jitter(d, 0.5) != d {
		t.Errorf("jitter bounds %v %v", Jitter(d, 0), Jitter(d, 0.5))
	}
	if j := Jitter(d, 0.999999); j <= 11900*time.Millisecond || j > 12*time.Second {
		t.Errorf("upper bound %v", j)
	}
	if NextBackoff(0) != time.Second || NextBackoff(45*time.Second) != time.Minute {
		t.Error("next backoff")
	}
}

// One connection at a time; connected to a later address the agent probes
// the first every 5 minutes and moves back once it answers; a lost
// connection walks the list again from the first address with no wait.
//
// Requirements: 001/FR-017
func TestFailoverAndMoveBack(t *testing.T) {
	h := newHarness(t, "a", "b", "c")
	h.set("a", errRefused, true)
	h.start()
	h.expect("a", "b")
	h.waitPhase(PhaseConnected, 1)
	if st := h.f.State(); st.Address != "b" || st.ProtocolVersion != ProtocolVersion {
		t.Errorf("state %+v", st)
	}
	if got := h.waitTimer(); got != ProbeEvery {
		t.Fatalf("probe in %v", got)
	}
	h.clk.Advance(ProbeEvery) // a still down: stay on b
	for h.probes.Load() < 1 {
		runtime.Gosched()
	}
	h.noAttempt()
	if st := h.f.State(); st.Index != 1 {
		t.Fatalf("moved with the first address down: %+v", st)
	}
	h.set("a", nil, false)
	h.clk.Advance(ProbeEvery)
	h.expect("a")
	h.waitPhase(PhaseConnected, 0)
	if n := h.clk.Pending(); n != 0 {
		t.Errorf("%d timers left on the first address (no probing there)", n)
	}
	h.drop <- struct{}{}
	h.expect("a")
	h.waitPhase(PhaseConnected, 0)
	if h.maxAct.Load() != 1 {
		t.Errorf("%d sessions at once", h.maxAct.Load())
	}
}

// A session moving back ends at a batch boundary: the batches it has sent
// are acknowledged first, then it returns ErrMoveBack.
//
// Requirements: 001/FR-017, 001/FR-019
func TestSessionMovesBackAtBatchBoundary(t *testing.T) {
	ca := pki.New(t)
	col := newCollector(t, ca)
	q := NewQueue(0)
	for seq := uint64(1); seq <= 3; seq++ {
		q.Push(envelope(seq))
	}
	moveBack := make(chan struct{})
	s := NewSession(Config{
		Address: col.ln.Addr().String(), TLS: ca.ClientConfig(ca.Client(t, "n"), "collector.example.com", ALPN),
		NodeID: "n", Queue: q, MoveBack: moveBack,
	})
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background()) }()
	for range 3 {
		<-col.batches
	}
	close(moveBack)
	select {
	case err := <-done:
		if !errors.Is(err, ErrMoveBack) {
			t.Fatal(err)
		}
	case <-time.After(MoveBackWait + 5*time.Second):
		t.Fatal("session did not end")
	}
	if q.InFlight() != 0 {
		t.Errorf("%d batches unacknowledged at the move", q.InFlight())
	}
}

// Reject{AZ-1021} from the collector is the same as no common version.
//
// Requirements: 001/FR-020
func TestRejectNoCommonVersion(t *testing.T) {
	ca := pki.New(t)
	col := newCollector(t, ca)
	col.reject = &agentv1.Reject{Code: "AZ-1021"}
	s := NewSession(Config{Address: col.ln.Addr().String(), TLS: ca.ClientConfig(ca.Client(t, "n"), "collector.example.com", ALPN), NodeID: "n", Queue: NewQueue(0)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Run(ctx); !Idle(err) {
		t.Errorf("reject AZ-1021: %v", err)
	}
}
