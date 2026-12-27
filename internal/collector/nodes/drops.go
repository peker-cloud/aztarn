// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nodes

import (
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// Reasons why media that a node should have counted can be missing (spec 006
// R-04).
const (
	DropBatches     = "batches_lost"    // a jump in the sequence of batches
	DropRestart     = "agent_restarted" // between two starts of the agent
	DropTable       = "table_full"      // the agent had no room for the stream
	DropKernel      = "kernel"          // the kernel of the node dropped packets
	DropNotReceived = "not_received"    // the node was behind when the call ended
)

// MaxDrops is how many intervals are kept for a node.
const MaxDrops = 64

// behind is how late the data of a node are normally.
const behind = int64(2 * time.Second)

// Drop is a time when a node lost data, on the collector's clock.
type Drop struct {
	Node         string
	FromNS, ToNS int64
	Reason       string
}

type nodeDrops struct {
	list []Drop // by when they were noticed

	boot string
	seq  uint64
	end  int64 // of the last batch

	kernelBoot string
	kernelAt   int64
	kernel     uint64
}

// DropLog keeps when each agent lost data, for the calls of that time.
type DropLog struct {
	mu     sync.Mutex
	nodes  map[string]*nodeDrops
	joined *metrics.Counter
}

// NewDropLog returns an empty log.
func NewDropLog(reg *metrics.Registry) *DropLog {
	return &DropLog{nodes: map[string]*nodeDrops{}, joined: reg.Counter("collector_node_drop_intervals_joined_total")}
}

func (l *DropLog) node(id string) *nodeDrops {
	n := l.nodes[id]
	if n == nil {
		n = &nodeDrops{}
		l.nodes[id] = n
	}
	return n
}

// Window records that the batch seq of a node arrived, with the time that it
// covers. What is missing between it and the one before was lost.
func (l *DropLog) Window(id, boot string, seq uint64, from, to int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.node(id)
	switch {
	case n.boot == "":
	case n.boot != boot:
		l.add(n, Drop{id, n.end, from, DropRestart})
	case seq <= n.seq:
		return
	case seq > n.seq+1:
		l.add(n, Drop{id, n.end, from, DropBatches})
	}
	if n.boot != boot && seq == 1 {
		n.kernelBoot, n.kernelAt, n.kernel = boot, from, 0
	}
	n.boot, n.seq, n.end = boot, seq, to
}

// Kernel records the count of packets that the kernel of a node dropped
// since the agent started, as it was at a time.
func (l *DropLog) Kernel(id, boot string, at int64, count uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.node(id)
	if n.kernelBoot == boot && count > n.kernel {
		l.add(n, Drop{id, n.kernelAt, at, DropKernel})
	}
	n.kernelBoot, n.kernelAt, n.kernel = boot, at, count
}

// Add records a time when a node lost data.
func (l *DropLog) Add(id string, from, to int64, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.add(l.node(id), Drop{id, from, to, reason})
}

func (l *DropLog) add(n *nodeDrops, d Drop) {
	d.ToNS = max(d.FromNS, d.ToNS)
	for i := len(n.list) - 1; i >= 0; i-- {
		if p := &n.list[i]; p.Reason == d.Reason {
			if d.FromNS <= p.ToNS && d.FromNS >= p.FromNS {
				p.ToNS = max(p.ToNS, d.ToNS)
				return
			}
			break
		}
	}
	n.list = append(n.list, d)
	if len(n.list) > MaxDrops {
		n.list = JoinDrops(n.list, MaxDrops)
		l.joined.Inc()
	}
}

// Heard returns up to when what a node saw has arrived. It is false for one
// that sends no batches.
func (l *DropLog) Heard(id string) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := l.nodes[id]; n != nil && n.boot != "" {
		return n.end, true
	}
	return 0, false
}

// Between returns the times when a node lost data that touch a call, cut to
// the call.
func (l *DropLog) Between(id string, from, to int64) []Drop {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.nodes[id]
	if n == nil {
		return nil
	}
	var out []Drop
	for _, d := range n.list {
		if d.ToNS > from && d.FromNS < to || d.FromNS == d.ToNS && d.FromNS >= from && d.FromNS <= to {
			d.FromNS, d.ToNS = max(d.FromNS, from), min(d.ToNS, to)
			out = append(out, d)
		}
	}
	if n.boot != "" && n.end+behind < to {
		out = append(out, Drop{id, max(n.end, from), to, DropNotReceived})
	}
	return out
}

// JoinDrops joins neighbors of the same node, from the first ones, until at
// most limit intervals are left or none can be joined.
func JoinDrops(list []Drop, limit int) []Drop {
	for i := 0; len(list) > limit && i+1 < len(list); {
		a, b := &list[i], list[i+1]
		if a.Node != b.Node {
			i++
			continue
		}
		a.FromNS, a.ToNS = min(a.FromNS, b.FromNS), max(a.ToNS, b.ToNS)
		list = slices.Delete(list, i+1, i+2)
	}
	return list
}
