// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"iter"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/ladder"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Call is the row of a call. What is not known is null.
type Call struct {
	CallUUID        string            `json:"call_uuid"`    // identifies the call in Aztarn
	CallID          string            `json:"call_id"`      // Call-ID of its first dialog
	Partial         bool              `json:"partial"`      // seen from the middle on
	CloseReason     *string           `json:"close_reason"` // `bye`, `cancel`, `failure_response`, `no_media`, `session_timer`, `max_duration`, `unanswered`, `evicted` or `collector_shutdown`; null while it goes on
	FirstAt         time.Time         `json:"first_at"`     // first message
	AnsweredAt      *time.Time        `json:"answered_at"`  // first 2xx to the INVITE
	EndedAt         *time.Time        `json:"ended_at"`     // last message or packet; null while it goes on
	Caller          *string           `json:"caller"`       // user part of the From header
	Callee          *string           `json:"callee"`       // user part of the To header
	FromURI         *string           `json:"from_uri"`
	ToURI           *string           `json:"to_uri"`
	Src             *string           `json:"src"`            // first sender, as address:port
	Dst             *string           `json:"dst"`            // last receiver, as address:port
	NodeIDs         []string          `json:"node_ids"`       // every node that observed it
	Outcome         *string           `json:"outcome"`        // `answered`, or the final status
	FinalStatus     *int              `json:"final_status"`   // final response to the INVITE
	ReleasedBy      *string           `json:"released_by"`    // `caller`, `callee` or `network`
	ReleaseStatus   *int              `json:"release_status"` // the final status, from 300 on
	ReleaseReason   *string           `json:"release_reason"` // Reason header, as captured
	Q850Cause       *int              `json:"q850_cause"`     // Q.850 cause in the Reason header
	SRDMS           *int64            `json:"srd_ms"`         // milliseconds from the INVITE to 180, 183 or 200
	DurationMS      *int64            `json:"duration_ms"`    // milliseconds from the answer to the end
	UserAgents      []string          `json:"user_agents"`    // at most 8
	Codecs          []string          `json:"codecs"`         // the negotiated ones
	RTPFromCaller   *RTPTotals        `json:"rtp_from_caller"`
	RTPFromCallee   *RTPTotals        `json:"rtp_from_callee"`
	Messages        int               `json:"messages"` // how many messages, retransmissions included
	Retransmissions int               `json:"retransmissions"`
	Flows           int               `json:"flows"`    // how many media flows
	Overflow        map[string]uint64 `json:"overflow"` // messages beyond the limits of a call, by method

	Whose
	MOS             *float64  `json:"mos"`              // the lowest of both directions
	MOSEstimated    *bool     `json:"mos_estimated"`    // false when the receiver reported it
	MediaClass      *string   `json:"media_class"`      // `both`, `one_way` or `no_media`; null when it could not be observed, or nobody answered
	Destination     *string   `json:"destination"`      // group of the called number when the call was stored
	CountNode       *string   `json:"count_node"`       // the node that observed it first, under which statistics count it
	Findings        *[]string `json:"findings"`         // rules with a finding, suppressed ones included; null when it was not analyzed
	FindingSeverity *string   `json:"finding_severity"` // the highest that is not suppressed: `info`, `notice`, `warning` or `critical`
	AnalysisRef     *string   `json:"analysis_ref"`     // profile and version of the definitions of the analysis; null when it was not analyzed

	Legs     *int `json:"legs"`      // how many legs its whole call has, this one included; null without linked legs
	LegsMore bool `json:"legs_more"` // there may be others
}

// RTPTotals are the counters of one direction, from the node that saw most
// of it.
type RTPTotals struct {
	Packets     uint64   `json:"packets"`
	Bytes       uint64   `json:"bytes"`
	Lost        uint64   `json:"lost"`         // expected packets that did not arrive
	LossPercent *float64 `json:"loss_percent"` // of the expected packets
	JitterMS    *float64 `json:"jitter_ms"`
}

