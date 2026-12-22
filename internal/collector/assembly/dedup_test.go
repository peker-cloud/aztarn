// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"fmt"
	"testing"
)

// Requirements: 002/FR-007
func TestSameMessageOnTwoNodes(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-b", 3, alice, bob, invite)
	c := e.call()
	if len(c.Hops) != 1 || len(c.Hops[0].Observations) != 2 || c.Hops[0].Retransmission {
		t.Fatalf("%d hops", len(c.Hops))
	}
	if got := c.Nodes; len(got) != 2 {
		t.Errorf("nodes %v", got)
	}
}

// Requirements: 002/FR-007
func TestObservationsCap(t *testing.T) {
	e := newEnv(t)
	for i := range 9 {
		e.send(fmt.Sprintf("node-%d", i), int64(i), alice, bob, invite)
	}
	c := e.call()
	if len(c.Hops) != 1 || len(c.Hops[0].Observations) != MaxObservations || e.drops(ReasonObservationsCap) != 1 {
		t.Errorf("%d hops, %d observations", len(c.Hops), len(c.Hops[0].Observations))
	}
}

// Requirements: 002/FR-007
func TestRetransmissionOnOneNode(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-a", 500, alice, bob, invite)
	c := e.call()
	if len(c.Hops) != 2 || c.Hops[0].Retransmission || !c.Hops[1].Retransmission {
		t.Errorf("%d hops", len(c.Hops))
	}
	// A third node sees the retransmission: it joins the retransmitted hop.
	e.send("node-b", 502, alice, bob, invite)
	if len(c.Hops) != 2 {
		t.Errorf("after node-b: %d hops", len(c.Hops))
	}
}

// Requirements: 002/FR-007
func TestProxiedMessageIsSeparateHop(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, proxy, invite)
	fwd := invite
	fwd.branch = "proxy1"
	e.send("node-b", 2, proxy, bob, fwd)
	if c := e.call(); len(c.Hops) != 2 {
		t.Errorf("%d hops", len(c.Hops))
	}
}

// Requirements: 002/FR-007
func TestDedupWindow(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	e.send("node-b", 2000, alice, bob, invite) // exactly 2 s: inside
	e.send("node-c", 2001, alice, bob, invite) // 2.001 s from node-a, but 1 ms from node-b
	e.send("node-d", 4500, alice, bob, invite) // outside every observation
	c := e.call()
	if len(c.Hops) != 2 || len(c.Hops[0].Observations) != 3 {
		t.Errorf("%d hops, %d observations", len(c.Hops), len(c.Hops[0].Observations))
	}
	// The window is in corrected time: a node 3 s ahead with a measured
	// offset still joins.
	e2 := newEnv(t)
	e2.corr.Measured("node-z", t0, 3000*ms)
	e2.send("node-a", 0, alice, bob, invite)
	e2.send("node-z", 3001, alice, bob, invite)
	if c := e2.call(); len(c.Hops) != 1 || c.Hops[0].Uncorrected {
		t.Errorf("corrected: %d hops", len(c.Hops))
	}
}
