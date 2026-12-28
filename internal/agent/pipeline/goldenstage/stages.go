// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package goldenstage registers the capture agent's golden stages (spec
// 001): sip, counters, rtcp and dialogs. Each runs the pipeline over a
// case's capture with the packet clock and turns the batches into a
// canonical result. The golden suite and `make golden-add` import it.
package goldenstage

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/pipeline"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/golden"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

func init() {
	for name, fn := range map[string]func(*run) golden.Node{
		"sip": sipStage, "counters": countersStage, "rtcp": rtcpStage, "dialogs": dialogsStage,
	} {
		golden.Register(golden.Stage{Name: name, Run: func(in golden.Input) (golden.Node, error) {
			r, err := runCase(in.Case.CapturePath())
			if err != nil {
				return nil, err
			}
			return fn(r), nil
		}})
	}
}

// Config is the pipeline configuration of the golden stages: the
// defaults of agent.yaml with SIP on 5060 and WebSocket on 8080.
func Config() pipeline.Config {
	return pipeline.Config{
		AgentID: "golden", BootID: "golden", Interfaces: []string{"capture"},
		SIPPorts: []uint16{5060}, WSPorts: []uint16{8080}, RTPRanges: []filter.PortRange{{Lo: 10000, Hi: 60000}},
		Fragments: true, FragmentTable: 256, MaxMessageBytes: 65535,
		NonInvite: summary.ModeSummary, SampleEvery: 100, MaxRows: 4096,
		TCPStreams: 1024, TCPBuffer: 64 << 10, SilenceThreshold: time.Second, FingerprintPackets: 20, InProgress: 64,
		Timeouts: dialog.DefaultTimeouts, Dialogs: 5000, Flows: 20000, Candidates: 1024,
		FullLength: 512, FullLengthFP: 128, BatchInterval: time.Second, BatchMaxBytes: 256 << 10,
	}
}

type run struct {
	start   int64
	batches []*agentv1.Batch
}

// runCase runs the pipeline over a capture: the timers tick with the
// packet clock, and every dialog still open at the end closes with reason
// shutdown one second after the last packet.
func runCase(path string) (*run, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := capture.NewFileSource(path, f)
	if err != nil {
		return nil, err
	}
	q := transport.NewQueue(1 << 30)
	var p *pipeline.Pipeline
	r := &run{}
	var pk capture.Packet
	var last int64
	for {
		b, err := src.Wait(context.Background())
		if err != nil {
			break // io.EOF at the end of the file
		}
		for b.Next(&pk) {
			if p == nil {
				r.start = pk.TS
				if p, err = pipeline.New(Config(), q, nil, pk.TS); err != nil {
					return nil, err
				}
			}
			p.Packet(&pk)
			p.Tick(pk.TS)
			last = pk.TS
		}
		b.Release()
	}
	if p == nil {
		return r, nil
	}
	end := last + int64(time.Second)
	p.Tick(end)
	p.Shutdown(end)
	for e := q.Next(); e != nil; e = q.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			return nil, err
		}
		r.batches = append(r.batches, b)
	}
	return r, nil
}

func (r *run) rel(ns int64) golden.Node { return golden.Micros(time.Duration(ns - r.start)) }

func ep(e *agentv1.Endpoint) golden.Node {
	if e == nil {
		return golden.Null()
	}
	a, _ := netip.AddrFromSlice(e.Ip)
	return golden.Addr(netip.AddrPortFrom(a.Unmap(), uint16(e.Port)))
}