// FoundCall is a call of a search.
type FoundCall struct {
	Call
	Detail     string `json:"detail"`     // `stored`, or `expired` when only this row is left
	Rehydrated bool   `json:"rehydrated"` // brought back from the archive
}

// Range is the absolute range of an answer.
type Range struct {
	From    time.Time `json:"from"`    // included
	To      time.Time `json:"to"`      // not included
	Default bool      `json:"default"` // whether the request had none
}

// PageInfo says what a page covers.
type PageInfo struct {
	Range        Range      `json:"range"`
	Partial      bool       `json:"partial"`       // the search ended before it covered the range
	Reason       *string    `json:"reason"`        // of a partial page: `timeout` or `day_dropped`
	CompleteFrom time.Time  `json:"complete_from"` // every match from here on was returned
	OldestStored *time.Time `json:"oldest_stored"` // start of the oldest stored day, when the range starts before it
	DataSince    *time.Time `json:"data_since"`    // when the first of your tenants got its first trunk or node, when the range starts before it; there are no calls of before
	NotMeasured  []string   `json:"not_measured"`  // fields of the query that this version does not measure
	Next         *string    `json:"next"`          // cursor of the next page; null after the last one
	TookMS       int64      `json:"took_ms"`
}

// Calls is the answer of GET /calls.
type Calls struct {
	Calls []FoundCall `json:"calls"`
	PageInfo
}

// CallDetail is the answer of GET /calls/{uuid}.
type CallDetail struct {
	CallHead
	Messages []Message `json:"messages"` // in causal order
}

// CallHead is a CallDetail without its messages.
type CallHead struct {
	State         string            `json:"state"` // `live`, `closing` (waiting to be stored) or `stored`
	Call          Call              `json:"call"`
	DetailState   string            `json:"detail_state"`   // `found`, `detail_expired`, `detail_unreadable` or `detail_too_large`
	Archived      bool              `json:"archived"`       // its day is in the archive
	Rehydrated    bool              `json:"rehydrated"`     // brought back from the archive
	OrderConflict bool              `json:"order_conflict"` // the corrected times contradict the order that SIP requires
	Overflow      map[string]uint64 `json:"overflow"`       // messages beyond the limits of a call, by method
	RawWithheld   *string           `json:"raw_withheld"`   // why there is no captured text: `permission` or `request`
	Corrections   []Correction      `json:"corrections"`
	Flows         []Flow            `json:"flows"`
	RTCP          []RTCP            `json:"rtcp"`
}

// Message is a SIP message, once for every node that captured it.
type Message struct {
	Seq            int           `json:"seq"`         // position in the answer, from 1
	Method         *string       `json:"method"`      // of a request
	Status         *int          `json:"status"`      // of an answer
	CSeq           uint32        `json:"cseq"`        // number of the CSeq header
	CSeqMethod     string        `json:"cseq_method"` // method of the CSeq header
	Retransmission bool          `json:"retransmission"`
	Late           bool          `json:"late"`        // it arrived after the call was stored
	KeysHidden     bool          `json:"keys_hidden"` // its text has media keys, shown as `[hidden]`: seeing them needs `audio.listen`
	Observations   []Observation `json:"observations"`
}

// Observation is a message as one node captured it.
type Observation struct {
	Node        string    `json:"node"`
	CapturedAt  time.Time `json:"captured_at"`  // by the clock of the node
	CorrectedAt time.Time `json:"corrected_at"` // by that of the collector
	Src         *string   `json:"src"`          // address:port
	Dst         *string   `json:"dst"`          // address:port
	Transport   *string   `json:"transport"`    // `udp`, `tcp` or `ws`
	Raw         *string   `json:"raw"`          // the message as captured
	RawEncoding *string   `json:"raw_encoding"` // `utf8` or `base64`
}

