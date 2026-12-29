// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/pki"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// MaxBatch bounds a batch's uncompressed size.
const MaxBatch = 16 << 20

// Versions lists the protocol versions the collector implements.
var Versions = []uint32{transport.ProtocolVersion}

// Ignored frame kinds, the `kind` label of
// collector_agent_ignored_frames_total.
const (
	IgnoredUnknown           = "unknown"
	IgnoredInstructionResult = "instruction_result"
	IgnoredMediaChunk        = "media_chunk"
)

var decoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(MaxBatch))

// session is one agent session after its Hello.
type session struct {
	s    *Server
	c    *conn
	node string
	boot string
	last uint64 // last applied batch of this boot

	skip, routed int // items of the current batch: already applied, handled

	// Fingerprints of streams that no call had announced yet. A call that is
	// answered at once comes in one batch with them, and the shard may not
	// have read its INVITE. They are tried again after each batch.
	waiting []waiting

	mu    sync.Mutex // held while one frame is handled
	once  sync.Once
	ended bool
}

// closing ends a session with a Reject.
type closing struct {
	code errcode.Code
	msg  string
}

// end sends Reject{code} after the frame being handled (a batch is
// acknowledged first) and closes the connection.
func (ss *session) end(code errcode.Code, msg string) {
	ss.once.Do(func() {
		ss.mu.Lock()
		defer ss.mu.Unlock()
		ss.ended = true
		_ = ss.c.send(reject(code, msg))
		_ = ss.c.c.Close()
	})
}

// addresses are those of the interfaces of a node. An agent of an earlier
// version says none.
func addresses(h *agentv1.Hello) (out []netip.Addr) {
	for _, b := range h.GetAddresses()[:min(len(h.GetAddresses()), transport.MaxAddresses)] {
		if a, ok := netip.AddrFromSlice(b); ok && !a.IsLoopback() && !a.IsUnspecified() {
			out = append(out, a.Unmap())
		}
	}
	return out
}

func (s *Server) session(ctx context.Context, c *conn, node string) {
	_ = c.c.SetReadDeadline(time.Now().Add(s.HelloTimeout))
	r := transport.NewReader(c.c)
	var f agentv1.Frame
	if r.Read(&f) != nil {
		return
	}
	h := f.GetHello()
	if h == nil {
		return
	}
	if h.GetNodeId() != node {
		s.refused(RefusedNodeMismatch)
		_ = c.send(reject(errcode.AgentCertRevoked, "node ID does not match the certificate"))
		return
	}
	version := uint32(0)
	for _, v := range h.GetProtocolVersions() {
		if slices.Contains(Versions, v) && v > version {
			version = v
		}
	}
	if version == 0 {
		s.refused(RefusedVersion)
		_ = c.send(reject(errcode.AgentNoCommonVersion, "no common protocol version"))
		return
	}
	ss := &session{s: s, c: c, node: node, boot: h.GetBootId()}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		_ = c.send(reject(errcode.AgentCollectorOverloaded, "collector stopping"))
		return
	}
	old := s.sessions[node]
	s.sessions[node] = ss
	s.d.Metrics.Gauge("collector_agents_connected").Set(float64(len(s.sessions)))
	s.mu.Unlock()
	if old != nil {
		if s.d.Events != nil {
			s.d.Events(observe.Event{Type: observe.EventNodeReplaced, Subject: node, Value: 1})
		} else {
			s.d.Log.Warn("agent session replaced by a newer session", "code", errcode.CollectorNodeReplaced.ID(), "node", node)
		}
		old.end(errcode.CollectorNodeReplaced, "replaced by a newer session")
	}
	defer s.closed(ss)
	if s.d.Addresses != nil {
		s.d.Addresses(node, addresses(h))
	}

	resume := s.d.Store.Resume(node, ss.boot)
	if resume > 0 {
		ss.last = resume - 1
	}
	rec, _ := s.d.Store.Get(node)
	caps := h.GetCapabilities()
	s.d.Nodes.Update(node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
		if old != nil {
			st.ReplacedSessions++
		}
		if st.BootID != ss.boot {
			st.Drops = nil
		}
		st.Connection, st.ProtocolVersion, st.BootID, st.LastAppliedSeq = nodes.Connected, version, ss.boot, ss.last
		st.Capabilities = &nodes.Capabilities{Capture: caps.GetCapture(), Live: caps.GetLive()}
		if rec.Cert.Serial != "" {
			st.Cert = &nodes.Cert{Serial: rec.Cert.Serial, NotAfter: rec.Cert.NotAfter}
		}
	})
	s.d.Log.Info("agent connected", "node", node, "boot_id", ss.boot, "agent_version", h.GetAgentVersion(), "resume_from_seq", resume)
	if c.send(&agentv1.Frame{Msg: &agentv1.Frame_HelloAck{HelloAck: &agentv1.HelloAck{
		ProtocolVersion: version, ServerTimeNs: s.d.Clock.Now().UnixNano(), ResumeFromSeq: resume,
	}}}) != nil {
		return
	}

	for {
		_ = c.c.SetReadDeadline(time.Now().Add(s.IdleTimeout))
		f := new(agentv1.Frame)
		if err := r.Read(f); err != nil {
			if errcode.Is(err, errcode.AgentBadFrame) {
				ss.end(errcode.AgentBadFrame, "frame does not decode")
			}
			return
		}
		recv := s.d.Clock.Now()
		ss.mu.Lock()
		if ss.ended {
			ss.mu.Unlock()
			return
		}
		cl := ss.handle(ctx, f, recv)
		ss.mu.Unlock()
		if cl != nil {
			ss.end(cl.code, cl.msg)
			return
		}
	}
}

