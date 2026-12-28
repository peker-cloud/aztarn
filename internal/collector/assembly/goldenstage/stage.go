// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package goldenstage registers the collector's `assembly` golden stage
// (spec 002): every node of a case's capture is replayed through the
// capture agent pipeline, the batches are fed to an in-process collector
// shard, and the assembled calls are rendered as expected/assembly.yaml.
// Load is also used by the in-process live tests.
package goldenstage

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	agentgolden "github.com/peker-cloud/aztarn/internal/agent/pipeline/goldenstage"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/pipeline"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/pcapio"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

func init() {
	golden.Register(golden.Stage{Name: "assembly", Run: run, Render: golden.Ladder})
}

// HEPPrefix marks nodes replayed as HEP sources: no measured offset, no
// flows or dialog records.
const HEPPrefix = "hep-"

// Clock is an offset an agent node reports (its ClockStatus).
type Clock struct {
	Node     string
	OffsetNS int64
}

// Timed is one input of the collector at the true time it arrives: an
// item or a clock report.
type Timed struct {
	At    int64
	Item  *ingest.Item
	Clock *Clock
}

// Replay is a case turned into collector inputs.
type Replay struct {
	Start  int64    // first packet, true time
	Nodes  []string // sorted
	Inputs []Timed  // in arrival order
	Drops  []nodes.Drop

	Definitions *definitions.Set // of the case, or the defaults
}

type nodePackets struct {
	name string
	pkts []capture.Packet
}

// Definitions returns those that a case has in definitions.json, or the
// defaults.
func Definitions(c *golden.Case) (*definitions.Set, error) {
	d, err := c.Definitions()
	if err != nil {
		return nil, err
	}
	if d == nil {
		d = &definitions.Document{Format: definitions.Format}
	}
	return definitions.Compile(d), nil
}

// Load replays a case's capture. Each pcapng interface is one node named
// after it; a single interface without a name (or synth0) is node-a. Packet times are each
// node's clock; the true time of a packet is its time minus the node's
// injected offset (case.yaml clock_offsets or clock_skews).
func Load(c *golden.Case) (*Replay, error) {
	set, err := Definitions(c)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(c.CapturePath())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rd, err := pcapio.NewReader(f)
	if err != nil {
		return nil, err
	}
	byIface := map[int]*nodePackets{}
	for {
		p, err := rd.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		np := byIface[p.Interface]
		if np == nil {
			np = &nodePackets{}
			byIface[p.Interface] = np
		}
		ifs := rd.Interfaces()
		np.name = ifs[p.Interface].Name
		np.pkts = append(np.pkts, capture.Packet{
			TS: p.Time.UnixNano(), Data: slices.Clone(p.Data), WireLen: max(p.OrigLen, len(p.Data)), LinkType: ifs[p.Interface].LinkType,
		})
	}
	if len(byIface) == 1 {
		for _, np := range byIface {
			if np.name == "" || np.name == "synth0" {
				np.name = "node-a"
			}
		}
	}
	capStart := int64(0)
	for _, np := range byIface {
		if np.name == "" {
			return nil, errors.New("goldenstage: a capture with several interfaces needs a name (the node ID) on each")
		}
		if len(np.pkts) > 0 && (capStart == 0 || np.pkts[0].TS < capStart) {
			capStart = np.pkts[0].TS
		}
	}
	r := &Replay{Start: capStart, Definitions: set}
	for node, list := range c.NodeDrops {
		for _, x := range list {
			r.Drops = append(r.Drops, nodes.Drop{Node: node, FromNS: capStart + 1000*x.FromUS, ToNS: capStart + 1000*x.ToUS, Reason: "queue_full"})
		}
	}
	trueNS := func(node string, ts int64) int64 {
		return ts - c.OffsetAt(node, (ts-capStart)/1000)*1000
	}
	type keyed struct {
		Timed
		node string
		n    int
	}
	var all []keyed
	add := func(node string, at int64, it *ingest.Item, ck *Clock) {
		all = append(all, keyed{Timed{At: at, Item: it, Clock: ck}, node, len(all)})
	}
	for _, np := range byIface {
		r.Nodes = append(r.Nodes, np.name)
		hep := strings.HasPrefix(np.name, HEPPrefix)
		if !hep && len(np.pkts) > 0 {
			// The agent reports its offset with every batch, once a second.
			end := trueNS(np.name, np.pkts[len(np.pkts)-1].TS) + int64(time.Second)
			for at := capStart - 1; at <= end; at += int64(time.Second) {
				add(np.name, at, nil, &Clock{Node: np.name, OffsetNS: c.OffsetAt(np.name, (at-capStart)/1000) * 1000})
			}
		}
		batches, err := pipelineRun(np.name, hep, np.pkts)
		if err != nil {
			return nil, fmt.Errorf("goldenstage: node %s: %w", np.name, err)
		}
		for _, b := range batches {
			for _, m := range b.GetSipMessages() {
				var it ingest.Item
				var err error
				if hep {
					it, err = ingest.NewSIP(ingest.SourceHEP, np.name, m.GetTsNs(), ingest.Endpoint(m.GetSrc()), ingest.Endpoint(m.GetDst()), m.GetTransport(), m.GetRaw())
				} else {
					it, err = ingest.FromAgentSIP(np.name, m)
				}
				if err != nil {
					continue // refused items are counted by the collector, not assembled
				}
				add(np.name, trueNS(np.name, m.GetTsNs()), &it, nil)
			}
			for _, rr := range b.GetRtcpReports() {
				src := ingest.SourceAgent
				if hep {
					src = ingest.SourceHEP
				}
				if it, err := ingest.FromRTCP(src, np.name, ingest.RTCPBinary, rr); err == nil {
					add(np.name, trueNS(np.name, rr.GetTsNs()), &it, nil)
				}
			}
			if hep {
				continue
			}
			at := trueNS(np.name, b.GetWindowEndNs())
			for _, fs := range b.GetFlowSnapshots() {
				if it, err := ingest.FromFlowSnapshot(np.name, fs); err == nil {
					add(np.name, at, &it, nil)
				}
			}
			for _, fp := range b.GetFingerprints() {
				it := ingest.FromFingerprint(np.name, fp)
				add(np.name, at, &it, nil)
			}
			for _, d := range b.GetDialogCloses() {
				if it, err := ingest.FromDialogClose(np.name, d); err == nil {
					add(np.name, trueNS(np.name, d.GetClosedAtNs()), &it, nil)
				}
			}
		}
	}
	slices.Sort(r.Nodes)
	slices.SortStableFunc(all, func(a, b keyed) int {
		return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.node, b.node), cmp.Compare(a.n, b.n))
	})
	for _, k := range all {
		r.Inputs = append(r.Inputs, k.Timed)
	}
	return r, nil
}

