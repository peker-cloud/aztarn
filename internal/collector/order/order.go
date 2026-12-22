// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package order

import (
	"cmp"
	"slices"
)

// Obs is one observation of a hop on a node.
type Obs struct {
	Node      string
	CaptureNS int64 // node clock: the node's own order is true
	Arrival   uint64
}

// Hop is what ordering needs to know about a hop (research R-09).
type Hop struct {
	IsRequest  bool
	Method     string // requests
	Status     int    // responses
	CSeq       uint32
	CSeqMethod string
	Branch     string // top Via branch
	FromTag    string
	ToTag      string
	Retrans    bool // a retransmission never starts a protocol edge

	// Tie-break key: corrected time of the first observation, its node and
	// its arrival.
	CorrectedNS int64
	Node        string
	Arrival     uint64

	Obs []Obs
}

// Result of Sort.
type Result struct {
	Order     []int // hop indexes in causal order; hop Order[i] gets seq i+1
	Conflicts int   // contradictory edges dropped
}

type txKey struct {
	branch string
	cseq   uint32
	method string
}

type okKey struct {
	cseq  uint32
	toTag string
}

// dialogKey is the unordered pair of tags.
type dialogKey struct{ a, b string }

func dialogOf(h *Hop) dialogKey {
	if h.FromTag < h.ToTag {
		return dialogKey{h.FromTag, h.ToTag}
	}
	return dialogKey{h.ToTag, h.FromTag}
}

type graph struct {
	out [][]int32
	in  []int32
}

func (g *graph) edge(u, v int) {
	if u == v || u < 0 || v < 0 {
		return
	}
	g.out[u] = append(g.out[u], int32(v))
	g.in[v]++
}

// Sort returns the causal order of hops: a topological sort of the edges
// of R-09, with ties broken by corrected time, then node, then arrival.
// When the edges contain a cycle (possible only with corrupted input),
// the edges into the earliest remaining hop are dropped and counted.
func Sort(hops []Hop) Result {
	n := len(hops)
	g := graph{out: make([][]int32, n), in: make([]int32, n)}

	// The original (non-retransmitted) request of each transaction, the
	// INVITE of each branch, and the first 2xx to INVITE per dialog.
	requests := make(map[txKey]int, n)
	invites := make(map[string]int)
	established := make(map[dialogKey]int)
	firstOK := make(map[okKey]int)  // first 2xx to INVITE per CSeq and To tag
	initial := make(map[txKey]bool) // initial INVITEs (no To tag)
	for i := range hops {
		if h := &hops[i]; h.IsRequest && h.Method == "INVITE" && h.ToTag == "" {
			initial[txKey{h.Branch, h.CSeq, h.CSeqMethod}] = true
		}
	}
	for i := range hops {
		h := &hops[i]
		if h.IsRequest && !h.Retrans {
			k := txKey{h.Branch, h.CSeq, h.CSeqMethod}
			if _, ok := requests[k]; !ok {
				requests[k] = i
			}
			if h.Method == "INVITE" {
				if _, ok := invites[h.Branch]; !ok {
					invites[h.Branch] = i
				}
			}
		}
		if !h.IsRequest && h.CSeqMethod == "INVITE" && h.Status >= 200 && h.Status < 300 && h.ToTag != "" {
			// Only a 2xx to an initial INVITE establishes the dialog; the
			// 2xx of a re-INVITE does not (in a partial call there is none).
			if j, ok := established[dialogOf(h)]; initial[txKey{h.Branch, h.CSeq, h.CSeqMethod}] && (!ok || earlier(&hops[i], &hops[j], i, j)) {
				established[dialogOf(h)] = i
			}
			k := okKey{h.CSeq, h.ToTag}
			if j, ok := firstOK[k]; !ok || earlier(&hops[i], &hops[j], i, j) {
				firstOK[k] = i
			}
		}
	}
	for i := range hops {
		h := &hops[i]
		switch {
		case !h.IsRequest:
			// 1. The request before each of its responses.
			if r, ok := requests[txKey{h.Branch, h.CSeq, h.CSeqMethod}]; ok {
				g.edge(r, i)
			}
		case h.Method == "CANCEL":
			// 2. The INVITE before its CANCEL.
			if r, ok := invites[h.Branch]; ok {
				g.edge(r, i)
			}
		case h.Method == "ACK":
			// 3. The 2xx before the ACK that acknowledges it (an ACK for a
			// failure response shares the INVITE's branch: edge 1 of its
			// response does not apply, the per-node order does).
			if r, ok := firstOK[okKey{h.CSeq, h.ToTag}]; ok {
				g.edge(r, i)
			}
		case h.ToTag != "" && (h.Method == "BYE" || h.Method == "INVITE" || h.Method == "REFER"):
			// 4. The 2xx establishing the dialog before later in-dialog
			// requests. PRACK, UPDATE and INFO may run in the early
			// dialog, before the 2xx, so they get no such edge.
			if r, ok := established[dialogOf(h)]; ok {
				g.edge(r, i)
			}
		}
	}
	// 5. On one node, its capture order.
	type point struct {
		hop int
		Obs
	}
	byNode := map[string][]point{}
	for i := range hops {
		for _, o := range hops[i].Obs {
			byNode[o.Node] = append(byNode[o.Node], point{i, o})
		}
	}
	for _, pts := range byNode {
		slices.SortFunc(pts, func(a, b point) int {
			return cmp.Or(cmp.Compare(a.CaptureNS, b.CaptureNS), cmp.Compare(a.Arrival, b.Arrival))
		})
		for k := 1; k < len(pts); k++ {
			if pts[k-1].hop != pts[k].hop {
				g.edge(pts[k-1].hop, pts[k].hop)
			}
		}
	}
	return kahn(hops, &g)
}

