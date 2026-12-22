// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Failover timing (R-10).
const (
	BackoffBase   = time.Second
	BackoffFactor = 2
	BackoffCap    = 60 * time.Second
	BackoffJitter = 0.2
	ProbeEvery    = 5 * time.Minute
	// MoveBackWait bounds how long a session waits for the batches it has
	// sent to be acknowledged before moving back to the first address.
	MoveBackWait = 5 * time.Second
)

// ErrMoveBack ends a session that moves back to the first address.
var ErrMoveBack = errors.New("transport: moving back to the first collector address")

// Phases of the connection (status socket, cli.md).
const (
	PhaseConnecting = "connecting"
	PhaseConnected  = "connected"
	PhaseBackoff    = "backoff"
	PhaseIdle       = "idle" // revoked certificate or no common version: waiting with backoff
)

// State is the connection status shown by the status socket.
type State struct {
	Phase           string
	Address         string
	Index           int
	Since           time.Time
	ProtocolVersion uint32
	Offered         []uint32
	LastError       error
	Backoff         time.Duration
}

// Attempt is one session attempt handed to Failover.Session.
type Attempt struct {
	Address string
	Index   int
	// Connected must be called once Hello completes.
	Connected func(version uint32)
	// MoveBack is closed when the first address answers again: the
	// session ends at a batch boundary with ErrMoveBack.
	MoveBack <-chan struct{}
}

// Failover keeps one session open, walking collector.addresses in order
// (R-10): on failure the next address is tried; once the whole list has
// failed it waits with exponential backoff (base 1 s, factor 2, cap 60 s,
// ±20 % jitter). While connected to another address it probes the first
// every ProbeEvery and moves back when it answers. A lost connection walks
// the list again from the first address.
type Failover struct {
	Clock clock.Clock
	// Rand returns a number in [0, 1) for the jitter.
	Rand func() float64
	// Session runs one session and blocks until it ends.
	Session func(ctx context.Context, a Attempt) error
	// Probe checks that an address answers (a TLS handshake).
	Probe func(ctx context.Context, addr string) error
	// OnState is called on every change (optional).
	OnState    func(State)
	ProbeEvery time.Duration

	mu    sync.Mutex
	addrs []string
	state State
}

// NewFailover returns a failover over addrs with the real clock.
func NewFailover(addrs []string) *Failover {
	return &Failover{Clock: clock.Real(), Rand: rand.Float64, ProbeEvery: ProbeEvery, addrs: append([]string(nil), addrs...)}
}

// SetAddresses replaces the list (reload); it applies from the next walk.
func (f *Failover) SetAddresses(addrs []string) {
	f.mu.Lock()
	f.addrs = append([]string(nil), addrs...)
	f.mu.Unlock()
}

// State returns the current connection state.
func (f *Failover) State() State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *Failover) set(fn func(*State)) {
	f.mu.Lock()
	fn(&f.state)
	st := f.state
	f.mu.Unlock()
	if f.OnState != nil {
		f.OnState(st)
	}
}

// Idle reports errors after which the agent idles with backoff instead of
// trying the other addresses, which share the CA and protocol.
func Idle(err error) bool {
	return errcode.Is(err, errcode.AgentCertRevoked) || errcode.Is(err, errcode.AgentNoCommonVersion)
}

// NextBackoff returns the backoff after d (zero before the first wait).
func NextBackoff(d time.Duration) time.Duration {
	return min(max(BackoffFactor*d, BackoffBase), BackoffCap)
}

// Jitter spreads d by ±20 % with r in [0, 1).
func Jitter(d time.Duration, r float64) time.Duration {
	return d + time.Duration((r*2-1)*BackoffJitter*float64(d))
}

// Run walks the list until ctx ends.
func (f *Failover) Run(ctx context.Context) {
	backoff := time.Duration(0)
	for ctx.Err() == nil {
		f.mu.Lock()
		addrs := append([]string(nil), f.addrs...)
		f.mu.Unlock()
		restart, idle := false, false
		var lastErr error
		for i := range addrs {
			connected, err := f.attempt(ctx, addrs, i)
			if ctx.Err() != nil {
				return
			}
			if connected {
				// The connection worked and then ended: walk the list again
				// from the first address, without waiting.
				backoff, restart = 0, true
				break
			}
			if Idle(err) {
				idle, lastErr = true, err
				break
			}
		}
		if restart {
			continue
		}
		backoff = NextBackoff(backoff)
		wait := Jitter(backoff, f.Rand())
		f.set(func(s *State) {
			s.Phase, s.Backoff, s.Since = PhaseBackoff, wait, f.Clock.Now()
			if idle {
				s.Phase = PhaseIdle
			}
			if errcode.Is(lastErr, errcode.AgentNoCommonVersion) {
				// Status shows what the agent offered (FR-020).
				s.Offered = Offered()
			}
		})
		t := f.Clock.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		}
	}
}

// attempt runs one session and reports whether it got connected.
func (f *Failover) attempt(ctx context.Context, addrs []string, i int) (bool, error) {
	f.set(func(s *State) {
		s.Phase, s.Address, s.Index, s.Since, s.Backoff = PhaseConnecting, addrs[i], i, f.Clock.Now(), 0
	})
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	moveBack := make(chan struct{})
	connected := make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		done <- f.Session(sctx, Attempt{
			Address: addrs[i], Index: i, MoveBack: moveBack,
			Connected: func(v uint32) {
				once.Do(func() {
					f.set(func(s *State) {
						s.Phase, s.Since, s.ProtocolVersion, s.LastError = PhaseConnected, f.Clock.Now(), v, nil
					})
					close(connected)
				})
			},
		})
	}()
	var probe clock.Ticker
	var probeC <-chan time.Time
	defer func() {
		if probe != nil {
			probe.Stop()
		}
	}()
	isConnected, movedBack := false, false
	for {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, ErrMoveBack) {
				f.set(func(s *State) { s.LastError = err })
			}
			return isConnected, err
		case <-connected:
			isConnected, connected = true, nil
			if i > 0 && f.Probe != nil && f.ProbeEvery > 0 {
				probe = f.Clock.NewTicker(f.ProbeEvery)
				probeC = probe.C()
			}
		case <-probeC:
			if !movedBack && f.Probe(ctx, addrs[0]) == nil {
				movedBack = true
				close(moveBack)
			}
		}
	}
}
