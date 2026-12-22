// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package order

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

const ms = int64(time.Millisecond)

// hop builds a hop observed once on node at corrected time t (ms); the
// capture time on the node is t + skew.
func hop(label, node string, t, skew int64, req bool, method string, status int, cseq uint32, cseqMethod, branch, toTag string) Hop {
	return Hop{
		IsRequest: req, Method: method, Status: status, CSeq: cseq, CSeqMethod: cseqMethod, Branch: branch,
		FromTag: "f1", ToTag: toTag, CorrectedNS: t * ms, Node: node,
		Obs: []Obs{{Node: node, CaptureNS: (t + skew) * ms}},
		// Method doubles as the label in failure messages.
	}
}

func labels(hops []Hop, names []string, r Result) []string {
	out := make([]string, len(r.Order))
	for i, h := range r.Order {
		out[i] = names[h]
	}
	return out
}

// Requirements: 002/FR-008
func TestResponseAfterRequestDespiteSkew(t *testing.T) {
	// node-b's corrected clock is 40 ms early: its 100 Trying looks older
	// than the INVITE it answers.
	hops := []Hop{
		hop("", "node-a", 100, 0, true, "INVITE", 0, 1, "INVITE", "b1", ""),
		hop("", "node-b", 60, 0, false, "", 100, 1, "INVITE", "b1", ""),
	}
	r := Sort(hops)
	if !slices.Equal(r.Order, []int{0, 1}) || r.Conflicts != 0 {
		t.Errorf("order %v conflicts %d", r.Order, r.Conflicts)
	}
}

// Requirements: 002/FR-008
func TestEdges(t *testing.T) {
	names := []string{"ACK", "200", "INVITE", "BYE", "CANCEL", "180"}
	// Corrected times are deliberately reversed against causality.
	hops := []Hop{
		hop("", "node-b", 10, 0, true, "ACK", 0, 1, "ACK", "b9", "t1"),
		hop("", "node-c", 20, 0, false, "", 200, 1, "INVITE", "b1", "t1"),
		hop("", "node-a", 90, 0, true, "INVITE", 0, 1, "INVITE", "b1", ""),
		hop("", "node-d", 5, 0, true, "BYE", 0, 2, "BYE", "b2", "t1"),
		hop("", "node-e", 30, 0, true, "CANCEL", 0, 1, "CANCEL", "b1", ""),
		hop("", "node-f", 40, 0, false, "", 180, 1, "INVITE", "b1", "t1"),
	}
	r := Sort(hops)
	pos := map[string]int{}
	for i, h := range r.Order {
		pos[names[h]] = i
	}
	for _, e := range [][2]string{{"INVITE", "200"}, {"INVITE", "180"}, {"INVITE", "CANCEL"}, {"200", "ACK"}, {"200", "BYE"}} {
		if pos[e[0]] > pos[e[1]] {
			t.Errorf("%s after %s: %v", e[0], e[1], labels(hops, names, r))
		}
	}
	if r.Conflicts != 0 {
		t.Errorf("conflicts %d", r.Conflicts)
	}
}

// Requirements: 002/FR-008
func TestPRACKMayPrecede2xx(t *testing.T) {
	// An early-dialog PRACK before the 2xx gets no edge from it.
	hops := []Hop{
		hop("", "node-a", 0, 0, true, "INVITE", 0, 1, "INVITE", "b1", ""),
		hop("", "node-a", 10, 0, false, "", 183, 1, "INVITE", "b1", "t1"),
		hop("", "node-a", 20, 0, true, "PRACK", 0, 2, "PRACK", "b2", "t1"),
		hop("", "node-a", 30, 0, false, "", 200, 1, "INVITE", "b1", "t1"),
	}
	if r := Sort(hops); !slices.Equal(r.Order, []int{0, 1, 2, 3}) || r.Conflicts != 0 {
		t.Errorf("order %v conflicts %d", r.Order, r.Conflicts)
	}
}