func earlier(a, b *Hop, i, j int) bool { return less(a, b, i, j) }

func less(a, b *Hop, i, j int) bool {
	if c := cmp.Or(cmp.Compare(a.CorrectedNS, b.CorrectedNS), cmp.Compare(a.Node, b.Node), cmp.Compare(a.Arrival, b.Arrival)); c != 0 {
		return c < 0
	}
	return i < j
}

// ready is a binary min-heap of hop indexes ordered by less.
type ready struct {
	hops []Hop
	idx  []int32
}

func (r *ready) lt(x, y int) bool {
	return less(&r.hops[r.idx[x]], &r.hops[r.idx[y]], int(r.idx[x]), int(r.idx[y]))
}

func (r *ready) push(v int) {
	r.idx = append(r.idx, int32(v))
	for i := len(r.idx) - 1; i > 0; {
		p := (i - 1) / 2
		if !r.lt(i, p) {
			break
		}
		r.idx[i], r.idx[p] = r.idx[p], r.idx[i]
		i = p
	}
}

func (r *ready) pop() int {
	top := r.idx[0]
	last := len(r.idx) - 1
	r.idx[0] = r.idx[last]
	r.idx = r.idx[:last]
	for i := 0; ; {
		l, m := 2*i+1, i
		if l < last && r.lt(l, m) {
			m = l
		}
		if l+1 < last && r.lt(l+1, m) {
			m = l + 1
		}
		if m == i {
			break
		}
		r.idx[i], r.idx[m] = r.idx[m], r.idx[i]
		i = m
	}
	return int(top)
}

func kahn(hops []Hop, g *graph) Result {
	n := len(hops)
	res := Result{Order: make([]int, 0, n)}
	q := &ready{hops: hops, idx: make([]int32, 0, n)}
	done := make([]bool, n)
	for i := range n {
		if g.in[i] == 0 {
			q.push(i)
		}
	}
	for len(res.Order) < n {
		if len(q.idx) == 0 {
			// A cycle: release the earliest remaining hop, dropping the
			// edges into it.
			best := -1
			for i := range n {
				if !done[i] && (best < 0 || less(&hops[i], &hops[best], i, best)) {
					best = i
				}
			}
			res.Conflicts += int(g.in[best])
			g.in[best] = 0
			q.push(best)
		}
		u := q.pop()
		if done[u] {
			continue
		}
		done[u] = true
		res.Order = append(res.Order, u)
		for _, v := range g.out[u] {
			if done[v] {
				continue
			}
			g.in[v]--
			if g.in[v] == 0 {
				q.push(int(v))
			}
		}
	}
	return res
}
