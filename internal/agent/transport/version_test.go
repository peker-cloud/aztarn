// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// Requirements: 001/FR-020
func TestOffered(t *testing.T) {
	if got := Offered(); !slices.Equal(got, []uint32{ProtocolVersion}) {
		t.Errorf("offered %v", got)
	}
	defer func(c []uint32) { Compiled = c }(Compiled)
	Compiled = []uint32{3, 2, 1}
	if got := Offered(); !slices.Equal(got, []uint32{3, 2}) {
		t.Errorf("current and previous: %v", got)
	}
}

// Hello offers the current and previous versions; the session uses the
// one HelloAck chooses, and a version not offered is AZ-1021.
//
// Requirements: 001/FR-020
func TestVersionNegotiation(t *testing.T) {
	defer func(c []uint32) { Compiled = c }(Compiled)
	Compiled = []uint32{3, 2, 1}
	ca := pki.New(t)
	client := ca.ClientConfig(ca.Client(t, "n"), "collector.example.com", ALPN)
	for _, tc := range []struct {
		chosen uint32
		ok     bool
	}{{3, true}, {2, true}, {1, false}, {4, false}} {
		col := newCollector(t, ca)
		col.ack = &agentv1.HelloAck{ProtocolVersion: tc.chosen}
		s := NewSession(Config{Address: col.ln.Addr().String(), TLS: client, NodeID: "n", Queue: NewQueue(0)})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		done := make(chan error, 1)
		go func() { done <- s.Run(ctx) }()
		if h := <-col.hello; !slices.Equal(h.ProtocolVersions, []uint32{3, 2}) {
			t.Errorf("hello offers %v", h.ProtocolVersions)
		}
		if tc.ok {
			waitFor(t, s.Connected)
			if s.Version() != tc.chosen {
				t.Errorf("chosen %d, using %d", tc.chosen, s.Version())
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Errorf("%d: %v", tc.chosen, err)
			}
		} else if err := <-done; !errcode.Is(err, errcode.AgentNoCommonVersion) {
			t.Errorf("%d: %v", tc.chosen, err)
		}
		cancel()
	}
}

// Reject{AZ-1021} from the collector, or no common version, leaves the
// agent idle with backoff instead of walking the list, and the status
// shows the offered versions.
//
// Requirements: 001/FR-020
func TestNoCommonVersionIdles(t *testing.T) {
	h := newHarness(t, "a", "b")
	h.fail["a"] = errcode.New(errcode.AgentNoCommonVersion, 9)
	h.start()
	h.expect("a")
	h.waitTimer()
	st := h.f.State()
	if st.Phase != PhaseIdle || !slices.Equal(st.Offered, Offered()) || st.Backoff != time.Second {
		t.Errorf("state %+v", st)
	}
	h.noAttempt() // b is not tried
	h.clk.Advance(time.Second)
	h.expect("a")
}