// Text returns the message as it was captured, also when it is not text.
// Without its captured text it is empty.
func (o *Observation) Text() string {
	switch {
	case o.Raw == nil:
		return ""
	case o.RawEncoding != nil && *o.RawEncoding == "base64":
		b, _ := base64.StdEncoding.DecodeString(*o.Raw) // written by message
		return string(b)
	}
	return *o.Raw
}

// Correction is the clock correction of a node.
type Correction struct {
	Node             string  `json:"node"`
	OffsetNS         int64   `json:"offset_ns"`         // clock of the node minus that of the collector
	Source           *string `json:"source"`            // `measured`, `estimated` or `none`
	Confidence       float64 `json:"confidence"`        // from 0 to 1
	EstimatedAgainst *string `json:"estimated_against"` // node with which it was estimated
}

// Flow is a media flow as one node measured it.
type Flow struct {
	Node               string           `json:"node"`
	Src                *string          `json:"src"`              // address:port
	Dst                *string          `json:"dst"`              // address:port
	Direction          *string          `json:"direction"`        // `offerer_to_answerer` or `answerer_to_offerer`
	SDPOrigin          *string          `json:"sdp_origin"`       // the SDP that announced it: `offer`, `answer`, `reinvite`, `update` or `candidate_promoted`
	AddressMismatch    *AddressMismatch `json:"address_mismatch"` // when the media used another address than announced
	MediaIndex         uint32           `json:"media_index"`      // position of its media line in the SDP, from 0
	SSRC               uint32           `json:"ssrc"`
	PayloadType        uint32           `json:"payload_type"`
	PayloadTypeChanges uint32           `json:"payload_type_changes"` // how many times the payload type changed
	ClockRate          *uint32          `json:"clock_rate"`           // in Hz
	FirstAt            *time.Time       `json:"first_at"`
	LastAt             *time.Time       `json:"last_at"`
	Packets            uint64           `json:"packets"`
	Bytes              uint64           `json:"bytes"`
	Expected           uint64           `json:"expected"`
	Lost               uint64           `json:"lost"`
	Duplicates         uint64           `json:"duplicates"`
	OutOfOrder         uint64           `json:"out_of_order"`
	MaxBurstLoss       uint64           `json:"max_burst_loss"` // the most packets lost in a row
	JitterMS           *float64         `json:"jitter_ms"`      // as RFC 3550 defines it
	Silences           uint64           `json:"silences"`       // periods without packets
	SilenceTotalMS     float64          `json:"silence_total_ms"`
	SilenceLongestMS   float64          `json:"silence_longest_ms"`
	SSRCs              []SSRC           `json:"ssrcs"`
}

// AddressMismatch is an address that is not the one that the SDP announced.
type AddressMismatch struct {
	Announced *string `json:"announced"`
	Observed  *string `json:"observed"`
}

// SSRC is a source of a flow.
type SSRC struct {
	SSRC        uint32     `json:"ssrc"`
	FirstSeenAt *time.Time `json:"first_seen_at"`
	Packets     uint64     `json:"packets"`
}

// RTCP is a report as one node captured it. The fields of its packets have
// the units of RFC 3550 and RFC 3611.
type RTCP struct {
	Node      string       `json:"node"`
	At        *time.Time   `json:"at"`
	Src       *string      `json:"src"`
	Dst       *string      `json:"dst"`
	Encrypted bool         `json:"encrypted"` // SRTCP: only its header can be read
	Packets   []RTCPPacket `json:"packets"`
}

// RTCPPacket is one packet of a report.
type RTCPPacket struct {
	Type    uint32       `json:"type"` // 200 SR, 201 RR, 202 SDES, 203 BYE, 207 XR
	SSRC    uint32       `json:"ssrc"`
	CNAME   *string      `json:"cname"`
	Sender  *RTCPSender  `json:"sender"`
	Reports []RTCPReport `json:"reports"`
	VoIP    []RTCPVoIP   `json:"voip_metrics"`
}