// closed removes an ended session.
func (s *Server) closed(ss *session) {
	_ = ss.c.c.Close()
	s.d.Metrics.Counter("collector_drops_total", ingest.ReasonUnmatchedFlow).Add(uint64(len(ss.waiting)))
	s.mu.Lock()
	current := s.sessions[ss.node] == ss
	if current {
		delete(s.sessions, ss.node)
	}
	s.d.Metrics.Gauge("collector_agents_connected").Set(float64(len(s.sessions)))
	s.mu.Unlock()
	if !current {
		return
	}
	revoked := s.d.Store.Revoked(ss.node)
	s.d.Nodes.Update(ss.node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
		st.Connection = nodes.Disconnected
		if revoked {
			st.Connection = nodes.Revoked
		}
	})
	s.d.Log.Info("agent disconnected", "node", ss.node)
}

func (ss *session) handle(ctx context.Context, f *agentv1.Frame, recv time.Time) *closing {
	s := ss.s
	switch m := f.Msg.(type) {
	case *agentv1.Frame_ClockProbe:
		_ = ss.c.send(&agentv1.Frame{Msg: &agentv1.Frame_ClockReply{ClockReply: &agentv1.ClockReply{
			Id: m.ClockProbe.GetId(), T1Ns: m.ClockProbe.GetT1Ns(), T2Ns: recv.UnixNano(), T3Ns: s.d.Clock.Now().UnixNano(),
		}}})
	case *agentv1.Frame_Batch:
		return ss.batch(ctx, m.Batch)
	case *agentv1.Frame_RenewRequest:
		return ss.renew(m.RenewRequest.GetCsrDer())
	case *agentv1.Frame_Ping:
		_ = ss.c.send(&agentv1.Frame{Msg: &agentv1.Frame_Pong{Pong: &agentv1.Pong{SentNs: m.Ping.GetSentNs()}}})
	case *agentv1.Frame_InstructionResult:
		s.d.Metrics.Counter("collector_agent_ignored_frames_total", IgnoredInstructionResult).Inc()
	case *agentv1.Frame_MediaChunk:
		s.d.Metrics.Counter("collector_agent_ignored_frames_total", IgnoredMediaChunk).Inc()
	default:
		s.d.Metrics.Counter("collector_agent_ignored_frames_total", IgnoredUnknown).Inc()
	}
	return nil
}

