// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ladder"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Call is the row of a call. What is not known is null.
type Call struct {
	CallUUID        string            `json:"call_uuid"`
	CallID          string            `json:"call_id"`
	Partial         bool              `json:"partial"` // seen from the middle on
	CloseReason     *string           `json:"close_reason"`
	FirstAt         time.Time         `json:"first_at"`
	AnsweredAt      *time.Time        `json:"answered_at"`
	EndedAt         *time.Time        `json:"ended_at"`
	Caller          *string           `json:"caller"`
	Callee          *string           `json:"callee"`
	FromURI         *string           `json:"from_uri"`
	ToURI           *string           `json:"to_uri"`
	Src             *string           `json:"src"`
	Dst             *string           `json:"dst"`
	NodeIDs         []string          `json:"node_ids"`
	Outcome         *string           `json:"outcome"`
	FinalStatus     *int              `json:"final_status"`
	ReleasedBy      *string           `json:"released_by"`
	ReleaseStatus   *int              `json:"release_status"`
	ReleaseReason   *string           `json:"release_reason"`
	Q850Cause       *int              `json:"q850_cause"`
	SRDMS           *int64            `json:"srd_ms"`
	DurationMS      *int64            `json:"duration_ms"`
	UserAgents      []string          `json:"user_agents"`
	Codecs          []string          `json:"codecs"`
	RTPFromCaller   *RTPTotals        `json:"rtp_from_caller"`
	RTPFromCallee   *RTPTotals        `json:"rtp_from_callee"`
	Messages        int               `json:"messages"`
	Retransmissions int               `json:"retransmissions"`
	Flows           int               `json:"flows"`
	Overflow        map[string]uint64 `json:"overflow"` // messages beyond the limits of a call, by method
}

// RTPTotals are the counters of one direction, from the node that saw most
// of it.
type RTPTotals struct {
	Packets     uint64   `json:"packets"`
	Bytes       uint64   `json:"bytes"`
	Lost        uint64   `json:"lost"`
	LossPercent *float64 `json:"loss_percent"`
	JitterMS    *float64 `json:"jitter_ms"`
}

// FoundCall is a call of a search.
type FoundCall struct {
	Call
	Detail     string `json:"detail"` // stored or expired
	Rehydrated bool   `json:"rehydrated"`
}

// Range is the absolute range of an answer.
type Range struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Default bool      `json:"default"` // the request had none
}

// PageInfo says what a page covers.
type PageInfo struct {
	Range        Range      `json:"range"`
	Partial      bool       `json:"partial"`
	Reason       *string    `json:"reason"` // of a partial page: timeout or day_dropped
	CompleteFrom time.Time  `json:"complete_from"`
	OldestStored *time.Time `json:"oldest_stored"` // when the range starts before it
	NotMeasured  []string   `json:"not_measured"`
	Next         *string    `json:"next"`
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
	State         string            `json:"state"` // live, closing or stored
	Call          Call              `json:"call"`
	DetailState   string            `json:"detail_state"`
	Archived      bool              `json:"archived"`
	Rehydrated    bool              `json:"rehydrated"`
	OrderConflict bool              `json:"order_conflict"`
	Overflow      map[string]uint64 `json:"overflow"`
	RawWithheld   *string           `json:"raw_withheld"` // permission or request
	Corrections   []Correction      `json:"corrections"`
	Flows         []Flow            `json:"flows"`
	RTCP          []RTCP            `json:"rtcp"`
}

// Message is a SIP message, once for every node that captured it.
type Message struct {
	Seq            int           `json:"seq"` // position in the answer, from 1
	Method         *string       `json:"method"`
	Status         *int          `json:"status"`
	CSeq           uint32        `json:"cseq"`
	CSeqMethod     string        `json:"cseq_method"`
	Retransmission bool          `json:"retransmission"`
	Late           bool          `json:"late"` // it arrived after the call was stored
	Observations   []Observation `json:"observations"`
}

// Observation is a message as one node captured it.
type Observation struct {
	Node        string    `json:"node"`
	CapturedAt  time.Time `json:"captured_at"`  // by the clock of the node
	CorrectedAt time.Time `json:"corrected_at"` // by that of the collector
	Src         *string   `json:"src"`
	Dst         *string   `json:"dst"`
	Transport   *string   `json:"transport"`
	Raw         *string   `json:"raw"`
	RawEncoding *string   `json:"raw_encoding"` // utf8 or base64
}

// Correction is the clock correction of a node.
type Correction struct {
	Node             string  `json:"node"`
	OffsetNS         int64   `json:"offset_ns"` // clock of the node minus that of the collector
	Source           *string `json:"source"`    // measured, estimated or none
	Confidence       float64 `json:"confidence"`
	EstimatedAgainst *string `json:"estimated_against"`
}

