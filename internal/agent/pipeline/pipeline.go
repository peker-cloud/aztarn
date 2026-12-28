// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/flow"
	"github.com/peker-cloud/aztarn/internal/agent/hepout"
	"github.com/peker-cloud/aztarn/internal/agent/instr"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/rtcp"
	"github.com/peker-cloud/aztarn/internal/rtp"
	"github.com/peker-cloud/aztarn/internal/sdp"
	"github.com/peker-cloud/aztarn/internal/sip"
	"github.com/peker-cloud/aztarn/internal/stream"
)

// Config is the part of agent.yaml the pipeline uses.
type Config struct {
	AgentID, BootID string
	Interfaces      []string // names by capture.Packet.Iface

	SIPPorts, WSPorts []uint16
	RTPRanges         []filter.PortRange
	Fragments         bool
	FragmentTable     int

	MaxMessageBytes int
	CustomHeaders   []string
	NonInvite       summary.Mode
	SampleEvery     int
	MaxRows         int
	TCPStreams      int
	TCPBuffer       int

	SilenceThreshold   time.Duration
	FingerprintPackets int
	InProgress         int // streams looked at when others start (007 R-05)
	Timeouts           dialog.Timeouts

	Dialogs, Flows, Candidates int
	FullLength, FullLengthFP   int

	BatchInterval time.Duration
	BatchMaxBytes int
}

// Pipeline owns every table (R-04). All methods run on one goroutine.
type Pipeline struct {
	cfg     Config
	sipPort portSet
	wsPort  portSet
	rtpPort portSet

	dialogs *dialog.Table
	flows   *flow.Table
	window  *flow.Window
	own     *[]netip.Addr // in the window
	summary *summary.Table
	tcp     *stream.Table
	frags   *netpkt.Reassembler
	full    *filter.FullLengthSet
	instr   *instr.Manager
	builder *batch.Builder
	queue   *transport.Queue
	m       *counters

	// Reused per packet.
	pkt     decoded
	msg     sip.Message
	sess    sdp.Session
	hdr     rtp.Header
	rtcpBuf rtcp.Compound
	at      int64
	iface   int
	segment stream.Segment

	onClose   func(*dialog.Dialog)
	onPromote func(*flow.Flow)
	emitTCP   func([]byte)
	tcpWS     bool
	closeSnap []*agentv1.FlowSnapshot
	rtcpPool  rtcpSlabs

	prev     prevCounters
	lastTick int64
	// Clock returns the clock status for the next batch; set by the caller.
	Clock func() *agentv1.ClockStatus
	// Metrics, when set, returns the self metrics to send (every 60 s).
	Metrics func(now int64) *agentv1.AgentMetrics
	// HEP, when set, receives every parsed SIP message and RTCP report
	// for the HEP destinations (R-15); offering never waits.
	HEP    *hepout.Set
	hepRec hepout.Record
	// Addresses are those of this node, set at any time from any goroutine.
	Addresses atomic.Pointer[[]netip.Addr]
}

// offerHEP offers one record to the HEP destinations, if any.
func (p *Pipeline) offerHEP(typ, proto uint8, src, dst netip.AddrPort, corr, payload []byte) {
	if p.HEP == nil || p.HEP.Len() == 0 {
		return
	}
	r := &p.hepRec
	*r = hepout.Record{Type: typ, Proto: proto, Src: src, Dst: dst, TsNs: p.at, CorrelationID: corr, Payload: payload}
	p.HEP.Offer(r)
	*r = hepout.Record{}
}

// portSet is a bitmap of the 65,536 ports.
type portSet [1024]uint64

func (s *portSet) add(p uint16)         { s[p>>6] |= 1 << (p & 63) }
func (s *portSet) has(p uint16) bool    { return s[p>>6]&(1<<(p&63)) != 0 }
func (s *portSet) any(a, b uint16) bool { return s.has(a) || s.has(b) }