// RTCPSender is what a sender report says that it sent.
type RTCPSender struct {
	Packets uint32 `json:"packets"`
	Octets  uint32 `json:"octets"`
}

// RTCPReport is a report block.
type RTCPReport struct {
	SSRC           uint32 `json:"ssrc"`
	FractionLost   uint32 `json:"fraction_lost"` // in 256ths
	CumulativeLost int32  `json:"cumulative_lost"`
	HighestSeq     uint32 `json:"highest_seq"`
	Jitter         uint32 `json:"jitter"` // in timestamp units
	LastSR         uint32 `json:"last_sr"`
	DelayLastSR    uint32 `json:"delay_since_last_sr"`
}

// RTCPVoIP is a VoIP metrics block of an extended report.
type RTCPVoIP struct {
	SSRC           uint32 `json:"ssrc"`
	LossRate       uint32 `json:"loss_rate"`
	DiscardRate    uint32 `json:"discard_rate"`
	BurstDensity   uint32 `json:"burst_density"`
	GapDensity     uint32 `json:"gap_density"`
	BurstDuration  uint32 `json:"burst_duration"`
	GapDuration    uint32 `json:"gap_duration"`
	RoundTripDelay uint32 `json:"round_trip_delay"`
	EndSystemDelay uint32 `json:"end_system_delay"`
	RFactor        uint32 `json:"r_factor"`
	MOSLQ          uint32 `json:"mos_lq"`
	MOSCQ          uint32 `json:"mos_cq"`
}

var rangeParams = []param{
	{name: "from", doc: "Start of the range: a time with its offset, or a local time with tz."},
	{name: "to", doc: "End of the range, which is not included. Now by default."},
	{name: "last", doc: "A duration before now, such as 15m, 24h or 7d, instead of from and to."},
	{name: "tz", doc: "IANA name of the time zone of times without an offset. UTC by default."},
}

func searchParams(more ...param) []param {
	return append(append([]param{{name: "q", doc: "The query, in the search language."}}, rangeParams...), append([]param{
		{name: "limit", doc: "Rows per page, 1 to 500. 50 by default.", kind: "integer"},
		{name: "cursor", doc: "The value of next of the page before, with the same query and range."},
	}, more...)...)
}

var rawParam = []param{{name: "raw", doc: "false leaves the captured text out. true by default.", kind: "boolean"}}

func callEndpoints() []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	return []endpoint{
		{
			method: http.MethodGet, path: "/calls", doc: "Searches the stored calls, the newest first.", rule: view,
			params: searchParams(param{name: "saved", doc: "ID of a saved search to run, instead of q and a range. The next pages repeat it."}), answer: Calls{}, records: []accesslog.Action{accesslog.Search},
			serve: func(c *call) error {
				r, err := c.searchRequest()
				if err != nil {
					return err
				}
				out, err := c.Search(r)
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, out)
			},
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}", doc: "A call with its messages, wherever it is: in progress, waiting to be stored, or stored.", rule: view,
			params: rawParam, answer: CallDetail{}, records: []accesslog.Action{accesslog.CallReadRaw, accesslog.CallOpen},
			serve: func(c *call) error {
				raw, err := c.flag("raw", true)
				if err != nil {
					return err
				}
				found, err := c.OpenCall(c.vars["uuid"], raw)
				if err == nil {
					err = c.countLegs([]storage.CallRow{found.found.Row}, func(int) *Call { return &found.Call })
				}
				if err != nil {
					return err
				}
				return stream(c, &found.CallHead, "messages", found.Messages)
			},
		},
		analysisEndpoint(),
	}
}

// Searcher searches stored data (search.Searcher).
type Searcher interface {
	Calls(ctx context.Context, r search.Request) (*search.Page, error)
	Findings(ctx context.Context, r search.Request, f search.FindingFilter) (*search.Page, error)
	Transactions(ctx context.Context, r search.Request) (*search.Page, error)
	Counts(ctx context.Context, r search.CountRequest) (*search.Counts, error)
}

