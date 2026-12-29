// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ladder"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Analysis is the answer of GET /calls/{uuid}/analysis. The measurements are
// made from the stored detail; without it their lists are empty.
type Analysis struct {
	CallUUID     string  `json:"call_uuid"`
	State        string  `json:"state"`         // `live`, `closing` or `stored`
	DetailState  string  `json:"detail_state"`  // as in GET /calls/{uuid}
	Analyzed     bool    `json:"analyzed"`      // the rules were evaluated; false for a call in progress, or stored by a version without rules
	Stored       bool    `json:"stored"`        // the outcomes and findings are those of the close of the call; false when they were evaluated now
	Profile      *string `json:"profile"`       // with which the rules were evaluated
	Version      *int64  `json:"version"`       // of the definitions with which they were evaluated
	LateMessages int     `json:"late_messages"` // messages that arrived after the analysis, which it does not count
	MediaClass   *string `json:"media_class"`   // `both`, `one_way` or `no_media`; null when it could not be observed, or nobody answered

	Session  SessionTimes     `json:"session"`
	Scores   []Score          `json:"scores"` // what each side heard
	Streams  []MeasuredStream `json:"streams"`
	Reports  []EndReport      `json:"reports"` // what the ends reported in RTCP, by source and node
	Segments []Segment        `json:"segments"`
	Series   []Series         `json:"series"`
	Outcomes []RuleOutcome    `json:"outcomes"` // of every rule; empty when the detail has expired
	Findings []Finding        `json:"findings"` // the most severe first

	Provisional []LiveFinding `json:"provisional"` // findings so far of a call in progress; empty once it ended
}

// SessionTimes are the times of the signaling. Those that need a message that
// nobody captured are null.
type SessionTimes struct {
	RingMS     *int64 `json:"ring_ms"`     // from the INVITE to the first ringing
	AnswerMS   *int64 `json:"answer_ms"`   // from the INVITE to the answer
	SRDMS      *int64 `json:"srd_ms"`      // session request delay of RFC 6076
	SRDFailed  bool   `json:"srd_failed"`  // it is that of a call that nobody answered
	SDDMS      *int64 `json:"sdd_ms"`      // session disconnect delay of RFC 6076
	DurationMS *int64 `json:"duration_ms"` // from the answer to the end
}

// Estimate is a MOS from 1 to 5.
type Estimate struct {
	MOS       *float64 `json:"mos"`
	R         *float64 `json:"r"`         // R factor
	Estimated bool     `json:"estimated"` // with the E-model; false when an end reported it
	DelayMS   *float64 `json:"delay_ms"`  // one-way delay used in the estimate
	Delay     *string  `json:"delay"`     // where it comes from: `measured`, `partial` (to one end only) or `assumed`
	Reason    *string  `json:"reason"`    // why there is no value
}

// Score is the MOS of what one side heard.
type Score struct {
	Direction string    `json:"direction"` // of the media: `from_caller` or `from_callee`
	Value     Estimate  `json:"value"`     // the reported one when there is one, and otherwise the estimate
	Own       Estimate  `json:"own"`       // the estimate of this program
	Reported  *Estimate `json:"reported"`  // by the receiver, in RTCP-XR
	Flow      int       `json:"flow"`      // to which it belongs, by its position in the flows of the call
}

// Phase has what a node counted in a part of the call. What cannot be told
// for a part is null.
type Phase struct {
	From             *time.Time `json:"from"`
	To               *time.Time `json:"to"`
	Packets          uint64     `json:"packets"`
	Bytes            uint64     `json:"bytes"`
	Lost             uint64     `json:"lost"`
	LossPercent      *float64   `json:"loss_percent"`
	MaxBurstLoss     *uint64    `json:"max_burst_loss"` // the most packets lost in a row
	Duplicates       uint64     `json:"duplicates"`
	OutOfOrder       uint64     `json:"out_of_order"`
	JitterMS         *float64   `json:"jitter_ms"`      // at the end, as RFC 3550 defines it
	JitterMeanMS     *float64   `json:"jitter_mean_ms"` // over the steps of the series
	JitterMaxMS      *float64   `json:"jitter_max_ms"`
	Silences         uint64     `json:"silences"`
	SilenceTotalMS   float64    `json:"silence_total_ms"`
	SilenceLongestMS *float64   `json:"silence_longest_ms"`
}

