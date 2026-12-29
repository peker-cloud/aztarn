// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"cmp"
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Reasons for which a rule was not evaluated, or a value was not estimated
// (R-04). The list is fixed.
const (
	ReasonShort        = "short"
	ReasonNotAnswered  = "not_answered"
	ReasonNoMediaPoint = "no_media_point"
	ReasonNotCovered   = "not_covered"
	ReasonOneDirection = "one_direction_observed"
	ReasonNodeDropped  = "node_dropped"
	ReasonPartial      = "partial_call"
	ReasonOnHold       = "on_hold"
	ReasonNotVoice     = "not_voice"
	ReasonNoRTCP       = "no_rtcp"
	ReasonCodec        = "codec_without_reference"
	ReasonNoSDP        = "no_sdp"
	ReasonPressure     = "pressure"
	ReasonOverflow     = "overflow"
	ReasonFailed       = "failed"
	ReasonDisabled     = "disabled"
)

// Reasons lists them.
var Reasons = []string{
	ReasonShort, ReasonNotAnswered, ReasonNoMediaPoint, ReasonNotCovered, ReasonOneDirection, ReasonNodeDropped, ReasonPartial, ReasonOnHold,
	ReasonNotVoice, ReasonNoRTCP, ReasonCodec, ReasonNoSDP, ReasonPressure, ReasonOverflow, ReasonFailed, ReasonDisabled,
}

// Score is that of what one side heard: the lowest of its media. The
// Estimate is the one that counts: what the receiver reported, and otherwise
// the estimate of this program.
type Score struct {
	Direction string
	Estimate
	Own      Estimate  // of this program
	Reported *Estimate // by the receiver
	Stream   int       // index of its flow in the detail
	Report   int       // index of the report in the detail; -1 without
}

// Result is what the analysis says of a call.
type Result struct {
	Session  Session
	Streams  []Stream
	Reports  []Report
	Segments []Segment
	Scores   []Score

	MediaClass string // writeq.MediaBoth and the others; empty: not observed
	Outcomes   []Outcome
	Findings   []writeq.Finding
}

// Options of an analysis.
type Options struct {
	Rules []Evaluator // by position in definitions.Rules; nil: only measurements
	// Skip is the reason why no rule is evaluated: ReasonPressure. The
	// measurements are always made.
	Skip string
	// Failed is told of a rule that failed. It can be nil.
	Failed func(rule, why string)
	// Only has the positions of the rules to evaluate; nil: all.
	Only []int
	// Suppressing are the suppressions in use at the moment At, which is the
	// end of the call when it is not given. Findings are marked with them.
	Suppressing definitions.Suppressing
	At          time.Time
}

// Analyze measures a call and evaluates the rules. It reads the summary and
// the detail as they are stored and changes neither.
func Analyze(rec *writeq.CallRecord, d *callv1.CallDetail, set *definitions.Set, o Options) *Result {
	c := measure(rec, d, set)
	r := &Result{Session: c.Session, Streams: c.Streams, Reports: c.Reports, Segments: c.segments(c.groups, c.Reports), Scores: c.Scores, MediaClass: c.mediaClass()}
	if o.Rules != nil {
		r.Outcomes, r.Findings = c.evaluate(&o)
	}
	return r
}

// measure reads a call and computes what the rules look at.
func measure(rec *writeq.CallRecord, d *callv1.CallDetail, set *definitions.Set) *Call {
	c := read(rec, d, set)
	c.Streams = c.streams()
	reports, trips := c.reports(c.Streams)
	c.Reports = reports
	for i := range c.Streams {
		s := &c.Streams[i]
		ms, from := delay(s, c.Streams, trips)
		s.MOS = s.estimate(ms, from)
	}
	c.groups = c.points(c.Streams)
	c.Scores = scores(c.groups, reports)
	c.Session = c.session()
	return c
}

