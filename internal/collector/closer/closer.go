// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Analyzer runs on every closed call before it is written and returns a
// reference to its output, or nil (spec 006 plugs in here).
type Analyzer interface {
	Analyze(c *assembly.Call) *string
}

// NopAnalyzer is the default: it returns nil.
type NopAnalyzer struct{}

// Analyze implements Analyzer.
func (NopAnalyzer) Analyze(*assembly.Call) *string { return nil }

// Closer turns closed calls into records. It is safe for use by every
// shard goroutine at once.
type Closer struct {
	push     func(writeq.Record)
	analyzer Analyzer
	enc      *zstd.Encoder
}

// New returns a closer handing its records to push.
func New(push func(writeq.Record), a Analyzer) (*Closer, error) {
	if a == nil {
		a = NopAnalyzer{}
	}
	// Two encoders at most: shards close calls far slower than an
	// encoder compresses, and each encoder keeps its buffers.
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithLowerEncoderMem(true),
		zstd.WithEncoderConcurrency(2), zstd.WithWindowSize(1<<20))
	if err != nil {
		return nil, fmt.Errorf("closer: %w", err)
	}
	return &Closer{push: push, analyzer: a, enc: enc}, nil
}

// Closed builds the record of a call the shard closed and queues it.
func (cl *Closer) Closed(c *assembly.Call) {
	r := cl.Record(c)
	r.AnalysisRef = cl.analyzer.Analyze(c)
	cl.push(r)
}

// Record builds the summary and compressed detail block of a closed call.
func (cl *Closer) Record(c *assembly.Call) *writeq.CallRecord {
	r := &writeq.CallRecord{
		UUID: writeq.UUID(c.UUID), CallID: c.CallID, Partial: c.Partial, CloseReason: c.CloseReason,
		FirstAt: nsTime(c.FirstNS), LastAt: nsTime(c.LastNS),
		Caller: opt(assembly.UserPart(c.FromURI)), Callee: opt(assembly.UserPart(c.ToURI)),
		FromURI: opt(c.FromURI), ToURI: opt(c.ToURI),
		Nodes: append([]string{}, c.Nodes...), Hops: len(c.Hops), Flows: len(c.Flows),
		ReleaseReason: opt(c.Reason), Q850Cause: q850(c.Reason),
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
	if len(c.Overflow) > 0 {
		r.Overflow = make(map[string]uint64, len(c.Overflow))
		for k, v := range c.Overflow {
			r.Overflow[k] = v
		}
	}
	corr := corrections(c)
	for _, k := range corr {
		r.Corrections = append(r.Corrections, writeq.Correction{Node: k.NodeID, OffsetNS: k.OffsetNS, Source: string(k.Source), Confidence: k.Confidence})
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(Detail(c, corr))
	if err != nil { // only invalid UTF-8 in a string field; raw bytes are bytes
		panic(fmt.Sprintf("closer: detail of call %s: %v", c.UUID, err))
	}
	r.Detail = cl.enc.EncodeAll(b, nil)
	return r
}

// Decode decompresses and decodes a detail block, rejecting an unknown
// schema (contracts/call-sink.md).
func Decode(detail []byte) (*callv1.CallDetail, error) {
	b, err := decoder.DecodeAll(detail, nil)
	if err != nil {
		return nil, fmt.Errorf("closer: detail: %w", err)
	}
	d := &callv1.CallDetail{}
	if err := proto.Unmarshal(b, d); err != nil {
		return nil, fmt.Errorf("closer: detail: %w", err)
	}
	if d.GetSchema() != callv1.Schema_SCHEMA_V1 {
		return nil, fmt.Errorf("closer: detail schema %d is not known", d.GetSchema())
	}
	return d, nil
}

var decoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(256<<20))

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
	for _, h := range c.Hops {
		d.Hops = append(d.Hops, hopPB(h))
	}
	for _, f := range c.Flows {
		d.Flows = append(d.Flows, &callv1.Flow{NodeId: f.Node, Snapshot: f.Snapshot, SsrcHistory: f.Snapshot.GetSsrcHistory()})
	}
	for _, r := range c.RTCP {
		d.Rtcp = append(d.Rtcp, &callv1.RtcpReport{NodeId: r.Node, Form: formPB(r.Form), Report: r.Report})
	}
	for _, r := range corr {
		d.Corrections = append(d.Corrections, correctionPB(r))
	}
	if len(c.Overflow) > 0 {
		d.Overflow = c.Overflow
	}
	return d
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