// MeasuredStream is a stream as one node measured it.
type MeasuredStream struct {
	Flow       int         `json:"flow"` // position in the flows of the call, from 0
	Node       string      `json:"node"`
	Direction  *string     `json:"direction"` // `from_caller` or `from_callee`; null when no session description tells
	Src        *string     `json:"src"`
	Dst        *string     `json:"dst"`
	MediaIndex uint32      `json:"media_index"`
	SSRC       uint32      `json:"ssrc"`
	Kind       string      `json:"kind"` // `audio`, `video` or `image`
	Codec      *string     `json:"codec"`
	Total      Phase       `json:"total"`
	Early      *Phase      `json:"early"`    // before the answer
	Answered   *Phase      `json:"answered"` // after it
	MOS        Estimate    `json:"mos"`      // at this point
	Thresholds []Threshold `json:"thresholds"`
}

// Threshold is the one in use for a measurement of a stream.
type Threshold struct {
	Metric   string  `json:"metric"` // `loss`, `jitter` or `mos`
	Rule     string  `json:"rule"`   // that has it
	Value    float64 `json:"value"`
	Unit     string  `json:"unit"`
	Origin   string  `json:"origin"`   // `default`, or `set` once an administrator set or confirmed it
	Active   bool    `json:"active"`   // the rule is enabled
	Severity string  `json:"severity"` // of the findings of the rule
}

// EndReport is what the ends reported about a source, as one node captured it.
// Null is "not reported".
type EndReport struct {
	Node         string       `json:"node"`
	SSRC         uint32       `json:"ssrc"`
	Direction    *string      `json:"direction"`
	At           *time.Time   `json:"at"`           // of the newest one
	PacketsSent  *uint64      `json:"packets_sent"` // that the sender says it sent
	Reports      int          `json:"reports"`      // of the receiver
	Lost         *int64       `json:"lost"`         // negative when there were duplicates
	LossPercent  *float64     `json:"loss_percent"`
	JitterMS     *float64     `json:"jitter_ms"` // in the newest one
	JitterMeanMS *float64     `json:"jitter_mean_ms"`
	JitterMaxMS  *float64     `json:"jitter_max_ms"`
	VoIP         *VoIPMetrics `json:"voip"` // of RTCP-XR
}

// VoIPMetrics are those of RFC 3611 in the units that a person reads.
type VoIPMetrics struct {
	LossPercent    *float64 `json:"loss_percent"`
	DiscardPercent *float64 `json:"discard_percent"`
	RoundTripMS    *uint32  `json:"round_trip_ms"`
	EndSystemMS    *uint32  `json:"end_system_ms"`
	R              *float64 `json:"r"`
	MOSListening   *float64 `json:"mos_lq"`
	MOSTalking     *float64 `json:"mos_cq"`
}

// Segment is the first part of the path of a stream where a measurement
// crosses its threshold. A direction with several nodes that cannot be ordered
// has a reason instead.
type Segment struct {
	Direction  string   `json:"direction"`
	MediaIndex uint32   `json:"media_index"`
	Metric     *string  `json:"metric"`      // `loss` or `jitter`
	After      *string  `json:"after"`       // node; null: from the sender
	Before     *string  `json:"before"`      // node; null: up to the receiver, which reported it
	AfterFlow  *int     `json:"after_flow"`  // position in the flows of the call
	BeforeFlow *int     `json:"before_flow"` // position in the flows of the call
	Previous   *float64 `json:"previous"`    // measured where the segment begins
	Measured   *float64 `json:"measured"`    // measured where it ends
	Unit       *string  `json:"unit"`
	Threshold  *float64 `json:"threshold"`
	Origin     *string  `json:"origin"` // of the threshold: `default` or `set`
	Reason     *string  `json:"reason"` // why no segment is indicated
}