func (ss *session) renew(csr []byte) *closing {
	s := ss.s
	if s.d.Store.Revoked(ss.node) {
		return &closing{errcode.AgentCertRevoked, "node revoked"}
	}
	x, err := s.d.Authority.Issue(csr, ss.node)
	if err != nil {
		if !errors.Is(err, pki.ErrCSR) {
			s.d.Log.Error("certificate renewal", "node", ss.node, "error", err)
		}
		return &closing{errcode.AgentBadFrame, "invalid certificate request"}
	}
	rec := state.Cert{Serial: pki.Serial(x), NotAfter: x.NotAfter}
	if err := s.d.Store.Renewed(ss.node, rec); err != nil {
		if !errcode.Is(err, errcode.CollectorNodeUnknown) {
			s.d.Log.Error("renewal not recorded", "node", ss.node, "error", err)
			return &closing{errcode.AgentCollectorOverloaded, "renewal not recorded"}
		}
		// A node missing from the store (restored from an older copy) is
		// recorded again.
		if err := s.d.Store.Enroll(ss.node, rec, s.d.Clock.Now()); err != nil {
			s.d.Log.Error("renewal not recorded", "node", ss.node, "error", err)
			return &closing{errcode.AgentCollectorOverloaded, "renewal not recorded"}
		}
	}
	s.d.Nodes.Update(ss.node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
		st.Cert = &nodes.Cert{Serial: rec.Serial, NotAfter: rec.NotAfter}
	})
	s.d.Log.Info("agent certificate renewed", "node", ss.node, "serial", rec.Serial)
	_ = ss.c.send(&agentv1.Frame{Msg: &agentv1.Frame_RenewOk{RenewOk: &agentv1.RenewOK{CertificateDer: x.Raw}}})
	return nil
}

// DecodeBatch checks and decodes a batch envelope: zstd, at most MaxBatch
// bytes uncompressed.
func DecodeBatch(env *agentv1.BatchEnvelope) (*agentv1.Batch, error) {
	if env.GetCodec() != agentv1.Codec_CODEC_ZSTD {
		return nil, errors.New("agentsrv: unknown batch codec")
	}
	if env.GetUncompressedSize() > MaxBatch {
		return nil, errTooLarge
	}
	raw, err := decoder.DecodeAll(env.GetData(), make([]byte, 0, env.GetUncompressedSize()))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxBatch {
		return nil, errTooLarge
	}
	b := new(agentv1.Batch)
	if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, b); err != nil {
		return nil, err
	}
	return b, nil
}

func (ss *session) batch(ctx context.Context, env *agentv1.BatchEnvelope) *closing {
	s := ss.s
	b, err := DecodeBatch(env)
	if err != nil {
		return &closing{errcode.AgentBadFrame, "batch does not decode"}
	}
	if b.GetAgentId() != ss.node || b.GetBootId() != ss.boot || b.GetSeq() != env.GetSeq() {
		return &closing{errcode.AgentBadFrame, "batch does not match the session"}
	}
	ack := &agentv1.Frame{Msg: &agentv1.Frame_Ack{Ack: &agentv1.Ack{UpToSeq: b.GetSeq()}}}
	if b.GetSeq() <= ss.last {
		_ = ss.c.send(ack) // applied before: acknowledged again only
		return nil
	}
	// A batch sent again after an overload continues after the items the
	// shards already took, so none is applied twice.
	done, resumed := s.takeProgress(ss.node, ss.boot, b.GetSeq())
	if !resumed {
		ss.apply(b)
	}
	rctx, cancel := context.WithTimeout(ctx, s.RouteTimeout)
	defer cancel()
	ss.skip, ss.routed = done, 0
	if err := ss.route(rctx, b); err != nil {
		// The shards did not take the items in time: the batch is not
		// acknowledged, and the agent keeps it and sends it again.
		s.keepProgress(ss.node, progress{boot: ss.boot, seq: b.GetSeq(), items: ss.routed})
		s.d.Log.Warn("shard inboxes full; agent session closed", "code", errcode.AgentCollectorOverloaded.ID(), "node", ss.node,
			"seq", b.GetSeq(), "waited", s.RouteTimeout.String())
		return &closing{errcode.AgentCollectorOverloaded, "collector overloaded"}
	}
	ss.last = b.GetSeq()
	s.d.Store.Applied(ss.node, ss.boot, ss.last)
	now := s.d.Clock.Now()
	s.d.Nodes.Update(ss.node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
		st.LastAppliedSeq, st.LastDataAt = ss.last, now
	})
	_ = ss.c.send(ack)
	return nil
}