// New builds a pipeline. now is the wall clock at start, for the first
// batch window.
func New(cfg Config, q *transport.Queue, reg *metrics.Registry, now int64) (*Pipeline, error) {
	b, err := batch.NewBuilder(cfg.AgentID, cfg.BootID, cfg.BatchInterval, cfg.BatchMaxBytes, now)
	if err != nil {
		return nil, err
	}
	p := &Pipeline{
		cfg:      cfg,
		dialogs:  dialog.NewTable(cfg.Dialogs, cfg.Timeouts),
		flows:    flow.NewTable(cfg.Flows, cfg.Candidates),
		summary:  summary.NewTable(cfg.NonInvite, cfg.SampleEvery, cfg.MaxRows),
		tcp:      stream.NewTable(cfg.TCPStreams, cfg.TCPBuffer),
		frags:    netpkt.NewReassembler(cfg.FragmentTable),
		full:     filter.NewFullLengthSet(cfg.FullLength, cfg.FullLengthFP),
		builder:  b,
		queue:    q,
		m:        newCounters(reg, cfg.Interfaces),
		lastTick: now,
	}
	p.flows.SilenceThresh = cfg.SilenceThreshold
	p.flows.FingerprintN = cfg.FingerprintPackets
	p.openWindow()
	for _, x := range cfg.SIPPorts {
		p.sipPort.add(x)
	}
	for _, x := range cfg.WSPorts {
		p.wsPort.add(x)
	}
	for _, r := range cfg.RTPRanges {
		for x := uint32(r.Lo); x <= uint32(r.Hi); x++ {
			p.rtpPort.add(uint16(x))
		}
	}
	p.onClose = p.dialogClosed
	p.onPromote = p.promoted
	p.emitTCP = p.tcpMessage
	return p, nil
}

// FullLength is the set of endpoints whose RTP the kernel filter returns
// whole; the capture side re-attaches the filter when it is due.
func (p *Pipeline) FullLength() *filter.FullLengthSet { return p.full }

// Dialogs, Flows and Queue are exposed for status and tests.
func (p *Pipeline) Dialogs() *dialog.Table { return p.dialogs }
func (p *Pipeline) Flows() *flow.Table     { return p.flows }

// Packet processes one captured packet.
func (p *Pipeline) Packet(pk *capture.Packet) {
	p.at, p.iface = pk.TS, pk.Iface
	d := &p.pkt
	switch d.decode(pk.LinkType, pk.Data) {
	case decodeTruncated:
		p.drop("truncated", "packet", 1)
		return
	case decodeOther:
		return
	case decodeFragment:
		if !p.cfg.Fragments || !p.reassemble(pk) {
			return
		}
	}
	switch d.proto {
	case netpkt.ProtoUDP:
		p.m.packet(pk.Iface, typeUDP)
		switch {
		case p.sipPort.any(d.sport, d.dport):
			p.m.packet(pk.Iface, typeSIP)
			p.sip(d.payload, summary.UDP)
		case p.rtpPort.any(d.sport, d.dport):
			p.media(pk.WireLen)
		}
	case netpkt.ProtoTCP:
		ws := p.wsPort.any(d.sport, d.dport)
		if !ws && !p.sipPort.any(d.sport, d.dport) {
			return
		}
		p.m.packet(pk.Iface, typeTCP)
		p.segment = stream.Segment{
			At: p.at, Key: stream.Key{Src: netip.AddrPortFrom(d.src, d.sport), Dst: netip.AddrPortFrom(d.dst, d.dport)},
			Seq: d.tcpSeq, Flags: d.tcpFlags, Payload: d.payload, WebSocket: ws,
		}
		p.tcpWS = ws
		p.tcp.Add(&p.segment, p.emitTCP)
	}
}

func (p *Pipeline) reassemble(pk *capture.Packet) bool {
	np, err := netpkt.Decode(pk.LinkType, pk.Data)
	if err != nil {
		p.drop("truncated", "packet", 1)
		return false
	}
	if np.IP.Version != 4 {
		// IPv6 fragments are rare for SIP and RTP; they are counted.
		p.drop("fragment", "packet", 1)
		return false
	}
	before := p.frags.Evicted
	out, err := p.frags.Add(np)
	if n := p.frags.Evicted - before; n > 0 {
		p.drop("fragment_table", "packet", uint64(n))
	}
	if err != nil {
		p.drop("fragment", "packet", 1)
		return false
	}
	if out == nil {
		return false
	}
	return p.pkt.fromNetpkt(out) == decodeOK
}

