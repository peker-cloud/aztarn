// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package rows turns batches of records into table rows: which day each
// record is stored in, and values that no database refuses. The backends
// share it, so that they store the same.
package rows

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Columns of each table, in the order of the values of a backend. The day
// comes first.
var (
	CallColumns = []string{
		"day", "call_uuid", "call_id", "start_at", "end_at", "answer_at", "setup_ms", "duration_ms",
		"partial", "close_reason", "outcome", "final_status", "released_by", "release_status", "q850_cause", "release_reason",
		"caller", "callee", "caller_digits", "callee_digits", "caller_rev", "callee_rev", "from_uri", "to_uri",
		"src_ip", "src_port", "dst_ip", "dst_port", "nodes", "user_agents", "codecs",
		"rtp_fwd_packets", "rtp_fwd_bytes", "rtp_fwd_lost", "rtp_fwd_jitter_us",
		"rtp_rev_packets", "rtp_rev_bytes", "rtp_rev_lost", "rtp_rev_jitter_us",
		"hops", "retransmissions", "flows", "corrections", "overflow", "analysis_ref",
		"trunk", "trunk_out", "mos_x100", "mos_estimated", "media_class", "count_node", "destination",
		"finding_rules", "finding_severity", "findings", "tenant", "tenant_out",
	}
	DetailColumns    = []string{"day", "call_uuid", "schema", "dict_id", "block"}
	AdditionColumns  = []string{"day", "addition_uuid", "call_uuid", "schema", "dict_id", "block"}
	AggregateColumns = []string{"day", "row_id", "minute", "node_id", "source_addr", "name", "count", "correction"}
	// CallCountColumns are those of the counts of calls.
	CallCountColumns = append(AggregateColumns[:len(AggregateColumns):len(AggregateColumns)], "tenants", "trunks")
	QualityColumns   = []string{"day", "row_id", "at", "scope", "node_id", "trunk", "destination", "correction", "values", "tenant"}
	TxColumns        = []string{
		"day", "tx_uuid", "start_at", "end_at", "node_id", "method", "final_status",
		"src_ip", "src_port", "dst_ip", "dst_port", "from_uri", "to_uri", "messages", "dict_id", "block",
	}
	LinkColumns = []string{
		"call_day", "id", "call_uuid", "other_uuid", "other_day", "first", "method", "kind", "confidence", "transfer",
		"state", "evidence", "found_at", "at", "by_id", "by_name", "note",
	}
)

// Text makes a value storable: PostgreSQL refuses NUL characters and
// invalid UTF-8, and one refused value would block its whole batch.
func Text(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	}
	return s
}

// OptText is Text for a value that can be absent.
func OptText(s *string) *string {
	if s == nil {
		return nil
	}
	return new(Text(*s))
}

// Texts is Text for a list; nil is absent.
func Texts(l []string) []string {
	if l == nil {
		return nil
	}
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = Text(s)
	}
	return out
}

// Count fits an unsigned counter into 64 bits with a sign.
func Count(n uint64) int64 { return int64(min(n, math.MaxInt64)) }

// Integer fits a number into 32 bits.
func Integer(n int) int32 { return int32(min(max(n, math.MinInt32), math.MaxInt32)) }

// Filled is Text for a value that is absent when it is empty.
func Filled(s string) *string {
	if s == "" {
		return nil
	}
	return new(Text(s))
}

// OptInteger is Integer for a value that can be absent.
func OptInteger(n *int) *int32 {
	if n == nil {
		return nil
	}
	return new(Integer(*n))
}

// Status keeps only SIP status codes; anything else is unknown.
func Status(n *int) *int32 {
	if n == nil || *n < 100 || *n > 699 {
		return nil
	}
	return new(int32(*n))
}

// Positive keeps a duration only when it is one.
func Positive(n *int64) *int64 {
	if n == nil || *n < 0 {
		return nil
	}
	return n
}

// JSON returns the JSON of a value; nil when it is absent or has none, such
// as a confidence that is not a number.
func JSON(v any, absent bool) []byte {
	if absent {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// Block is nil for one over the limit, which is not stored.
func Block(b []byte) []byte {
	if len(b) > calldetail.MaxBlock {
		return nil
	}
	return b
}

// ID is the 16-byte identifier of an aggregate row.
func ID(s string) [16]byte {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		h := sha256.Sum256([]byte(s))
		b = h[:16]
	}
	return [16]byte(b)
}

// RTPTotals is the group of four columns of one direction; nil when no
// media was seen.
func RTPTotals(packets, bytes, lost, jitter *int64) *writeq.RTPTotals {
	if packets == nil || bytes == nil || lost == nil {
		return nil
	}
	return &writeq.RTPTotals{Packets: uint64(*packets), Bytes: uint64(*bytes), Lost: uint64(*lost), JitterUS: jitter}
}

// SortAdditions orders late additions by the time of their first message.
func SortAdditions(l []*callv1.LateAddition) {
	slices.SortStableFunc(l, func(a, b *callv1.LateAddition) int { return cmp.Compare(firstNS(a), firstNS(b)) })
}

func firstNS(a *callv1.LateAddition) int64 {
	for _, h := range a.GetHops() {
		for _, o := range h.GetObservations() {
			return o.GetCorrectedNs()
		}
	}
	return 0
}