// scores takes, for each direction, what the receiver reported, and
// otherwise the estimate at the point nearest to it. With several streams it
// is the lowest.
func scores(groups []group, reports []Report) (out []Score) {
	for _, direction := range []string{writeq.FromCaller, writeq.FromCallee} {
		best, found := Score{Direction: direction}, false
		for i := range groups {
			s := groups[i].receiver()
			if s.Direction != direction {
				continue
			}
			x := Score{Direction: direction, Estimate: s.MOS, Own: s.MOS, Stream: s.Index, Report: -1}
			for j := range reports {
				if v := reports[j].VoIP; v != nil && slices.Contains(s.sources, reports[j].SSRC) {
					if mos := cmp.Or(v.MOSTalks, v.MOSListening); mos != nil {
						x.Reported, x.Report = &Estimate{MOS: mos, R: v.R}, reports[j].Index
						x.Estimate = *x.Reported
					}
				}
			}
			if !found || x.MOS != nil && (best.MOS == nil || *x.MOS < *best.MOS) {
				best, found = x, true
			}
		}
		if found {
			out = append(out, best)
		}
	}
	return out
}

// MOSx100 is the score of the row of the call: the lowest of both
// directions, and whether it was estimated. Both are nil without one.
func (r *Result) MOSx100() (mos *int, estimated *bool) {
	for i := range r.Scores {
		s := &r.Scores[i]
		if s.MOS == nil {
			continue
		}
		if v := int(math.Round(100 * *s.MOS)); mos == nil || v < *mos {
			mos, estimated = &v, new(s.Estimated)
		}
	}
	return mos, estimated
}

// Settings are the values of a rule for a measurement of a node.
func (c *Call) Settings(rule int, node string) definitions.Settings {
	return c.set.Rule(rule, definitions.Of{Tenant: text(c.Rec.Tenant), TenantOut: text(c.Rec.TenantOut), Node: node, Trunk: text(c.Rec.Trunk), TrunkOut: text(c.Rec.TrunkOut)})
}

// Stream returns that of a flow of the detail, or nil.
func (c *Call) Stream(flow int) *Stream {
	if i := slices.IndexFunc(c.Streams, func(s Stream) bool { return s.Index == flow }); i >= 0 {
		return &c.Streams[i]
	}
	return nil
}

// Announced tells whether some description of the call announced an address.
// A server between the ends announces its own on each side.
func (c *Call) Announced(a netip.AddrPort) bool {
	return slices.ContainsFunc(c.offers, func(list []Section) bool {
		return slices.ContainsFunc(list, func(s Section) bool { return s.Addr == a })
	})
}

// EarlyMediaExpected tells whether a trunk of the call sends media before the
// answer.
func (c *Call) EarlyMediaExpected() bool {
	return slices.ContainsFunc(c.set.Document().Trunks, func(t definitions.Trunk) bool {
		return t.EarlyMediaExpected && (t.Name == text(c.Rec.Trunk) || t.Name == text(c.Rec.TrunkOut))
	})
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// FirstNode is the one that observed the call first, under which statistics
// count it.
func (c *Call) FirstNode() string { return firstNode(c.Rec, c.Detail) }

func firstNode(rec *writeq.CallRecord, d *callv1.CallDetail) string {
	if h := d.GetHops(); len(h) > 0 && len(h[0].GetObservations()) > 0 {
		return h[0].GetObservations()[0].GetNodeId()
	}
	if len(rec.Nodes) > 0 {
		return rec.Nodes[0]
	}
	return ""
}

// Fill writes the result in the summary and the detail, before they are
// stored. ref names the definitions that were used.
func (r *Result) Fill(rec *writeq.CallRecord, d *callv1.CallDetail, ref string) {
	rec.AnalysisRef = &ref
	rec.MOSx100, rec.MOSEstimated = r.MOSx100()
	rec.MediaClass = optional(r.MediaClass)
	rec.CountNode = optional(firstNode(rec, d))
	rec.Findings = Fit(r.Findings)
	rec.FindingRules, rec.FindingSeverity = []string{}, nil
	for i := range rec.Findings {
		f := &rec.Findings[i]
		if !slices.Contains(rec.FindingRules, f.Rule) {
			rec.FindingRules = append(rec.FindingRules, f.Rule)
		}
		if f.SuppressedBy == "" && (rec.FindingSeverity == nil || f.Severity > *rec.FindingSeverity) {
			rec.FindingSeverity = &f.Severity
		}
	}
	d.Outcomes = make([]*callv1.RuleOutcome, 0, len(r.Outcomes))
	for _, x := range r.Outcomes {
		d.Outcomes = append(d.Outcomes, &callv1.RuleOutcome{Rule: x.Rule, Version: uint32(x.Version), Result: results[x.Result], Reasons: x.Reasons})
	}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