// Flow is a media flow as one node measured it.
type Flow struct {
	Node               string           `json:"node"`
	Src                *string          `json:"src"`
	Dst                *string          `json:"dst"`
	Direction          *string          `json:"direction"`
	SDPOrigin          *string          `json:"sdp_origin"`
	AddressMismatch    *AddressMismatch `json:"address_mismatch"`
	MediaIndex         uint32           `json:"media_index"`
	SSRC               uint32           `json:"ssrc"`
	PayloadType        uint32           `json:"payload_type"`
	PayloadTypeChanges uint32           `json:"payload_type_changes"`
	ClockRate          *uint32          `json:"clock_rate"`
	FirstAt            *time.Time       `json:"first_at"`
	LastAt             *time.Time       `json:"last_at"`
	Packets            uint64           `json:"packets"`
	Bytes              uint64           `json:"bytes"`
	Expected           uint64           `json:"expected"`
	Lost               uint64           `json:"lost"`
	Duplicates         uint64           `json:"duplicates"`
	OutOfOrder         uint64           `json:"out_of_order"`
	MaxBurstLoss       uint64           `json:"max_burst_loss"`
	JitterMS           *float64         `json:"jitter_ms"`
	Silences           uint64           `json:"silences"`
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
	Encrypted bool         `json:"encrypted"`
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
	FractionLost   uint32 `json:"fraction_lost"`
	CumulativeLost int32  `json:"cumulative_lost"`
	HighestSeq     uint32 `json:"highest_seq"`
	Jitter         uint32 `json:"jitter"`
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
		{name: "limit", doc: "Rows per page, 1 to 500. 100 by default."},
		{name: "cursor", doc: "The value of next of the page before, with the same query and range."},
	}, more...)...)
}

var rawParam = []param{{name: "raw", doc: "false leaves the captured text out, and with it the access record. true by default."}}

func callEndpoints(o *Options) []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	return []endpoint{
		{
			method: http.MethodGet, path: "/calls", doc: "Searches the stored calls, the newest first.", rule: view,
			params: searchParams(), answer: Calls{}, records: []accesslog.Action{accesslog.Search},
			serve: func(c *call) error {
				p, err := c.search(accesslog.Search, func(s Searcher, r search.Request) (*search.Page, error) { return s.Calls(c.ctx, r) })
				if err != nil {
					return err
				}
				out := Calls{Calls: make([]FoundCall, len(p.Calls)), PageInfo: pageInfo(p)}
				for i := range p.Calls {
					r := &p.Calls[i]
					f := FoundCall{Call: callRow(r, false), Detail: "expired"}
					var stored bool
					if stored, f.Rehydrated = p.Detail(r.Day); stored {
						f.Detail = "stored"
					}
					out.Calls[i] = f
				}
				return c.answer(http.StatusOK, &out)
			},
		},
		{
			method: http.MethodGet, path: "/calls/{uuid}", doc: "A call with its messages, wherever it is: in progress, waiting to be stored, or stored.", rule: view,
			params: rawParam, answer: CallDetail{}, records: []accesslog.Action{accesslog.CallReadRaw},
			serve: func(c *call) error { return openCall(c, o) },
		},
	}
}

// Searcher searches stored data (search.Searcher).
type Searcher interface {
	Calls(ctx context.Context, r search.Request) (*search.Page, error)
	Transactions(ctx context.Context, r search.Request) (*search.Page, error)
	Counts(ctx context.Context, r search.CountRequest) (*search.Counts, error)
}

func (c *call) rangeText() query.RangeText {
	return query.RangeText{From: c.params.Get("from"), To: c.params.Get("to"), Last: c.params.Get("last"), Zone: c.params.Get("tz")}
}

// search runs a search and records its first page: every other page needs
// the cursor that the first one gave.
func (c *call) search(action accesslog.Action, run func(Searcher, search.Request) (*search.Page, error)) (*search.Page, error) {
	s := c.s.o.Searcher
	if s == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	limit, err := c.number("limit", search.DefaultLimit, 1, search.MaxLimit)
	if err != nil {
		return nil, err
	}
	r := search.Request{Identity: c.who, Endpoint: c.ep.path, Query: c.params.Get("q"), Range: c.rangeText(), Limit: limit, Cursor: c.params.Get("cursor")}
	p, err := run(s, r)
	if r.Cursor != "" {
		return p, err
	}
	rec := accesslog.Record{Action: action, Object: &accesslog.Object{Query: &r.Query}}
	if err != nil {
		status, body, _ := describe(err, c.id)
		rec.Code, rec.Result = body.Error.Code, accesslog.Refused
		if status >= http.StatusInternalServerError {
			rec.Result = accesslog.Failed
		}
	} else {
		n := len(p.Calls) + len(p.Transactions)
		rec.Object.From, rec.Object.To, rec.Calls = &p.Range.From, &p.Range.To, &n
		if p.Partial {
			rec.Result = accesslog.Partial
		}
	}
	if werr := c.record(rec); werr != nil {
		return nil, werr
	}
	return p, err
}