// Requirements: 002/FR-008
func TestPerNodeCaptureOrder(t *testing.T) {
	// Two unrelated requests on one node: its capture order wins over
	// corrected times that disagree (they came from another node's skew).
	a := hop("", "node-a", 50, 0, true, "OPTIONS", 0, 1, "OPTIONS", "x1", "")
	b := hop("", "node-a", 40, 0, true, "OPTIONS", 0, 2, "OPTIONS", "x2", "")
	a.Obs = []Obs{{Node: "node-a", CaptureNS: 1}}
	b.Obs = []Obs{{Node: "node-a", CaptureNS: 2}}
	if r := Sort([]Hop{a, b}); !slices.Equal(r.Order, []int{0, 1}) {
		t.Errorf("order %v", r.Order)
	}
}

// Requirements: 002/FR-008
func TestTieBreaks(t *testing.T) {
	// Unrelated hops on different nodes: corrected time, then node, then arrival.
	h := []Hop{
		{CorrectedNS: 5, Node: "b", Arrival: 1, Obs: []Obs{{Node: "b", CaptureNS: 5}}},
		{CorrectedNS: 5, Node: "a", Arrival: 9, Obs: []Obs{{Node: "a", CaptureNS: 5}}},
		{CorrectedNS: 1, Node: "z", Arrival: 3, Obs: []Obs{{Node: "z", CaptureNS: 1}}},
		{CorrectedNS: 5, Node: "a", Arrival: 2, Obs: []Obs{{Node: "c", CaptureNS: 0}}},
	}
	if r := Sort(h); !slices.Equal(r.Order, []int{2, 3, 1, 0}) {
		t.Errorf("order %v", r.Order)
	}
}

// Requirements: 002/FR-008
func TestContradictionsCounted(t *testing.T) {
	// The per-node order says the 200 came before its INVITE: impossible.
	inv := hop("", "node-a", 10, 0, true, "INVITE", 0, 1, "INVITE", "b1", "")
	ok := hop("", "node-a", 20, 0, false, "", 200, 1, "INVITE", "b1", "t1")
	inv.Obs[0].CaptureNS, ok.Obs[0].CaptureNS = 20, 10
	r := Sort([]Hop{inv, ok})
	if r.Conflicts == 0 || len(r.Order) != 2 {
		t.Errorf("order %v conflicts %d", r.Order, r.Conflicts)
	}
}

// scenario is a call through three nodes with skews; every message is seen
// on the nodes it crosses.
func scenario(rng *rand.Rand) []Hop {
	var hops []Hop
	skew := map[string]int64{"node-a": 0, "node-b": 40, "node-c": -50}
	add := func(t int64, req bool, method string, status int, cseq uint32, cm, br, to string, nodes ...string) {
		h := Hop{IsRequest: req, Method: method, Status: status, CSeq: cseq, CSeqMethod: cm, Branch: br, FromTag: "f1", ToTag: to}
		for i, n := range nodes {
			c := t*ms + int64(i)*ms/2 // distinct capture times on each node
			h.Obs = append(h.Obs, Obs{Node: n, CaptureNS: c + skew[n]*ms})
		}
		// Corrected times carry residual error of up to ±3 ms.
		h.Node, h.CorrectedNS = nodes[0], t*ms+rng.Int64N(6*ms)-3*ms
		hops = append(hops, h)
	}
	add(0, true, "INVITE", 0, 1, "INVITE", "b1", "", "node-a", "node-b")
	add(2, true, "INVITE", 0, 1, "INVITE", "b2", "", "node-b", "node-c")
	add(4, false, "", 100, 1, "INVITE", "b2", "", "node-c", "node-b")
	add(5, false, "", 100, 1, "INVITE", "b1", "", "node-b", "node-a")
	add(50, false, "", 180, 1, "INVITE", "b2", "t1", "node-c", "node-b")
	add(52, false, "", 180, 1, "INVITE", "b1", "t1", "node-b", "node-a")
	add(900, false, "", 200, 1, "INVITE", "b2", "t1", "node-c", "node-b")
	add(902, false, "", 200, 1, "INVITE", "b1", "t1", "node-b", "node-a")
	add(904, true, "ACK", 0, 1, "ACK", "b3", "t1", "node-a", "node-b")
	add(906, true, "ACK", 0, 1, "ACK", "b4", "t1", "node-b", "node-c")
	add(5000, true, "BYE", 0, 2, "BYE", "b5", "t1", "node-a", "node-b")
	add(5002, true, "BYE", 0, 2, "BYE", "b6", "t1", "node-b", "node-c")
	add(5004, false, "", 200, 2, "BYE", "b6", "t1", "node-c", "node-b")
	add(5006, false, "", 200, 2, "BYE", "b5", "t1", "node-b", "node-a")
	return hops
}