// apply takes the batch's clock status and drop records.
func (ss *session) apply(b *agentv1.Batch) {
	s := ss.s
	if cs := b.GetClock(); cs != nil {
		host := &nodes.HostClock{}
		if cs.Synchronized != nil {
			v := cs.GetSynchronized()
			host.Synchronized = &v
		}
		if cs.EstimatedErrorUs != nil {
			v := cs.GetEstimatedErrorUs() * 1000
			host.EstErrorNS = &v
		}
		if cs.MaxErrorUs != nil {
			v := cs.GetMaxErrorUs() * 1000
			host.MaxErrorNS = &v
		}
		if cs.CollectorOffsetNs != nil {
			// The agent reports collector − agent; the correction uses
			// node − collector (research R-10).
			at := s.d.Clock.Now()
			if cs.ProbeAtNs != nil {
				at = time.Unix(0, cs.GetProbeAtNs()+cs.GetCollectorOffsetNs())
			}
			s.d.Corrector.Measured(ss.node, at, -cs.GetCollectorOffsetNs())
		}
		rec, ok := s.d.Corrector.Get(ss.node)
		s.d.Nodes.Update(ss.node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
			st.HostClock = host
			if ok {
				st.Clock = &nodes.Clock{OffsetNS: rec.OffsetNS, Source: string(rec.Source), Confidence: rec.Confidence, EstimatedAgainst: rec.EstimatedAgainst}
			}
		})
	}
	if m := b.GetMetrics(); m != nil {
		am := agentMetrics(m)
		s.d.Nodes.Update(ss.node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) { st.AgentMetrics = am })
	}
	ss.lost(b)
	for _, d := range b.GetDrops() {
		s.d.Nodes.AgentDrops(ss.node, ss.boot, d.GetReason(), d.GetCount())
		s.d.Metrics.Counter("collector_agent_drops_total", d.GetReason()).Add(d.GetCount())
	}
}

// progress is how far a batch got before its session closed with AZ-1020:
// the first items items were routed, and its clock, metrics and drop
// records were applied. The agent keeps the encoded batch, so the batch
// sent again has the same items in the same order.
type progress struct {
	boot  string
	seq   uint64
	items int
}

func (s *Server) keepProgress(node string, p progress) {
	s.mu.Lock()
	s.partial[node] = p
	s.mu.Unlock()
}

// takeProgress returns the progress of a batch and forgets the node's: any
// other batch means that the agent moved on.
func (s *Server) takeProgress(node, boot string, seq uint64) (items int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, found := s.partial[node]
	delete(s.partial, node)
	if !found || p.boot != boot || p.seq != seq {
		return 0, false
	}
	return p.items, true
}

// route converts and routes every item of a batch; it fails only when
// ctx ends while an inbox is full.
func (ss *session) route(ctx context.Context, b *agentv1.Batch) error {
	node := ss.node
	for _, m := range b.GetSipMessages() {
		it, err := ingest.FromAgentSIP(node, m)
		if err := ss.send(ctx, it, err); err != nil {
			return err
		}
	}
	for _, f := range b.GetFlowSnapshots() {
		it, err := ingest.FromFlowSnapshot(node, f)
		if err := ss.send(ctx, it, err); err != nil {
			return err
		}
	}
	for _, r := range b.GetRtcpReports() {
		it, err := ingest.FromRTCP(ingest.SourceAgent, node, ingest.RTCPBinary, r)
		if err := ss.send(ctx, it, err); err != nil {
			return err
		}
	}
	for _, d := range b.GetDialogCloses() {
		it, err := ingest.FromDialogClose(node, d)
		if err := ss.send(ctx, it, err); err != nil {
			return err
		}
	}
	for _, f := range b.GetFingerprints() {
		if err := ss.send(ctx, ingest.FromFingerprint(node, f), nil); err != nil {
			return err
		}
	}
	for _, r := range b.GetNonInviteSummary() {
		it := ingest.FromNonInvite(node, r) // not routed to a shard: counted here
		ss.s.d.Metrics.Counter("collector_ingest_items_total", it.Kind.String(), ingest.SourceAgent.String()).Inc()
		if ss.s.d.NonInvite != nil {
			ss.s.d.NonInvite(it)
		}
	}
	return ss.again(ctx)
}

// maxWaiting is how many fingerprints wait for their call, and waitTime how
// long: a busy agent sends several batches in a second.
const (
	maxWaiting = 1024
	waitTime   = 2 * time.Second
)

// waiting is a fingerprint without a call yet.
type waiting struct {
	it    ingest.Item
	since time.Time
}

// again routes the fingerprints that waited since an earlier batch.
func (ss *session) again(ctx context.Context) error {
	now := ss.s.d.Clock.Now()
	for i := 0; i < len(ss.waiting); {
		w := &ss.waiting[i]
		err := ss.s.d.Router.Route(ctx, w.it)
		switch {
		case errors.Is(err, ingest.ErrUnmatched):
			if now.Sub(w.since) < waitTime {
				i++
				continue
			}
			ss.s.d.Metrics.Counter("collector_drops_total", ingest.ReasonUnmatchedFlow).Inc()
		case err != nil && !errors.Is(err, ingest.ErrNotOwned):
			return err
		}
		ss.waiting = slices.Delete(ss.waiting, i, i+1)
	}
	return nil
}