func pageInfo(p *search.Page) PageInfo {
	return PageInfo{
		Range: Range{p.Range.From, p.Range.To, p.DefaultRange}, Partial: p.Partial, Reason: text(p.Reason), CompleteFrom: p.CompleteFrom,
		OldestStored: p.OldestStored, NotMeasured: array(p.NotMeasured), Next: text(p.Next), TookMS: p.Took.Milliseconds(),
	}
}

func openCall(c *call, o *Options) error {
	id, raw, withheld, err := c.opening()
	if err != nil {
		return err
	}
	found, err := o.Opener.Open(c.ctx, id, c.scope)
	if errors.Is(err, assembly.ErrCopies) {
		return errcode.Wrap(errcode.SearchBusy, err)
	}
	if err != nil {
		return err
	}
	if found.State == storage.StateNotFound {
		return errcode.New(errcode.APINotFound)
	}
	d := found.Detail
	head := CallHead{
		State: found.Where, Call: callRow(&found.Row, found.Where == search.CallLive), DetailState: string(found.State), Archived: found.Archived, Rehydrated: found.Rehydrated,
		OrderConflict: d.GetOrderConflict(), Overflow: counts(d.GetOverflow()), RawWithheld: withheld,
		Corrections: corrections(d.GetCorrections()), Flows: flows(d.GetFlows()), RTCP: rtcp(d.GetRtcp()),
	}
	for _, a := range found.Additions {
		head.RTCP = append(head.RTCP, rtcp(a.GetRtcp())...)
	}
	return c.sendMessages(&head, d, found.Additions, raw, &accesslog.Object{Call: id.String()})
}

// opening reads what to open and whether with its captured text.
func (c *call) opening() (id writeq.UUID, raw bool, withheld *string, err error) {
	if raw, err = c.flag("raw", true); err != nil {
		return id, false, nil, err
	}
	if id, err = writeq.ParseUUID(c.vars["uuid"]); err != nil {
		return id, false, nil, errcode.New(errcode.APINotFound)
	}
	switch {
	case !c.who.Can(access.ViewRaw):
		return id, false, new("permission"), nil
	case !raw:
		return id, false, new("request"), nil
	}
	return id, true, nil, nil
}

// sendMessages sends head with the messages added to it. When they have
// their captured text, the access record is written first.
func (c *call) sendMessages(head any, d *callv1.CallDetail, late []*callv1.LateAddition, raw bool, object *accesslog.Object) error {
	hops := ladder.Merge(d, late)
	if raw && len(hops) > 0 {
		if err := c.record(accesslog.Record{Action: accesslog.CallReadRaw, Object: object}); err != nil {
			return err
		}
	}
	return stream(c, head, "messages", func(yield func(Message) bool) {
		for i, h := range hops {
			if !yield(message(i+1, h, raw)) {
				return
			}
		}
	})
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
	name, _ := json.Marshal(field)
	if _, err := w.Write(append(append(append(h[:len(h)-1], ','), name...), ':', '[')); err != nil {
		return err
	}
	e, first := json.NewEncoder(w), true
	e.SetEscapeHTML(false)
	for x := range items {
		if err := c.ctx.Err(); err != nil {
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
	_, err = io.WriteString(w, "]}\n")
	return err
}

func callRow(r *storage.CallRow, live bool) Call {
	c := Call{
		CallUUID: r.UUID.String(), CallID: r.CallID, Partial: r.Partial, FirstAt: r.FirstAt.UTC(), Caller: r.Caller, Callee: r.Callee,
		FromURI: r.FromURI, ToURI: r.ToURI, NodeIDs: array(r.Nodes), Outcome: r.Outcome, FinalStatus: r.FinalStatus, ReleasedBy: r.ReleasedBy,
		ReleaseStatus: r.ReleaseStatus, ReleaseReason: r.ReleaseReason, Q850Cause: r.Q850Cause, SRDMS: r.SetupMS, DurationMS: r.DurationMS,
		UserAgents: array(r.UserAgents), Codecs: array(r.Codecs), RTPFromCaller: rtpTotals(r.RTPFwd), RTPFromCallee: rtpTotals(r.RTPRev),
		Messages: r.Hops, Retransmissions: r.Retransmissions, Flows: r.Flows, Overflow: counts(r.Overflow),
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

func message(seq int, h ladder.Hop, raw bool) Message {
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
			x.Raw, x.RawEncoding = captured(o.GetRaw())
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

func array(l []string) []string {
	if l == nil {
		return []string{}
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