func sipStage(r *run) golden.Node {
	var out golden.List
	for _, b := range r.batches {
		for _, m := range b.SipMessages {
			first := m.GetMethod()
			if m.Method == nil {
				first = fmt.Sprint(m.GetStatus())
			}
			out = append(out, golden.NewMap().
				Set("at_us", r.rel(m.TsNs)).
				Set("src", ep(m.Src)).Set("dst", ep(m.Dst)).
				Set("transport", golden.Str(transportName(m.Transport))).
				Set("message", golden.Str(first)).
				Set("call_id", golden.Str(string(m.CallId))).
				Set("cseq", golden.Str(fmt.Sprintf("%d %s", m.GetCseqNum(), m.GetCseqMethod()))).
				Set("bytes", golden.Int(int64(len(m.Raw)))))
		}
	}
	return golden.NewMap().Set("messages", out)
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

// flowNode is the canonical form of a flow's final counters.
func flowNode(f *agentv1.FlowSnapshot) golden.Node {
	s := f.Stats
	jitter := golden.Null()
	if s.JitterMs != nil {
		jitter = golden.Decimal3(*s.JitterMs)
	}
	m := golden.NewMap().
		Set("src", ep(f.Key.Src)).Set("dst", ep(f.Key.Dst)).
		Set("direction", golden.Str(f.Direction.String())).
		Set("media_index", golden.Int(int64(f.MediaIndex))).
		Set("sdp_origin", golden.Str(f.SdpOrigin.String())).
		Set("packets", golden.Int(int64(s.Packets))).
		Set("expected", golden.Int(int64(s.Expected))).
		Set("lost", golden.Int(int64(s.Lost))).
		Set("duplicates", golden.Int(int64(s.Duplicates))).
		Set("out_of_order", golden.Int(int64(s.OutOfOrder))).
		Set("max_burst_loss", golden.Int(int64(s.MaxBurstLoss))).
		Set("ssrc_count", golden.Int(int64(len(f.SsrcHistory)))).
		Set("payload_type", golden.Int(int64(s.PayloadType))).
		Set("payload_type_changes", golden.Int(int64(s.PayloadTypeChanges))).
		Set("clock_rate", golden.Int(int64(s.ClockRate))).
		Set("jitter_ms", jitter).
		Set("silences", golden.Int(int64(s.SilenceCount))).
		Set("rtcp", golden.Str(fmt.Sprintf("sr=%d rr=%d sdes=%d bye=%d xr=%d", f.Rtcp.GetSr(), f.Rtcp.GetRr(), f.Rtcp.GetSdes(), f.Rtcp.GetBye(), f.Rtcp.GetXr())))
	if mm := f.SdpAddressMismatch; mm != nil {
		m.Set("sdp_address_mismatch", golden.NewMap().Set("announced", ep(mm.Announced)).Set("observed", ep(mm.Observed)))
	}
	return m
}

// countersStage lists every flow's final counters, from the dialog close
// records, by call in close order.
func countersStage(r *run) golden.Node {
	var calls golden.List
	for _, b := range r.batches {
		for _, c := range b.DialogCloses {
			var flows golden.List
			for _, f := range c.Flows {
				flows = append(flows, flowNode(f))
			}
			calls = append(calls, golden.NewMap().Set("call_id", golden.Str(string(c.CallId))).Set("flows", flows))
		}
	}
	var fps golden.List
	for _, b := range r.batches {
		for _, f := range b.Fingerprints {
			m := golden.NewMap().
				Set("src", ep(f.Key.Src)).Set("dst", ep(f.Key.Dst)).
				Set("hashes", golden.Int(int64(len(f.Hashes)))).Set("complete", golden.Bool(f.Complete))
			if f.InProgress {
				m.Set("in_progress", golden.Bool(true))
			}
			fps = append(fps, m)
		}
	}
	return golden.NewMap().Set("calls", calls).Set("fingerprints", fps)
}

func rtcpStage(r *run) golden.Node {
	var out golden.List
	for _, b := range r.batches {
		for _, rep := range b.RtcpReports {
			var types golden.List
			for _, p := range rep.Packets {
				types = append(types, golden.Int(int64(p.Type)))
			}
			matched := golden.Null()
			if rep.Flow != nil {
				matched = golden.Str(fmt.Sprintf("%s -> %s", golden.Text(ep(rep.Flow.Src)), golden.Text(ep(rep.Flow.Dst))))
			}
			out = append(out, golden.NewMap().
				Set("at_us", r.rel(rep.TsNs)).Set("src", ep(rep.Src)).Set("dst", ep(rep.Dst)).
				Set("call_id", golden.Str(string(rep.CallId))).Set("flow", matched).
				Set("types", types).Set("encrypted", golden.Bool(rep.Encrypted)))
		}
	}
	return golden.NewMap().Set("reports", out)
}

func dialogsStage(r *run) golden.Node {
	var out golden.List
	for _, b := range r.batches {
		for _, c := range b.DialogCloses {
			answered := golden.Null()
			if c.AnsweredAtNs != nil {
				answered = r.rel(*c.AnsweredAtNs)
			}
			out = append(out, golden.NewMap().
				Set("call_id", golden.Str(string(c.CallId))).
				Set("to_tag", golden.Str(string(c.ToTag))).
				Set("close_reason", golden.Str(c.CloseReason.String())).
				Set("created_at_us", r.rel(c.CreatedAtNs)).
				Set("answered_at_us", answered).
				Set("closed_at_us", r.rel(c.ClosedAtNs)).
				Set("flows", golden.Int(int64(len(c.Flows)))))
		}
	}
	var rows golden.List
	for _, b := range r.batches {
		for _, n := range b.NonInviteSummary {
			a, _ := netip.AddrFromSlice(n.SourceIp)
			rows = append(rows, golden.NewMap().
				Set("source", golden.Str(a.Unmap().String())).Set("method_or_class", golden.Str(n.MethodOrClass)).
				Set("transport", golden.Str(transportName(n.Transport))).Set("count", golden.Int(int64(n.Count))))
		}
	}
	return golden.NewMap().Set("dialogs", out).Set("non_invite", rows)
}