func (c *call) rangeText() query.RangeText {
	return query.RangeText{From: c.params.Get("from"), To: c.params.Get("to"), Last: c.params.Get("last"), Zone: c.params.Get("tz")}
}

// searchRequest reads the parameters of a search.
func (c *call) searchRequest() (SearchRequest, error) {
	r := SearchRequest{Query: c.params.Get("q"), Range: c.rangeText(), Cursor: c.params.Get("cursor")}
	_, err := c.searcher()
	if err == nil {
		r.Limit, err = c.number("limit", search.DefaultLimit, 1, search.MaxLimit)
	}
	if err == nil {
		r.Saved, err = c.savedRequest()
	}
	return r, err
}

func pageInfo(p *search.Page) PageInfo {
	return PageInfo{
		Range: Range{p.Range.From, p.Range.To, p.DefaultRange}, Partial: p.Partial, Reason: text(p.Reason), CompleteFrom: p.CompleteFrom,
		OldestStored: p.OldestStored, NotMeasured: array(p.NotMeasured), Next: text(p.Next), TookMS: p.Took.Milliseconds(),
	}
}

// stream sends the object head with a list added as its last field. The
// list is made and sent item by item, so that a long one is never whole in
// memory.
func stream[T any](c *call, head any, field string, items iter.Seq[T]) error {
	h, err := json.Marshal(head)
	if err != nil {
		return err
	}
	w, err := c.begin(http.StatusOK)
	if err != nil {
		return err
	}
	return writeList(c.ctx, w, h, field, items)
}

// WriteJSON writes a call as GET /calls/{uuid} does.
func (o *Opened) WriteJSON(ctx context.Context, w io.Writer) error {
	h, err := json.Marshal(&o.CallHead)
	if err != nil {
		return err
	}
	return writeList(ctx, w, h, "messages", o.Messages)
}

// writeList writes an object that is already encoded, with one more field.
func writeList[T any](ctx context.Context, w io.Writer, h []byte, field string, items iter.Seq[T]) error {
	name, _ := json.Marshal(field)
	if _, err := w.Write(append(append(append(h[:len(h)-1], ','), name...), ':', '[')); err != nil {
		return err
	}
	e, first := json.NewEncoder(w), true
	e.SetEscapeHTML(false)
	for x := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !first {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		first = false
		if err := e.Encode(x); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "]}\n")
	return err
}

func callRow(r *storage.CallRow, live bool, s *access.Scope) Call {
	c := Call{
		CallUUID: r.UUID.String(), CallID: r.CallID, Partial: r.Partial, FirstAt: r.FirstAt.UTC(), Caller: r.Caller, Callee: r.Callee,
		FromURI: r.FromURI, ToURI: r.ToURI, NodeIDs: array(r.Nodes), Outcome: r.Outcome, FinalStatus: r.FinalStatus, ReleasedBy: r.ReleasedBy,
		ReleaseStatus: r.ReleaseStatus, ReleaseReason: r.ReleaseReason, Q850Cause: r.Q850Cause, SRDMS: r.SetupMS, DurationMS: r.DurationMS,
		UserAgents: array(r.UserAgents), Codecs: array(r.Codecs), RTPFromCaller: rtpTotals(r.RTPFwd), RTPFromCallee: rtpTotals(r.RTPRev),
		Messages: r.Hops, Retransmissions: r.Retransmissions, Flows: r.Flows, Overflow: counts(r.Overflow),
	}
	c.Whose = whose(s, r.Places())
	c.MOSEstimated, c.MediaClass, c.Destination, c.CountNode, c.AnalysisRef = r.MOSEstimated, r.MediaClass, r.Destination, r.CountNode, r.AnalysisRef
	if r.MOSx100 != nil {
		c.MOS = new(float64(*r.MOSx100) / 100)
	}
	if r.AnalysisRef != nil {
		c.Findings = new(array(r.FindingRules))
	}
	if r.FindingSeverity != nil {
		c.FindingSeverity = new(r.FindingSeverity.String())
	}
	if r.Src != nil {
		c.Src = address(*r.Src)
	}
	if r.Dst != nil {
		c.Dst = address(*r.Dst)
	}
	if r.AnswerAt != nil {
		c.AnsweredAt = new(r.AnswerAt.UTC())
	}
	if !live {
		c.CloseReason, c.EndedAt = text(r.CloseReason), new(r.LastAt.UTC())
	}
	return c
}