// Series is a stream over time, in columns of the same length.
type Series struct {
	Flow     int        `json:"flow"`     // position in the flows of the call
	StartAt  time.Time  `json:"start_at"` // by the clock of the collector
	StepMS   uint32     `json:"step_ms"`
	Packets  []uint32   `json:"packets"`
	Bytes    []uint32   `json:"bytes"`
	Lost     []int32    `json:"lost"`      // negative when packets that were missing arrived later
	JitterMS []*float64 `json:"jitter_ms"` // the largest of each step
	Gaps     []uint32   `json:"gaps"`      // positions, from 0, whose values cover a jump of the counters
}

// RuleOutcome is what one rule gave.
type RuleOutcome struct {
	Rule    string   `json:"rule"`
	Version int      `json:"version"`
	Result  string   `json:"result"`  // `finding`, `not_met` or `not_evaluated`
	Reasons []string `json:"reasons"` // why it was not evaluated
}

// Quantity is a value with its unit.
type Quantity struct {
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Origin *string `json:"origin"` // of a threshold: `default`, or `set` once an administrator set or confirmed it
}

// Finding is a condition of a rule that the call met.
type Finding struct {
	ListedFinding
	Evidence    []string `json:"evidence"`     // `message:SEQ`, `stream:NODE:FLOW`, `report:POSITION` and `range:FROM:TO`, with the positions of GET /calls/{uuid}
	EvidenceCut bool     `json:"evidence_cut"` // there was more than what is kept
}

// ListedFinding is a finding without its evidence.
type ListedFinding struct {
	Rule         string         `json:"rule"`
	Version      int            `json:"version"`
	Severity     string         `json:"severity"` // `info`, `notice`, `warning` or `critical`
	Measured     *Quantity      `json:"measured"`
	Threshold    *Quantity      `json:"threshold"`
	Parameters   map[string]any `json:"parameters"` // of the rule, as they were
	Direction    *string        `json:"direction"`  // `from_caller` or `from_callee`
	Node         *string        `json:"node"`       // null when there are several
	From         *time.Time     `json:"from"`
	To           *time.Time     `json:"to"`
	Confidence   *float64       `json:"confidence"`    // from 0 to 1
	SuppressedBy *string        `json:"suppressed_by"` // ID of the suppression that it falls under

	Acknowledgement *Acknowledgement `json:"acknowledgement"` // null while nobody acknowledged it
}

// evaluations is how many calls are evaluated again at the same time.
const evaluations = 2

func analysisEndpoint() endpoint {
	return endpoint{
		method: http.MethodGet, path: "/calls/{uuid}/analysis", rule: access.Rule{Permission: access.ViewCalls},
		doc:    "The measurements of a call and what the rules gave when it closed. With a profile, what they give now; nothing is stored.",
		params: []param{{name: "profile", doc: "Name of the profile with which to evaluate the call again."}}, records: []accesslog.Action{accesslog.CallOpen}, answer: Analysis{},
		serve: func(c *call) error {
			out, err := c.Analyze(c.vars["uuid"], c.params.Get("profile"))
			if err != nil {
				return err
			}
			return c.answer(http.StatusOK, out)
		},
	}
}

// Analyze opens a call and returns its analysis.
func (c *Caller) Analyze(uuid, profile string) (*Analysis, error) {
	o, err := c.OpenCall(uuid, false)
	if err != nil {
		return nil, err
	}
	return c.Analysis(o, profile)
}