func (p *Pipeline) tcpMessage(b []byte) {
	tr := summary.TCP
	if p.tcpWS {
		tr = summary.WS
	}
	p.m.packet(p.iface, typeSIP)
	p.sip(b, tr)
}

// drop counts a dropped item in the batch's drop records and the metric.
func (p *Pipeline) drop(reason, kind string, n uint64) {
	p.builder.Drop(reason, kind, n)
	p.m.drop(reason, kind, n)
}

// Run processes blocks until ctx ends or the source is exhausted, running
// the timers once per second. now is the wall clock.
func (p *Pipeline) Run(ctx context.Context, src capture.Source, now func() time.Time) error {
	var pk capture.Packet
	for {
		blk, err := src.Wait(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if blk != nil {
			for blk.Next(&pk) {
				p.Packet(&pk)
			}
			blk.Release()
		}
		p.Tick(now().UnixNano())
	}
}

// Tick runs the timers at most once per second and flushes the batch when
// it is due.
func (p *Pipeline) Tick(now int64) {
	if p.instr != nil {
		p.instr.Tick()
	}
	p.window.Tick(now)
	if now-p.lastTick >= int64(time.Second) {
		p.lastTick = now
		p.dialogs.Tick(now, p.onClose)
		p.flows.ExpireCandidates(now)
		p.tcp.Expire(now)
		p.fingerprintTimeouts(now)
		p.full.Expire(time.Unix(0, now))
		p.gauges()
		p.addresses()
	}
	if p.builder.Due(now) {
		p.Flush(now)
	}
}

// Flush closes the current batch and queues it.
func (p *Pipeline) Flush(now int64) {
	p.snapshots()
	p.tableDrops()
	p.builder.SetNonInvite(batch.NonInvite(p.summary.Flush()))
	if p.Clock != nil {
		p.builder.SetClock(p.Clock())
	}
	if p.Metrics != nil {
		if m := p.Metrics(now); m != nil {
			p.builder.SetMetrics(m)
		}
	}
	e, err := p.builder.Flush(now)
	if err != nil {
		p.m.drop("encode", "batch", 1)
		return
	}
	// The batch is encoded: the RTCP messages of the window can be reused.
	p.rtcpPool.reset()
	dropped, n := p.queue.Push(&transport.Entry{Seq: e.Seq, Encoded: e.Envelope, Counts: e.Counts, Drops: e.Drops, At: now})
	if n > 0 {
		p.queueDrops(dropped)
	}
	p.m.queueBytes(p.queue)
}

// Shutdown closes every dialog with reason shutdown and flushes.
func (p *Pipeline) Shutdown(now int64) {
	if p.instr != nil {
		p.instr.Shutdown()
	}
	p.dialogs.CloseAll(now, dialog.ReasonShutdown, p.onClose)
	p.Flush(now)
}

// Usage is the use of the bounded tables and the active instructions.
type Usage struct {
	Dialogs, Flows, Candidates, FullLength, TCPStreams int
	CaptureActive, LiveActive                          int
}

// Usage returns the current use. It runs on the pipeline goroutine.
func (p *Pipeline) Usage() Usage {
	u := Usage{
		Dialogs: p.dialogs.Len(), Flows: p.flows.Len(), Candidates: p.flows.Candidates(),
		FullLength: p.full.Len(), TCPStreams: p.tcp.Len(),
	}
	if p.instr != nil {
		u.CaptureActive, u.LiveActive = p.instr.Active(instr.Capture), p.instr.Active(instr.Live)
	}
	return u
}

// ResizeQueue applies queue.max_bytes after a reload. Shrinking drops the
// oldest batches at once; their contents go to drops{reason="queue_full"}
// in the next batch.
func (p *Pipeline) ResizeQueue(maxBytes int) {
	if dropped, n := p.queue.SetMax(maxBytes); n > 0 {
		p.queueDrops(dropped)
	}
	p.m.queueBytes(p.queue)
}

func (p *Pipeline) queueDrops(c batch.Counts) {
	// Drop records that were inside the dropped batches travel again (they
	// were already counted in the metrics).
	for _, d := range p.queue.TakeLostDrops() {
		p.builder.Drop(d.GetReason(), d.GetKind(), d.GetCount())
	}
	add := func(kind string, n int) {
		if n > 0 {
			p.drop("queue_full", kind, uint64(n))
		}
	}
	add("sip", c.SIP)
	add("flow_snapshot", c.Flows)
	add("fingerprint", c.Fingerprints)
	add("dialog_close", c.Closes)
	add("rtcp", c.RTCP)
	add("non_invite_row", c.NonInvite)
}

// snapshots adds a cumulative snapshot of every flow with packets since
// the last batch.
func (p *Pipeline) snapshots() {
	since := p.builder.WindowStart()
	p.flows.Each(func(f *flow.Flow) {
		if f.Stats.LastAt < since || f.Stats.Packets == 0 {
			return
		}
		var callID []byte
		if d := p.dialogs.Get(f.Dialog); d != nil {
			callID = d.CallID()
		}
		p.builder.AddFlow(batch.FlowSnapshot(f, p.builder.Copy(callID)))
	})
}

// prevCounters holds cumulative table counters already reported.
type prevCounters struct {
	dialogRefused, dialogEvicted                uint64
	flowRefused, flowEvicted, candExp, candOver uint64
	tcp                                         stream.Counters
	nonInvite                                   uint64
	lookSent, lookNoMatch, notLookedAt          uint64
}

func delta(prev *uint64, cur uint64) uint64 {
	d := cur - *prev
	*prev = cur
	return d
}

// tableDrops turns the tables' cumulative counters into drop records.
func (p *Pipeline) tableDrops() {
	pc := &p.prev
	p.drop("table_full", "dialog", delta(&pc.dialogRefused, p.dialogs.Refused))
	p.m.evict("dialogs", delta(&pc.dialogEvicted, p.dialogs.Evicted))
	fc := &p.flows.Counters
	p.drop("table_full", "flow", delta(&pc.flowRefused, fc.Refused))
	p.m.evict("flows", delta(&pc.flowEvicted, fc.Evicted))
	p.drop("expired", "candidate", delta(&pc.candExp, fc.CandidatesExpired))
	p.drop("table_full", "candidate", delta(&pc.candOver, fc.CandidatesOverflow))
	p.m.inProgress("sent", delta(&pc.lookSent, p.window.Sent))
	p.m.inProgress("no_match", delta(&pc.lookNoMatch, p.window.NoMatch))
	p.m.inProgress("not_looked_at", delta(&pc.notLookedAt, p.window.NotLookedAt))
	tc := p.tcp.Counters
	p.drop("tcp_buffer", "segment", delta(&pc.tcp.BufferOverflow, tc.BufferOverflow))
	p.drop("tcp_held", "segment", delta(&pc.tcp.HeldOverflow, tc.HeldOverflow))
	p.drop("oversized", "sip", delta(&pc.tcp.Oversized, tc.Oversized))
	p.m.evict("tcp_streams", delta(&pc.tcp.StreamsEvicted, tc.StreamsEvicted))
	p.m.resync(delta(&pc.tcp.Resync, tc.Resync))
	p.m.parseError("tls_record", delta(&pc.tcp.TLSRecords, tc.TLSRecords))
	p.m.parseError("websocket", delta(&pc.tcp.BadFrames, tc.BadFrames))
	p.m.nonInviteOverflow(delta(&pc.nonInvite, p.summary.Overflow))
}

func (p *Pipeline) gauges() {
	p.m.tables(p.dialogs.Len(), p.flows.Len(), p.flows.Candidates(), p.full)
}
