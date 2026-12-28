// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Analyzer runs once on every closed call, before its detail is encoded, and
// fills what it found in both. A call that it leaves as it is was not
// analyzed.
type Analyzer interface {
	Analyze(r *writeq.CallRecord, d *callv1.CallDetail)
}

// Closer turns closed calls into records. It is safe for use by every
// shard goroutine at once.
type Closer struct {
	push     func(writeq.Record)
	analyzer Analyzer
	enc      *calldetail.Encoder
	rule     atomic.Pointer[storage.DayRule]
	outcomes func(assembly.UUID) []correlation.Outcome

	redirected map[string]*metrics.Counter
}

// New returns a closer handing its records to push. Without an analyzer no
// call is analyzed.
func New(push func(writeq.Record), a Analyzer, reg *metrics.Registry) (*Closer, error) {
	enc, err := calldetail.NewEncoder()
	if err != nil {
		return nil, fmt.Errorf("closer: %w", err)
	}
	cl := &Closer{push: push, analyzer: a, enc: enc, redirected: map[string]*metrics.Counter{}}
	for _, reason := range []string{storage.RedirectImplausible, storage.RedirectComplete} {
		cl.redirected[reason] = reg.Counter("collector_storage_redirected_total", reason)
	}
	cl.SetDayRule(storage.DayRule{})
	return cl, nil
}

// SetDayRule changes when a day counts as complete (SIGHUP).
func (cl *Closer) SetDayRule(r storage.DayRule) { cl.rule.Store(&r) }

// SetOutcomes gives who knows what correlation did with a call. It is not
// asked to do more: a link that is found later counts over what it says. It
// is called before any call closes.
func (cl *Closer) SetOutcomes(f func(assembly.UUID) []correlation.Outcome) { cl.outcomes = f }

// day returns the storage day of a closed call, the same one for its
// record and its late additions.
func (cl *Closer) day(c *assembly.Call) (storage.Date, string) {
	return cl.rule.Load().DayOf(nsTime(c.FirstNS), c.ClosedAt)
}

// Closed builds the record of a call the shard closed and queues it. The
// record must not be changed.
func (cl *Closer) Closed(c *assembly.Call) *writeq.CallRecord {
	r := cl.Record(c)
	if _, reason := cl.day(c); reason != "" {
		cl.redirected[reason].Inc()
	}
	cl.push(r)
	return r
}

// Record builds the summary and compressed detail block of a closed call,
// with its analysis.
func (cl *Closer) Record(c *assembly.Call) *writeq.CallRecord {
	r, d := cl.View(c)
	if cl.analyzer != nil {
		cl.analyzer.Analyze(r, d)
	}
	if cl.outcomes != nil {
		for _, o := range cl.outcomes(c.UUID) {
			d.Correlation = append(d.Correlation, outcomePB(o))
		}
	}
	b, err := cl.enc.Detail(d)
	if err != nil { // only invalid UTF-8 in a string field; raw bytes are bytes
		panic(fmt.Sprintf("closer: detail of call %s: %v", c.UUID, err))
	}
	r.Detail, r.DetailDictID = b.Data, b.DictID
	return r
}

// View builds the summary and the detail of a call without encoding it. A
// copy of a call in progress has no close reason, and its ClosedAt says
// when it was copied.
func (cl *Closer) View(c *assembly.Call) (*writeq.CallRecord, *callv1.CallDetail) {
	r := &writeq.CallRecord{
		UUID: writeq.UUID(c.UUID), CallID: clean(c.CallID, maxCallID), Partial: c.Partial, CloseReason: c.CloseReason,
		FirstAt: nsTime(c.FirstNS), LastAt: nsTime(c.LastNS),
		Caller: text(assembly.UserPart(c.FromURI), maxUser), Callee: text(assembly.UserPart(c.ToURI), maxUser),
		FromURI: text(c.FromURI, maxURI), ToURI: text(c.ToURI, maxURI),
		Nodes: nodeIDs(c.Nodes), Hops: len(c.Hops), Flows: len(c.Flows),
		ReleaseReason: text(c.Reason, maxReason), Q850Cause: q850(c.Reason),
	}
	for _, h := range c.Hops {
		if h.Retransmission {
			r.Retransmissions++
		}
	}
	switch {
	case c.AnsweredNS != 0:
		r.Outcome = opt(assembly.OutcomeAnswered)
	case c.FinalStatus != 0:
		r.Outcome = opt(strconv.Itoa(c.FinalStatus))
	}
	if c.FinalStatus >= 300 {
		st := c.FinalStatus
		r.ReleaseStatus = &st
	}
	r.Overflow = bounded(c.Overflow)
	corr := corrections(c)
	r.Corrections = stored(corr)
	r.Day, _ = cl.day(c)
	summary(r, c)
	return r, Detail(c, corr)
}