// Analysis returns the measurements of an open call. Without a profile it has
// the outcomes and findings that were stored, and with one those that its
// rules give now.
func (c *Caller) Analysis(o *Opened, profile string) (*Analysis, error) {
	set := c.s.o.Definitions.Current()
	row, d := &o.found.Row, o.found.Detail
	out := &Analysis{
		CallUUID: o.Call.CallUUID, State: o.State, DetailState: o.DetailState, MediaClass: row.MediaClass,
		Scores: []Score{}, Streams: []MeasuredStream{}, Reports: []EndReport{}, Segments: []Segment{}, Series: []Series{}, Outcomes: []RuleOutcome{}, Findings: []Finding{},
		Provisional: liveFindings(o.found.Provisional),
	}
	opt := analysis.Options{}
	switch {
	case profile != "":
		with, ok := set.WithProfile(profile)
		if !ok {
			return nil, errcode.New(errcode.DefinitionNotFound, profile)
		}
		if o.found.State != storage.StateFound {
			return nil, errcode.New(errcode.NoDetailToEvaluate)
		}
		set, opt.Rules = with, rules.All
		release, err := c.turn()
		if err != nil {
			return nil, err
		}
		defer release()
		out.Analyzed, out.Profile, out.Version = true, &profile, new(set.Document().Version)
	case row.AnalysisRef != nil:
		out.Analyzed, out.Stored = true, true
		name, version, _ := cutLast(*row.AnalysisRef, "@")
		out.Profile = &name
		if n, err := strconv.ParseInt(version, 10, 64); err == nil {
			out.Version = &n
		}
	}
	seq := positions(d, o.found.Additions)
	for _, a := range o.found.Additions {
		out.LateMessages += len(a.GetHops())
	}
	list := row.Findings
	if o.found.State == storage.StateFound {
		var r *analysis.Result
		if why := analysis.Protect(func() { r = analysis.Analyze(row, d, set, opt) }); why != "" {
			c.s.o.Log.Error("a call could not be analyzed", "call", o.Call.CallUUID, "error", why)
			return nil, errcode.New(errcode.APIInternal)
		}
		out.measurements(r, d, func(rule int, node string) definitions.Settings {
			return set.Rule(rule, definitions.Of{Tenant: deref(row.Tenant), TenantOut: deref(row.TenantOut), Node: node, Trunk: deref(row.Trunk), TrunkOut: deref(row.TrunkOut)})
		})
		out.MediaClass = text(r.MediaClass)
		if opt.Rules != nil {
			list = analysis.Fit(r.Findings)
			for _, x := range r.Outcomes {
				out.Outcomes = append(out.Outcomes, RuleOutcome{x.Rule, x.Version, x.Result, array(x.Reasons)})
			}
		} else {
			for _, x := range d.GetOutcomes() {
				out.Outcomes = append(out.Outcomes, RuleOutcome{x.GetRule(), int(x.GetVersion()), analysis.ResultName(x.GetResult()), array(x.GetReasons())})
			}
		}
	}
	acks := map[string]*Acknowledgement{}
	if profile == "" && len(list) > 0 {
		var err error
		if acks, err = c.acknowledged(o); err != nil {
			return nil, err
		}
	}
	for i := range list {
		f := finding(&list[i], seq)
		f.Acknowledgement = acks[f.Rule]
		out.Findings = append(out.Findings, f)
	}
	return out, nil
}

// Assistance returns how much the screens may say.
func (c *Caller) Assistance() definitions.AssistanceInUse {
	return c.s.o.Definitions.Current().Assistance()
}

// Profiles are the names with which a call can be evaluated again.
func (c *Caller) Profiles() []string { return c.s.o.Definitions.Current().Profiles() }

// turn waits for one of the evaluations that run at the same time.
func (c *Caller) turn() (release func(), err error) {
	t := time.NewTimer(evaluationWait)
	defer t.Stop()
	select {
	case c.s.evaluating <- struct{}{}:
		return func() { <-c.s.evaluating }, nil
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	case <-t.C:
		return nil, errcode.New(errcode.SearchBusy)
	}
}

const evaluationWait = 2 * time.Second