// Requirements: 002/FR-008
func TestArrivalPermutationsGiveOneOrder(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	base := scenario(rng)
	id := func(h *Hop) string { return fmt.Sprintf("%s %d %s %d", h.Branch, h.Status, h.Method, h.CSeq) }
	var want []string
	for i := range 1000 {
		hops := slices.Clone(base)
		rng.Shuffle(len(hops), func(a, b int) { hops[a], hops[b] = hops[b], hops[a] })
		for k := range hops {
			hops[k].Arrival = uint64(k) // arrival is the shuffled order
		}
		r := Sort(hops)
		got := make([]string, len(r.Order))
		for k, h := range r.Order {
			got[k] = id(&hops[h])
		}
		if r.Conflicts != 0 {
			t.Fatalf("permutation %d: %d conflicts", i, r.Conflicts)
		}
		if want == nil {
			want = got
		} else if !slices.Equal(got, want) {
			t.Fatalf("permutation %d:\n%v\nwant\n%v", i, got, want)
		}
	}
	// And the order is the causal one.
	if want[0] != "b1 0 INVITE 1" || want[len(want)-1] != "b5 200  2" {
		t.Errorf("order %v", want)
	}
}

// Requirements: 002/FR-008
func BenchmarkOrder1000(b *testing.B) {
	rng := rand.New(rand.NewPCG(3, 4))
	var hops []Hop
	// 1,000 hops of one Call-ID: 72 dialogs (forks and retries) in sequence.
	for copyN := int64(0); len(hops) < 1000; copyN++ {
		for _, h := range scenario(rng) {
			h.Branch += fmt.Sprint(copyN)
			if h.ToTag != "" {
				h.ToTag += fmt.Sprint(copyN)
			}
			h.CorrectedNS += copyN * 10_000 * ms
			h.Obs = slices.Clone(h.Obs)
			for k := range h.Obs {
				h.Obs[k].CaptureNS += copyN * 10_000 * ms
			}
			hops = append(hops, h)
		}
	}
	hops = hops[:1000]
	if r := Sort(hops); r.Conflicts != 0 {
		b.Fatalf("%d conflicts", r.Conflicts)
	}
	b.ReportAllocs()
	for b.Loop() {
		Sort(hops)
	}
	if per := b.Elapsed() / time.Duration(b.N); per > 2*time.Millisecond {
		b.Errorf("%v per sort of 1,000 hops (budget 2 ms)", per)
	}
}

// Requirements: 002/FR-008
func TestReinviteWithoutInitialHasNoEstablishingEdge(t *testing.T) {
	// A partial call: a re-INVITE through a proxy and its 2xx. Without the
	// initial INVITE no 2xx establishes the dialog, so there is no cycle.
	reA := hop("", "hep-a", 0, 0, true, "INVITE", 0, 5, "INVITE", "k0", "t1")
	reB := hop("", "hep-a", 3, 0, true, "INVITE", 0, 5, "INVITE", "k1", "t1")
	okB := hop("", "hep-a", 50, 0, false, "", 200, 5, "INVITE", "k1", "t1")
	okA := hop("", "hep-a", 53, 0, false, "", 200, 5, "INVITE", "k0", "t1")
	if r := Sort([]Hop{reA, reB, okB, okA}); r.Conflicts != 0 || !slices.Equal(r.Order, []int{0, 1, 2, 3}) {
		t.Errorf("order %v conflicts %d", r.Order, r.Conflicts)
	}
}
