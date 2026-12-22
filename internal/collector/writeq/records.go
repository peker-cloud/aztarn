// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"encoding/hex"
	"time"
)

// Record is one unit handed to storage: *CallRecord, *LateAddition or
// *AggregateRows (contracts/call-sink.md).
type Record interface {
	// Keys are the idempotency keys of the record: a sink skips a key it
	// already stored.
	Keys() []string
	// Size is the record's encoded size, which bounds the queue.
	Size() int
	isRecord()
}

// CallSink stores records. Write MUST be idempotent by key and return
// only after the batch is durable; Ready reports whether writes can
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

// Correction is the clock correction used for one node of a call.
type Correction struct {
	Node       string  `json:"node_id"`
	OffsetNS   int64   `json:"offset_ns"`
	Source     string  `json:"source"`
	Confidence float64 `json:"confidence"`
}

// CallRecord is a closed call: data-model.md CallSummary plus the
// compressed detail block. Unknown values are nil, never zero.
type CallRecord struct {
	UUID            UUID              `json:"call_uuid"`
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
	AnalysisRef     *string           `json:"analysis_ref"` // 006
	Detail          []byte            `json:"detail"`       // CallDetail, zstd
	DetailDictID    uint32            `json:"detail_dict_id"`
}

// recordOverhead approximates the summary fields of a record in bytes.
const recordOverhead = 512

func (r *CallRecord) Keys() []string { return []string{"call:" + r.UUID.String()} }
func (r *CallRecord) Size() int      { return recordOverhead + len(r.CallID) + len(r.Detail) }
func (*CallRecord) isRecord()        {}

// LateAddition holds observations that arrived for a stored call within
// the late window (R-14); it never rewrites the call.
type LateAddition struct {
	UUID     UUID   `json:"uuid"`
	CallUUID UUID   `json:"call_uuid"`
	Detail   []byte `json:"detail"` // call.v1.LateAddition, zstd
}

func (r *LateAddition) Keys() []string { return []string{"late:" + r.UUID.String()} }
func (r *LateAddition) Size() int      { return 64 + len(r.Detail) }
func (*LateAddition) isRecord()        {}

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