func cutLast(s, sep string) (before, after string, ok bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

// positions are those of the messages in the answer of a call, by their
// number in the detail: one that arrives late moves others.
func positions(d *callv1.CallDetail, late []*callv1.LateAddition) map[string]int {
	out := map[string]int{}
	for i, h := range ladder.Merge(d, late) {
		if !h.Late {
			out["message:"+strconv.Itoa(int(h.GetSeq()))] = i + 1
		}
	}
	return out
}

func (a *Analysis) measurements(r *analysis.Result, d *callv1.CallDetail, settings func(rule int, node string) definitions.Settings) {
	s := &r.Session
	a.Session = SessionTimes{s.RingMS, s.AnswerMS, s.SRDMS, s.SRDFailed, s.SDDMS, s.DurationMS}
	for i := range r.Scores {
		x := &r.Scores[i]
		o := Score{Direction: x.Direction, Value: estimate(&x.Estimate), Own: estimate(&x.Own), Flow: x.Stream}
		if x.Reported != nil {
			o.Reported = new(estimate(x.Reported))
		}
		a.Scores = append(a.Scores, o)
	}
	for i := range r.Streams {
		x := &r.Streams[i]
		o := MeasuredStream{
			Flow: x.Index, Node: x.Node, Direction: text(x.Direction), Src: address(x.Src), Dst: address(x.Dst), MediaIndex: x.MediaIndex, SSRC: x.SSRC,
			Kind: x.Kind, Codec: text(x.Codec), Total: *phase(&x.Total), Early: phase(x.Early), Answered: phase(x.Answered), MOS: estimate(&x.MOS),
			Thresholds: []Threshold{},
		}
		for _, m := range [...]struct{ metric, rule string }{{"loss", "media.loss"}, {"jitter", "media.jitter"}, {"mos", "media.mos"}} {
			i := definitions.RuleIndex(m.rule)
			v := settings(i, x.Node)
			o.Thresholds = append(o.Thresholds, Threshold{m.metric, m.rule, v.Params[0].Value, definitions.Rules[i].Params[0].Unit, origin(v.Params[0].Origin), v.Enabled, v.Severity.Value.String()})
		}
		a.Streams = append(a.Streams, o)
	}
	for i := range r.Reports {
		x := &r.Reports[i]
		o := EndReport{
			Node: x.Node, SSRC: x.SSRC, Direction: text(x.Direction), At: moment(x.At), PacketsSent: x.Sent, Reports: x.Blocks, Lost: x.Lost,
			LossPercent: x.LossPct, JitterMS: x.JitterMS, JitterMeanMS: x.JitterMeanMS, JitterMaxMS: x.JitterMax,
		}
		if v := x.VoIP; v != nil {
			o.VoIP = &VoIPMetrics{v.LossPct, v.DiscardPct, v.RoundTripMS, v.EndSystemMS, v.R, v.MOSListening, v.MOSTalks}
		}
		a.Reports = append(a.Reports, o)
	}
	for i := range r.Segments {
		x := &r.Segments[i]
		o := Segment{Direction: x.Direction, MediaIndex: x.MediaIndex, Reason: text(x.Reason)}
		if x.Reason == "" {
			o.Metric, o.After, o.Before, o.Previous, o.Measured = text(x.Metric), text(x.After), text(x.Before), x.Previous, &x.Measured
			o.Unit, o.Threshold, o.Origin = &x.Unit, &x.Threshold, new(origin(x.Origin))
			if x.AfterFlow >= 0 {
				o.AfterFlow = &x.AfterFlow
			}
			if x.BeforeFlow >= 0 {
				o.BeforeFlow = &x.BeforeFlow
			}
		}
		a.Segments = append(a.Segments, o)
	}
	a.Series = series(d)
	of := map[int]*MeasuredStream{}
	for i := range a.Streams {
		of[a.Streams[i].Flow] = &a.Streams[i]
	}
	slices.SortStableFunc(a.Series, func(x, y Series) int { // the caller first, and the nodes of a stream together
		a, b := of[x.Flow], of[y.Flow]
		if a == nil || b == nil {
			return 0
		}
		return cmp.Or(cmp.Compare(rank(a.Direction), rank(b.Direction)), cmp.Compare(a.MediaIndex, b.MediaIndex), cmp.Compare(a.SSRC, b.SSRC), cmp.Compare(a.Node, b.Node))
	})
}

func rank(direction *string) int {
	switch {
	case direction == nil:
		return 2
	case *direction == writeq.FromCaller:
		return 0
	}
	return 1
}

func origin(o definitions.Origin) string {
	if o.Set() {
		return writeq.OriginSet
	}
	return writeq.OriginDefault
}

func estimate(e *analysis.Estimate) Estimate {
	return Estimate{e.MOS, e.R, e.Estimated, e.DelayMS, text(e.DelayFrom), text(e.Reason)}
}

func phase(p *analysis.Phase) *Phase {
	if p == nil {
		return nil
	}
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	out := &Phase{
		From: moment(p.From), To: moment(p.To), Packets: p.Packets, Bytes: p.Bytes, Lost: p.Lost, LossPercent: p.LossPct, MaxBurstLoss: p.MaxBurstLoss,
		Duplicates: p.Duplicates, OutOfOrder: p.OutOfOrder, JitterMS: p.JitterMS, JitterMeanMS: p.JitterMeanMS, JitterMaxMS: p.JitterMax,
		Silences: p.Silences, SilenceTotalMS: ms(p.SilenceTotal),
	}
	if p.SilenceLongest != nil {
		out.SilenceLongestMS = new(ms(*p.SilenceLongest))
	}
	return out
}

func moment(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return new(t.UTC())
}

func series(d *callv1.CallDetail) []Series {
	offsets := map[string]int64{}
	for _, c := range d.GetCorrections() {
		offsets[c.GetNodeId()] = c.GetOffsetNs()
	}
	out := []Series{}
	for i, f := range d.GetFlows() {
		s := f.GetSeries()
		n := len(s.GetPackets())
		if n == 0 || len(s.GetBytes()) != n || len(s.GetLost()) != n || len(s.GetJitterUs()) != n {
			continue
		}
		o := Series{
			Flow: i, StartAt: time.Unix(0, s.GetStartNs()-offsets[f.GetNodeId()]).UTC(), StepMS: s.GetStepMs(),
			Packets: s.GetPackets(), Bytes: s.GetBytes(), Lost: s.GetLost(), JitterMS: make([]*float64, n), Gaps: append([]uint32{}, s.GetGap()...),
		}
		for j, us := range s.GetJitterUs() {
			if us >= 0 {
				o.JitterMS[j] = new(float64(us) / 1000)
			}
		}
		out = append(out, o)
	}
	return out
}

// finding writes one for an answer. seq has the positions of the messages.
func finding(f *writeq.Finding, seq map[string]int) Finding {
	out := Finding{ListedFinding: listedFinding(f), Evidence: slices.Clone(array(f.Evidence)), EvidenceCut: f.EvidenceCut}
	for i, e := range out.Evidence {
		if n, ok := seq[e]; ok {
			out.Evidence[i] = "message:" + strconv.Itoa(n)
		}
	}
	return out
}

func listedFinding(f *writeq.Finding) ListedFinding {
	quantity := func(q *writeq.Quantity) *Quantity {
		if q == nil {
			return nil
		}
		return &Quantity{q.Value, q.Unit, text(q.Origin)}
	}
	out := ListedFinding{
		Rule: f.Rule, Version: f.Version, Severity: f.Severity.String(), Measured: quantity(f.Measured), Threshold: quantity(f.Threshold), Parameters: f.Parameters,
		Direction: text(f.Direction), Node: text(f.Node), From: f.From, To: f.To,
		Confidence: f.Confidence, SuppressedBy: text(f.SuppressedBy),
	}
	if out.Parameters == nil {
		out.Parameters = map[string]any{}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