// send routes one converted item. Refused and unmatched items are
// counted drops; only a full inbox until ctx ends is an error.
func (ss *session) send(ctx context.Context, it ingest.Item, convErr error) (err error) {
	if ss.routed < ss.skip {
		ss.routed++ // applied before the overload
		return nil
	}
	defer func() {
		if err == nil {
			ss.routed++
		}
	}()
	m := ss.s.d.Metrics
	if convErr != nil {
		if r, ok := errors.AsType[*ingest.Refused](convErr); ok {
			m.Counter("collector_drops_total", r.Reason).Inc()
		}
		return nil
	}
	err = ss.s.d.Router.Route(ctx, it)
	switch {
	case err == nil:
		return nil // counted by the shard
	case errors.Is(err, ingest.ErrUnmatched) && it.Kind == ingest.KindFingerprint && len(ss.waiting) < maxWaiting:
		ss.waiting = append(ss.waiting, waiting{it, ss.s.d.Clock.Now()})
		return nil
	case errors.Is(err, ingest.ErrUnmatched):
		m.Counter("collector_drops_total", ingest.ReasonUnmatchedFlow).Inc()
		return nil
	case errors.Is(err, ingest.ErrNotOwned):
		return nil // 003 forwards it to its owner
	}
	return err
}

// lost tells the log of drops what is missing in this batch or before it,
// for the calls of that time (spec 006 R-04).
func (ss *session) lost(b *agentv1.Batch) {
	s := ss.s
	if s.d.Drops == nil {
		return
	}
	at := func(ns int64) int64 {
		c, _ := s.d.Corrector.Correct(ss.node, ns)
		return c
	}
	s.d.Drops.Window(ss.node, ss.boot, b.GetSeq(), at(b.GetWindowStartNs()), at(b.GetWindowEndNs()))
	for _, d := range b.GetDrops() {
		// The other records are not media that is missing: packets that were
		// not RTP, parts of SIP messages, candidates that expired, or the
		// batches that the sequence already misses.
		if d.GetReason() == "table_full" && d.GetKind() != "dialog" {
			s.d.Drops.Add(ss.node, at(d.GetWindowStartNs()), at(d.GetWindowEndNs()), nodes.DropTable)
		}
	}
	if m := b.GetMetrics(); m != nil {
		var n float64
		for _, c := range m.GetCounters() {
			if c.GetName() == "kernel_drops_total" {
				n += c.GetValue()
			}
		}
		s.d.Drops.Kernel(ss.node, ss.boot, at(m.GetAtNs()), uint64(n))
	}
}

// agentMetrics converts an agent metrics snapshot for the node status.
func agentMetrics(m *agentv1.AgentMetrics) *nodes.AgentMetrics {
	out := &nodes.AgentMetrics{At: time.Unix(0, m.GetAtNs()).UTC()}
	conv := func(in []*agentv1.Metric) map[string]float64 {
		if len(in) == 0 {
			return nil
		}
		r := make(map[string]float64, min(len(in), nodes.MaxAgentSeries))
		for _, x := range in {
			if len(r) >= nodes.MaxAgentSeries {
				break
			}
			if k, ok := seriesKey(x); ok {
				r[k] = x.GetValue()
			}
		}
		return r
	}
	out.Counters, out.Gauges = conv(m.GetCounters()), conv(m.GetGauges())
	return out
}

var inValue = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// seriesKey is as in the Prometheus text format. Names that it does not
// accept, or that the collector adds, have none.
func seriesKey(x *agentv1.Metric) (string, bool) {
	var b strings.Builder
	valid := func(s string) bool {
		return s != "" && s != "node" && !strings.ContainsFunc(s, func(r rune) bool { return (r < 'a' || r > 'z') && r != '_' })
	}
	if !valid(x.GetName()) {
		return "", false
	}
	b.WriteString(x.GetName())
	if len(x.GetLabels()) > 0 {
		b.WriteByte('{')
		for i, l := range x.GetLabels() {
			if i > 0 {
				b.WriteByte(',')
			}
			if !valid(l.GetName()) {
				return "", false
			}
			b.WriteString(l.GetName())
			b.WriteString(`="`)
			b.WriteString(inValue.Replace(l.GetValue()))
			b.WriteByte('"')
		}
		b.WriteByte('}')
	}
	return b.String(), true
}