// corrections returns the last correction used per node, in node order.
func corrections(c *assembly.Call) []clockcorr.Record {
	last := map[string]clockcorr.Record{}
	for _, h := range c.Hops {
		for i := range h.Observations {
			o := &h.Observations[i]
			r := o.Correction
			if r.NodeID == "" {
				r.NodeID, r.Source = o.Node, clockcorr.None
			}
			last[o.Node] = r
		}
	}
	out := make([]clockcorr.Record, 0, len(last))
	for _, n := range c.Nodes {
		if r, ok := last[n]; ok {
			out = append(out, r)
			delete(last, n)
		}
	}
	for _, r := range last { // nodes of observations only
		out = append(out, r)
	}
	return out
}

// Detail builds the detail block of a call.
func Detail(c *assembly.Call, corr []clockcorr.Record) *callv1.CallDetail {
	d := &callv1.CallDetail{
		Schema: callv1.Schema_SCHEMA_V1, CallUuid: c.UUID[:], Partial: c.Partial, OrderConflict: c.OrderConflict,
		Fingerprints: c.Fingerprints,
	}
	d.Hops = hops(c)
	for _, f := range c.Flows {
		d.Flows = append(d.Flows, &callv1.Flow{NodeId: f.Node, Snapshot: f.Snapshot, SsrcHistory: f.Snapshot.GetSsrcHistory(), AtAnswer: f.AtAnswer, Series: f.Series.Proto()})
	}
	for _, r := range c.RTCP {
		d.Rtcp = append(d.Rtcp, &callv1.RtcpReport{NodeId: r.Node, Form: formPB(r.Form), Report: r.Report})
	}
	if len(c.Overflow) > 0 {
		d.Overflow = c.Overflow
	}
	seen(d, c, corr)
	return d
}

func hops(c *assembly.Call) (out []*callv1.Hop) {
	for _, h := range c.Hops {
		out = append(out, hopPB(h))
	}
	return out
}

// seen adds what the nodes of the call could have seen, and their clocks.
func seen(d *callv1.CallDetail, c *assembly.Call, corr []clockcorr.Record) {
	for _, r := range corr {
		d.Corrections = append(d.Corrections, correctionPB(r))
	}
	for _, p := range c.Coverage {
		basis := callv1.CoverageBasis_COVERAGE_BASIS_SIP
		if p.Basis == assembly.CoverageRTP {
			basis = callv1.CoverageBasis_COVERAGE_BASIS_RTP
		}
		d.Coverage = append(d.Coverage, &callv1.Coverage{NodeId: p.Node, Address: p.Address.AsSlice(), Peer: p.Peer.AsSlice(), Basis: basis})
	}
	for _, x := range c.Drops {
		d.NodeDrops = append(d.NodeDrops, &callv1.NodeDrop{NodeId: x.Node, FromNs: x.FromNS, ToNs: x.ToNS, Reason: x.Reason})
	}
	d.CoverageCut, d.FlowsCut = c.CoverageCut, c.FlowsCut
}

