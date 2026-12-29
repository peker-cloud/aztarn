// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Record is one unit handed to storage: *CallRecord, *LateAddition,
// *AggregateRows, *QualityRows or *NonInviteTx (contracts/call-sink.md).
type Record interface {
	// Keys are the idempotency keys of the record: a sink skips a key it
	// already stored.
	Keys() []string
	// Size is the record's encoded size, which bounds the queue.
	Size() int
	isRecord()
}

// CallSink stores records. Write MUST be idempotent by key and return
// only after the batch is committed (spec 003 R-05: with asynchronous
// commit, a crash of the database host can still lose the last instants);
// Ready reports whether writes can
// currently succeed (/readyz).
type CallSink interface {
	Write(ctx context.Context, batch []Record) error
	Ready(ctx context.Context) error
}

// UUID is a 16-byte record identifier.
type UUID [16]byte

// String is the canonical 8-4-4-4-12 form.
func (u UUID) String() string {
	h := hex.EncodeToString(u[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ParseUUID accepts the 8-4-4-4-12 form, and the same without hyphens.
func ParseUUID(s string) (u UUID, err error) {
	h := strings.ReplaceAll(s, "-", "")
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != len(u) || len(s) != len(h) && !strings.EqualFold(s, UUID(b).String()) {
		return u, errors.New("not a UUID")
	}
	return UUID(b), nil
}

// Correction is the clock correction used for one node of a call.
type Correction struct {
	Node       string  `json:"node_id"`
	OffsetNS   int64   `json:"offset_ns"`
	Source     string  `json:"source"`
	Confidence float64 `json:"confidence"`
}

// Who ended a call (CallRecord.ReleasedBy).
const (
	ReleasedByCaller  = "caller"
	ReleasedByCallee  = "callee"
	ReleasedByNetwork = "network"
)

// RTPTotals are the RTP counters of one direction of a call, from the node
// that saw most of it.
type RTPTotals struct {
	Packets  uint64 `json:"packets"`
	Bytes    uint64 `json:"bytes"`
	Lost     uint64 `json:"lost"`
	JitterUS *int64 `json:"jitter_us"`
}

// CallRecord is a closed call: data-model.md CallSummary plus the
// compressed detail block. Unknown values are nil, never zero.
type CallRecord struct {
	UUID            UUID              `json:"call_uuid"`
	Day             Date              `json:"day"` // storage day (003 R-02)
	CallID          string            `json:"call_id"`
	Partial         bool              `json:"partial"`
	CloseReason     string            `json:"close_reason"`
	FirstAt         time.Time         `json:"first_at"`
	LastAt          time.Time         `json:"last_at"`
	Caller          *string           `json:"caller"`
	Callee          *string           `json:"callee"`
	FromURI         *string           `json:"from_uri"`
	ToURI           *string           `json:"to_uri"`
	Nodes           []string          `json:"nodes"`
	Hops            int               `json:"hops"`
	Retransmissions int               `json:"retransmissions"`
	Outcome         *string           `json:"outcome"` // "answered" or the final status of the INVITE
	ReleaseStatus   *int              `json:"release_status"`
	ReleaseReason   *string           `json:"release_reason"` // Reason header
	Q850Cause       *int              `json:"q850_cause"`
	Flows           int               `json:"flows"`
	Overflow        map[string]uint64 `json:"overflow,omitempty"`
	Corrections     []Correction      `json:"corrections"`

	// Fields of spec 006. AnalysisRef is PROFILE@VERSION of the definitions
	// that evaluated the call; without it the call was not analyzed, which
	// is not the same as a call without findings.
	Trunk           *string   `json:"trunk"` // incoming
	TrunkOut        *string   `json:"trunk_out"`
	MOSx100         *int      `json:"mos_x100"` // the lowest of both directions
	MOSEstimated    *bool     `json:"mos_estimated"`
	MediaClass      *string   `json:"media_class"`
	CountNode       *string   `json:"count_node"` // under which statistics count the call
	Destination     *string   `json:"destination"`
	FindingRules    []string  `json:"finding_rules"` // suppressed ones included
	FindingSeverity *Severity `json:"finding_severity"`
	Findings        []Finding `json:"findings"`
	AnalysisRef     *string   `json:"analysis_ref"`

	// Tenant is that of the incoming trunk, or else of the outgoing one, or
	// else of the node that observed the call first; TenantOut is that of the
	// outgoing trunk when it is another one (008 R-08).
	Tenant    *string `json:"tenant"`
	TenantOut *string `json:"tenant_out"`

	// Summary fields of spec 003 R-12.
	AnswerAt     *time.Time      `json:"answer_at"`
	SetupMS      *int64          `json:"setup_ms"`
	DurationMS   *int64          `json:"duration_ms"`
	FinalStatus  *int            `json:"final_status"`
	ReleasedBy   *string         `json:"released_by"`
	CallerDigits *string         `json:"caller_digits"`
	CalleeDigits *string         `json:"callee_digits"`
	CallerRev    *string         `json:"caller_rev"`
	CalleeRev    *string         `json:"callee_rev"`
	Src          *netip.AddrPort `json:"src"`
	Dst          *netip.AddrPort `json:"dst"`
	UserAgents   []string        `json:"user_agents"` // nil when none was seen
	Codecs       []string        `json:"codecs"`      // nil when none was negotiated
	RTPFwd       *RTPTotals      `json:"rtp_fwd"`     // caller to callee
	RTPRev       *RTPTotals      `json:"rtp_rev"`

	Detail       []byte `json:"detail"` // CallDetail, zstd
	DetailDictID uint32 `json:"detail_dict_id"`
}

// recordOverhead approximates the summary fields of a record in bytes.
const recordOverhead = 512

// findingSize approximates a finding.
const findingSize = 400

// Keys implements Record.
func (r *CallRecord) Keys() []string { return []string{"call:" + r.UUID.String()} }

// Size implements Record.
func (r *CallRecord) Size() int {
	n := recordOverhead + len(r.CallID) + len(r.Detail) + 64*len(r.Corrections) + findingSize*len(r.Findings)
	for _, s := range [...]*string{
		r.Caller, r.Callee, r.FromURI, r.ToURI, r.ReleaseReason,
		r.CallerDigits, r.CalleeDigits, r.CallerRev, r.CalleeRev,
		r.Trunk, r.TrunkOut, r.CountNode, r.Destination, r.Tenant, r.TenantOut,
	} {
		if s != nil {
			n += len(*s)
		}
	}
	for _, l := range [...][]string{r.Nodes, r.UserAgents, r.Codecs, r.FindingRules} {
		for _, s := range l {
			n += 16 + len(s)
		}
	}
	for k := range r.Overflow {
		n += 16 + len(k)
	}
	return n
}
func (*CallRecord) isRecord() {}

// Places are where the call was, for the limits of who asks.
func (r *CallRecord) Places() access.Places {
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	return access.Places{Tenants: [2]string{text(r.Tenant), text(r.TenantOut)}, Trunks: [2]string{text(r.Trunk), text(r.TrunkOut)}, Nodes: r.Nodes}
}

// LateAddition holds observations that arrived for a stored call within
// the late window (R-14); it never rewrites the call.
type LateAddition struct {
	UUID         UUID   `json:"uuid"`
	CallUUID     UUID   `json:"call_uuid"`
	Day          Date   `json:"day"`    // of its call
	Detail       []byte `json:"detail"` // call.v1.LateAddition, zstd
	DetailDictID uint32 `json:"detail_dict_id"`
}

func (r *LateAddition) Keys() []string { return []string{"late:" + r.UUID.String()} }
func (r *LateAddition) Size() int      { return 64 + len(r.Detail) }
func (*LateAddition) isRecord()        {}

// Kinds of an aggregate row.
const (
	KindMethod  = "method"  // non-INVITE messages
	KindOutcome = "outcome" // calls
)

// AggregateRow is one row of data-model.md "Per-minute aggregate".
type AggregateRow struct {
	RowID      string    `json:"row_id"`
	Minute     time.Time `json:"minute"`
	Node       string    `json:"node_id"`
	SourceAddr string    `json:"source_addr"`
	Kind       string    `json:"kind"`
	Name       string    `json:"name"`
	Count      uint64    `json:"count"`
	Correction bool      `json:"correction"`
	// Tenants and Trunks are those of the calls that it counts, ordered; none
	// for traffic outside calls.
	Tenants []string `json:"tenants,omitempty"`
	Trunks  []string `json:"trunks,omitempty"`
}

// AggregateRows is one flush of per-minute aggregates.
type AggregateRows struct {
	Rows []AggregateRow `json:"rows"`
}

func (r *AggregateRows) Keys() []string {
	k := make([]string, len(r.Rows))
	for i := range r.Rows {
		k[i] = "agg:" + r.Rows[i].RowID
	}
	return k
}
func (r *AggregateRows) Size() int { return 128 * len(r.Rows) }
func (*AggregateRows) isRecord()   {}

// Scopes of a quality row: which of its names it has.
const (
	ScopeTotal           = "total"
	ScopeNode            = "node"
	ScopeTrunk           = "trunk"
	ScopeNodeTrunk       = "node_trunk"
	ScopeDestination     = "destination"
	ScopeNodeDestination = "node_destination"
)

// QualityKey is one combination that statistics are kept for.
type QualityKey struct {
	Scope, Node, Trunk, Destination string
	// Tenant is empty in the rows that count the calls of everybody. In the
	// others the scope is total, node, trunk or destination.
	Tenant string
}

// QualityRow is one row of the statistics of calls (006 data-model.md
// Quality rows).
type QualityRow struct {
	QualityKey
	ID         UUID
	At         time.Time // start of the minute or quarter
	Quarter    bool      // of an hour; otherwise a minute
	Correction bool
	Values     []byte // quality.Values
}

// QualityRows are written together or not at all.
type QualityRows struct {
	Rows []QualityRow
}

// Keys implements Record.
func (r *QualityRows) Keys() []string {
	k := make([]string, len(r.Rows))
	for i := range r.Rows {
		k[i] = "quality:" + r.Rows[i].ID.String()
	}
	return k
}

// Size implements Record.
func (r *QualityRows) Size() (n int) {
	for i := range r.Rows {
		n += 160 + len(r.Rows[i].Values)
	}
	return n
}
func (*QualityRows) isRecord() {}

// NonInviteTx is a non-INVITE request with its responses, stored in full
// when non_invite.store_full is on (003 FR-026).
type NonInviteTx struct {
	UUID         UUID           `json:"tx_uuid"`
	Day          Date           `json:"day"`
	StartAt      time.Time      `json:"start_at"`
	EndAt        *time.Time     `json:"end_at"` // nil without a final response
	Node         string         `json:"node_id"`
	Method       string         `json:"method"`
	FinalStatus  *int           `json:"final_status"`
	Src          netip.AddrPort `json:"src"`
	Dst          netip.AddrPort `json:"dst"`
	FromURI      *string        `json:"from_uri"`
	ToURI        *string        `json:"to_uri"`
	Messages     int            `json:"messages"`
	Detail       []byte         `json:"detail"` // messages as captured, call.v1.CallDetail, zstd
	DetailDictID uint32         `json:"detail_dict_id"`
}

// Keys implements Record.
func (r *NonInviteTx) Keys() []string { return []string{"tx:" + r.UUID.String()} }

// Size implements Record.
func (r *NonInviteTx) Size() int {
	n := 256 + len(r.Detail)
	for _, s := range [...]*string{r.FromURI, r.ToURI} {
		if s != nil {
			n += len(*s)
		}
	}
	return n
}
func (*NonInviteTx) isRecord() {}