func rtpTotals(t *storage.RTPTotals) *RTPTotals {
	if t == nil {
		return nil
	}
	out := &RTPTotals{Packets: t.Packets, Bytes: t.Bytes, Lost: t.Lost, LossPercent: query.Loss(t.Packets, t.Lost)}
	if t.JitterUS != nil {
		out.JitterMS = new(float64(*t.JitterUS) / 1000)
	}
	return out
}

// message writes a message; with raw it has its captured text, and with keys
// also the media keys that are in it (008 FR-010).
func message(seq int, h ladder.Hop, raw, keys bool) Message {
	k := h.GetKey()
	m := Message{Seq: seq, CSeq: k.GetCseqNum(), CSeqMethod: k.GetCseqMethod(), Retransmission: h.GetRetransmission(), Late: h.Late, Observations: []Observation{}}
	if k.Method != nil {
		m.Method = new(k.GetMethod())
	}
	if k.Status != nil {
		m.Status = new(int(k.GetStatus()))
	}
	for _, o := range h.GetObservations() {
		x := Observation{
			Node: o.GetNodeId(), CapturedAt: time.Unix(0, o.GetCaptureNs()).UTC(), CorrectedAt: time.Unix(0, o.GetCorrectedNs()).UTC(),
			Src: address(ingest.Endpoint(o.GetSrc())), Dst: address(ingest.Endpoint(o.GetDst())), Transport: enum(o.GetTransport().String(), "TRANSPORT_"),
		}
		if raw {
			text := o.GetRaw()
			if !keys {
				var hidden bool
				text, hidden = calldetail.HideKeys(text)
				m.KeysHidden = m.KeysHidden || hidden
			}
			x.Raw, x.RawEncoding = captured(text)
		}
		m.Observations = append(m.Observations, x)
	}
	return m
}

// captured writes a message as it was captured: as text, or in base64 when
// JSON could not hold it unchanged.
func captured(b []byte) (value, encoding *string) {
	if utf8.Valid(b) {
		return new(string(b)), new("utf8")
	}
	return new(base64.StdEncoding.EncodeToString(b)), new("base64")
}

func corrections(in []*callv1.ClockCorrection) []Correction {
	out := make([]Correction, len(in))
	for i, c := range in {
		out[i] = Correction{
			Node: c.GetNodeId(), OffsetNS: c.GetOffsetNs(), Source: enum(c.GetSource().String(), "CORRECTION_SOURCE_"), Confidence: float64(c.GetConfidence()),
			EstimatedAgainst: text(c.GetEstimatedAgainst()),
		}
	}
	return out
}