// pipelineRun runs one node's packets through the capture agent pipeline
// with the packet clock, as the 001 golden stages do. A HEP node forwards
// every SIP message, as HEP sources do.
func pipelineRun(node string, hep bool, pkts []capture.Packet) ([]*agentv1.Batch, error) {
	if len(pkts) == 0 {
		return nil, nil
	}
	cfg := agentgolden.Config()
	cfg.AgentID = node
	if hep {
		cfg.NonInvite = summary.ModeFull
	}
	q := transport.NewQueue(1 << 30)
	p, err := pipeline.New(cfg, q, nil, pkts[0].TS)
	if err != nil {
		return nil, err
	}
	for i := range pkts {
		p.Packet(&pkts[i])
		p.Tick(pkts[i].TS)
	}
	end := pkts[len(pkts)-1].TS + int64(time.Second)
	p.Tick(end)
	p.Shutdown(end)
	var out []*agentv1.Batch
	for e := q.Next(); e != nil; e = q.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// Defaults of collector.yaml used by the stage.
var (
	ClockConfig = clockcorr.Config{OffsetThreshold: 50 * time.Millisecond, StepThreshold: 50 * time.Millisecond, MinConfidence: 0.3}
	ShardConfig = assembly.Config{DedupWindow: 2 * time.Second, Limits: assembly.Limits{
		ActiveCalls: 50000, HopsPerCall: 1000, RawBytesPerCall: 1 << 20, FlowsPerCall: 32, RTCPPerCall: 1000, DialogsPerCall: 16,
	}}
)

func run(in golden.Input) (golden.Node, error) {
	r, err := Load(in.Case)
	if err != nil {
		return nil, err
	}
	closed, corr := Assemble(r)
	return Render(closed, r.Nodes, corr), nil
}

// Assemble feeds a replay to one collector shard and returns its calls,
// all closed after the last input.
func Assemble(r *Replay) ([]*assembly.Call, *clockcorr.Corrector) {
	return assemble(r, Watch{})
}

// Watch sees the calls of a replay while they go on.
type Watch struct {
	Correlator assembly.Correlator
	Tick       func(now time.Time) // each second
	Closed     func(c *assembly.Call)
}

// AssembleLive is Assemble as time goes by: calls also close by themselves,
// and w is told each second.
func AssembleLive(r *Replay, w Watch) { assemble(r, w) }

func assemble(r *Replay, w Watch) ([]*assembly.Call, *clockcorr.Corrector) {
	clk := clock.NewFake(time.Unix(0, r.Start))
	reg := metrics.New()
	corr := clockcorr.New(ClockConfig, nil, reg)
	var closed []*assembly.Call
	sh := assembly.NewShard(0, ShardConfig, assembly.Deps{
		Names: assembly.NewNames(func() *definitions.Set { return r.Definitions }),
		Clock: clk, Corrector: corr, Flows: ingest.NewFlowIndex(100000), Index: live.NewIndex(1), Metrics: reg,
		Correlator: w.Correlator,
		Closed: func(c *assembly.Call) {
			closed = append(closed, c)
			if w.Closed != nil {
				w.Closed(c)
			}
		},
		Drops: func(node string, from, to int64) (out []nodes.Drop) {
			for _, x := range r.Drops {
				if x.Node == node && x.FromNS <= to && x.ToNS >= from {
					out = append(out, x)
				}
			}
			return out
		},
	})
	advance := func(t time.Time) {
		for next := clk.Now().Add(time.Second); w.Tick != nil && !next.After(t); next = next.Add(time.Second) {
			clk.AdvanceTo(next)
			sh.Tick(next)
			w.Tick(next)
		}
		if t.After(clk.Now()) {
			clk.AdvanceTo(t)
		}
	}
	for i, in := range r.Inputs {
		advance(time.Unix(0, in.At))
		if in.Clock != nil {
			corr.Measured(in.Clock.Node, clk.Now(), in.Clock.OffsetNS)
			continue
		}
		it := *in.Item
		it.Arrival = uint64(i + 1)
		sh.Handle(it)
	}
	if w.Tick != nil {
		advance(clk.Now().Add(10 * time.Second)) // the calls that ended close
	}
	calls := sh.Calls()
	slices.SortFunc(calls, func(a, b *assembly.Call) int {
		return cmp.Or(cmp.Compare(a.FirstNS, b.FirstNS), cmp.Compare(a.CallID, b.CallID))
	})
	for _, c := range calls {
		sh.CloseCall(c, assembly.CloseShutdown, clk.Now())
	}
	return closed, corr
}

// Render turns closed calls into expected/assembly.yaml
// (012 contracts/golden-case.md). Times are microseconds of corrected
// time from the first hop of the case; a correction is shown as the
// amount added to the capture time.
func Render(calls []*assembly.Call, nodes []string, corr *clockcorr.Corrector) golden.Node {
	slices.SortFunc(calls, func(a, b *assembly.Call) int {
		return cmp.Or(cmp.Compare(a.FirstNS, b.FirstNS), cmp.Compare(a.CallID, b.CallID))
	})
	var base int64
	for i, c := range calls {
		if i == 0 || c.FirstNS < base {
			base = c.FirstNS
		}
	}
	out := golden.List{}
	for i, c := range calls {
		m := golden.NewMap().
			Set("call_key", golden.Str("c"+strconv.Itoa(i+1))).
			Set("call_ids", golden.List{golden.Str(c.CallID)}).
			Set("state", golden.Str(string(c.Outcome)))
		if c.Partial {
			m.Set("partial", golden.Bool(true))
		}
		if c.OrderConflict {
			m.Set("order_conflict", golden.Bool(true))
		}
		hops := golden.List{}
		for _, h := range c.Hops {
			o := h.First()
			hm := golden.NewMap().
				Set("seq", golden.Int(int64(h.Seq))).
				Set("t_us", golden.Int((o.CorrectedNS-base)/1000)).
				Set("node", golden.Str(o.Node)).
				Set("src", golden.Addr(o.Src)).
				Set("dst", golden.Addr(o.Dst)).
				Set("transport", golden.Str(transportName(o.Transport))).
				Set("message", golden.Str(h.Line)).
				Set("cseq", golden.Str(fmt.Sprintf("%d %s", h.Key.CSeq, h.Key.CSeqMethod))).
				Set("branch", golden.Str(h.Key.Branch))
			if n := len(h.Observations) - 1; n > 0 {
				hm.Set("merged_duplicates", golden.Int(int64(n)))
			}
			if h.Retransmission {
				hm.Set("retransmission", golden.Bool(true))
			}
			if h.Uncorrected {
				hm.Set("uncorrected", golden.Bool(true))
			}
			if o.Correction.Source != clockcorr.None && o.Correction.OffsetNS != 0 {
				hm.Set("correction", golden.NewMap().
					Set("offset_us", golden.Int(-o.Correction.OffsetNS/1000)).
					Set("source", golden.Str(string(o.Correction.Source))))
			}
			hops = append(hops, hm)
		}
		m.Set("hops", hops)
		out = append(out, m)
	}
	corrections := golden.List{}
	for _, n := range nodes {
		rec, ok := corr.Get(n)
		if !ok || rec.Source == clockcorr.None {
			continue
		}
		cm := golden.NewMap().
			Set("node", golden.Str(n)).
			Set("offset_us", golden.Int(-rec.OffsetNS/1000)).
			Set("source", golden.Str(string(rec.Source)))
		if rec.Source == clockcorr.Estimated {
			cm.Set("estimated_against", golden.Str(rec.EstimatedAgainst)).Set("confidence", golden.Decimal3(rec.Confidence))
		}
		corrections = append(corrections, cm)
	}
	return golden.NewMap().Set("calls", out).Set("corrections", corrections)
}

func transportName(t agentv1.Transport) string {
	switch t {
	case agentv1.Transport_TRANSPORT_TCP:
		return "tcp"
	case agentv1.Transport_TRANSPORT_WS:
		return "ws"
	}
	return "udp"
}