func hopPB(h *assembly.Hop) *callv1.Hop {
	p := &callv1.Hop{Seq: h.Seq, Key: keyPB(h.Key), Retransmission: h.Retransmission, Uncorrected: h.Uncorrected}
	for i := range h.Observations {
		o := &h.Observations[i]
		p.Observations = append(p.Observations, observationPB(o.Node, o.CaptureNS, o.CorrectedNS, o.Correction, o.Src, o.Dst, o.Transport, o.Raw))
	}
	return p
}

func keyPB(k assembly.HopKey) *callv1.HopKey {
	p := &callv1.HopKey{CseqNum: k.CSeq, CseqMethod: k.CSeqMethod, BodyHash: k.BodyHash}
	if k.Branch != "" {
		p.ViaBranch = []byte(k.Branch)
	}
	if k.ToTag != "" {
		p.ToTag = []byte(k.ToTag)
	}
	if k.Method != "" {
		p.Method = &k.Method
	} else if k.Status != 0 {
		st := uint32(k.Status)
		p.Status = &st
	}
	return p
}

func observationPB(node string, captureNS, correctedNS int64, corr clockcorr.Record, src, dst netip.AddrPort, tr agentv1.Transport, raw []byte) *callv1.Observation {
	o := &callv1.Observation{
		NodeId: node, CaptureNs: captureNS, CorrectedNs: correctedNS,
		Src: endpointPB(src), Dst: endpointPB(dst), Transport: tr, Raw: raw,
	}
	if corr.Source == clockcorr.Measured || corr.Source == clockcorr.Estimated {
		o.Correction = correctionPB(corr)
	}
	return o
}

func correctionPB(r clockcorr.Record) *callv1.ClockCorrection {
	p := &callv1.ClockCorrection{NodeId: r.NodeID, OffsetNs: r.OffsetNS, Confidence: float32(r.Confidence), EstimatedAgainst: r.EstimatedAgainst, Samples: r.Samples}
	switch r.Source {
	case clockcorr.Measured:
		p.Source = callv1.CorrectionSource_CORRECTION_SOURCE_MEASURED
	case clockcorr.Estimated:
		p.Source = callv1.CorrectionSource_CORRECTION_SOURCE_ESTIMATED
	default:
		p.Source = callv1.CorrectionSource_CORRECTION_SOURCE_NONE
	}
	return p
}

func outcomePB(o correlation.Outcome) *callv1.CorrelationOutcome {
	p := &callv1.CorrelationOutcome{Method: string(o.Method), Reason: string(o.Reason)}
	switch o.Result {
	case correlation.Linked:
		p.Result = callv1.CorrelationResult_CORRELATION_RESULT_LINKED
	case correlation.None:
		p.Result = callv1.CorrelationResult_CORRELATION_RESULT_NONE
	case correlation.NotEvaluated:
		p.Result = callv1.CorrelationResult_CORRELATION_RESULT_NOT_EVALUATED
	}
	return p
}

func formPB(f string) callv1.RtcpForm {
	switch f {
	case ingest.RTCPBinary:
		return callv1.RtcpForm_RTCP_FORM_BINARY
	case ingest.RTCPHEPJSON:
		return callv1.RtcpForm_RTCP_FORM_HEP_JSON
	}
	return callv1.RtcpForm_RTCP_FORM_UNSPECIFIED
}

// endpointPB converts an address; an invalid one is absent.
func endpointPB(a netip.AddrPort) *agentv1.Endpoint {
	if !a.IsValid() {
		return nil
	}
	return &agentv1.Endpoint{Ip: a.Addr().Unmap().AsSlice(), Port: uint32(a.Port())}
}

// opt is nil for an unknown (empty) value.
func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// q850 reads the cause of a "Q.850;cause=N" Reason header.
func q850(reason string) *int {
	for part := range strings.SplitSeq(reason, ",") {
		proto, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(proto), "Q.850") {
			continue
		}
		for p := range strings.SplitSeq(params, ";") {
			k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
			if strings.EqualFold(strings.TrimSpace(k), "cause") {
				if n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(v), `"`)); err == nil && n >= 0 && n < 128 {
					return &n
				}
			}
		}
	}
	return nil
}

// nsTime converts a corrected time; 0 is unknown and stays the zero time.
func nsTime(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}