func flows(in []*callv1.Flow) []Flow {
	out := make([]Flow, len(in))
	for i, x := range in {
		f, s := x.GetSnapshot(), x.GetSnapshot().GetStats()
		o := Flow{
			Node: x.GetNodeId(), Src: address(ingest.Endpoint(f.GetKey().GetSrc())), Dst: address(ingest.Endpoint(f.GetKey().GetDst())),
			Direction: enum(f.GetDirection().String(), "DIRECTION_"), SDPOrigin: enum(f.GetSdpOrigin().String(), "SDP_ORIGIN_"), MediaIndex: f.GetMediaIndex(),
			SSRC: s.GetSsrc(), PayloadType: s.GetPayloadType(), PayloadTypeChanges: s.GetPayloadTypeChanges(), FirstAt: instant(s.GetFirstAtNs()), LastAt: instant(s.GetLastAtNs()),
			Packets: s.GetPackets(), Bytes: s.GetBytes(), Expected: s.GetExpected(), Lost: s.GetLost(), Duplicates: s.GetDuplicates(), OutOfOrder: s.GetOutOfOrder(),
			MaxBurstLoss: s.GetMaxBurstLoss(), Silences: s.GetSilenceCount(), SilenceTotalMS: float64(s.GetSilenceTotalNs()) / 1e6, SilenceLongestMS: float64(s.GetSilenceLongestNs()) / 1e6,
			SSRCs: []SSRC{},
		}
		if s != nil {
			o.JitterMS = s.JitterMs
		}
		if r := s.GetClockRate(); r != 0 {
			o.ClockRate = &r
		}
		if m := f.GetSdpAddressMismatch(); m != nil {
			o.AddressMismatch = &AddressMismatch{address(ingest.Endpoint(m.GetAnnounced())), address(ingest.Endpoint(m.GetObserved()))}
		}
		for _, e := range x.GetSsrcHistory() {
			o.SSRCs = append(o.SSRCs, SSRC{e.GetSsrc(), instant(e.GetFirstSeenNs()), e.GetPackets()})
		}
		out[i] = o
	}
	return out
}

func rtcp(in []*callv1.RtcpReport) []RTCP {
	out := make([]RTCP, len(in))
	for i, x := range in {
		r := x.GetReport()
		o := RTCP{Node: x.GetNodeId(), At: instant(r.GetTsNs()), Src: address(ingest.Endpoint(r.GetSrc())), Dst: address(ingest.Endpoint(r.GetDst())), Encrypted: r.GetEncrypted(), Packets: []RTCPPacket{}}
		for _, p := range r.GetPackets() {
			o.Packets = append(o.Packets, rtcpPacket(p))
		}
		out[i] = o
	}
	return out
}

func rtcpPacket(p *agentv1.RtcpPacket) RTCPPacket {
	o := RTCPPacket{Type: p.GetType(), SSRC: p.GetSsrc(), Reports: []RTCPReport{}, VoIP: []RTCPVoIP{}}
	if p.Cname != nil {
		o.CNAME = new(p.GetCname())
	}
	if s := p.GetSender(); s != nil {
		o.Sender = &RTCPSender{s.GetPacketCount(), s.GetOctetCount()}
	}
	for _, b := range p.GetReports() {
		o.Reports = append(o.Reports, RTCPReport{b.GetSsrc(), b.GetFractionLost(), b.GetCumulativeLost(), b.GetHighestSeq(), b.GetJitter(), b.GetLsr(), b.GetDlsr()})
	}
	for _, v := range p.GetVoipMetrics() {
		o.VoIP = append(o.VoIP, RTCPVoIP{
			v.GetSsrc(), v.GetLossRate(), v.GetDiscardRate(), v.GetBurstDensity(), v.GetGapDensity(), v.GetBurstDuration(), v.GetGapDuration(),
			v.GetRoundTripDelay(), v.GetEndSystemDelay(), v.GetRFactor(), v.GetMosLq(), v.GetMosCq(),
		})
	}
	return o
}

// text is null for an empty text.
func text(s string) *string {
	if s == "" {
		return nil
	}
	return new(s)
}

func array[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func counts(m map[string]uint64) map[string]uint64 {
	if m == nil {
		return map[string]uint64{}
	}
	return m
}

func address(a netip.AddrPort) *string {
	if !a.IsValid() {
		return nil
	}
	return new(a.String())
}

func instant(ns int64) *time.Time {
	if ns == 0 {
		return nil
	}
	return new(time.Unix(0, ns).UTC())
}

// enum is the name of a protocol value without its prefix, or null when it
// is not specified.
func enum(name, prefix string) *string {
	n, ok := strings.CutPrefix(name, prefix)
	if !ok || n == "UNSPECIFIED" {
		return nil
	}
	return new(strings.ToLower(n))
}
