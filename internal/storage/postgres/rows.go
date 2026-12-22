// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Columns, in the order of the functions below.
var (
	callColumns = []string{
		"day", "call_uuid", "call_id", "start_at", "end_at", "answer_at", "setup_ms", "duration_ms",
		"partial", "close_reason", "outcome", "final_status", "released_by", "release_status", "q850_cause", "release_reason",
		"caller", "callee", "caller_digits", "callee_digits", "caller_rev", "callee_rev", "from_uri", "to_uri",
		"src_ip", "src_port", "dst_ip", "dst_port", "nodes", "user_agents", "codecs",
		"rtp_fwd_packets", "rtp_fwd_bytes", "rtp_fwd_lost", "rtp_fwd_jitter_us",
		"rtp_rev_packets", "rtp_rev_bytes", "rtp_rev_lost", "rtp_rev_jitter_us",
		"hops", "retransmissions", "flows", "corrections", "overflow", "analysis_ref",
	}
	detailColumns    = []string{"day", "call_uuid", "schema", "dict_id", "block"}
	additionColumns  = []string{"day", "addition_uuid", "call_uuid", "schema", "dict_id", "block"}
	aggregateColumns = []string{"day", "row_id", "minute", "node_id", "source_addr", "name", "count", "correction"}
	txColumns        = []string{
		"day", "tx_uuid", "start_at", "end_at", "node_id", "method", "final_status",
		"src_ip", "src_port", "dst_ip", "dst_port", "from_uri", "to_uri", "messages", "dict_id", "block",
	}
)

func pgUUID(u writeq.UUID) pgtype.UUID { return pgtype.UUID{Bytes: u, Valid: true} }

// text makes a value storable: the server refuses NUL characters and
// invalid UTF-8, and one refused value would block its whole batch.
func text(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	}
	return s
}

func optText(s *string) *string {
	if s == nil {
		return nil
	}
	t := text(*s)
	return &t
}

func texts(l []string) []string {
	if l == nil {
		return nil // absent
	}
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = text(s)
	}
	return out
}

// count fits an unsigned counter into a bigint.
func count(n uint64) int64 { return int64(min(n, math.MaxInt64)) }

func integer(n int) int32 { return int32(min(max(n, math.MinInt32), math.MaxInt32)) }

// status keeps only SIP status codes; anything else is unknown.
func status(n *int) *int32 {
	if n == nil || *n < 100 || *n > 699 {
		return nil
	}
	s := int32(*n)
	return &s
}

func optInteger(n *int) *int32 {
	if n == nil {
		return nil
	}
	v := integer(*n)
	return &v
}

// positive keeps a duration only when it is one.
func positive(n *int64) *int64 {
	if n == nil || *n < 0 {
		return nil
	}
	return n
}

func address(a *netip.AddrPort) (ip *netip.Prefix, port *int32) {
	if a == nil || !a.IsValid() {
		return nil, nil
	}
	addr := a.Addr().WithZone("")
	pre, p := netip.PrefixFrom(addr, addr.BitLen()), int32(a.Port())
	return &pre, &p
}

func addrPort(ip *netip.Prefix, port *int32) *netip.AddrPort {
	if ip == nil || port == nil {
		return nil
	}
	a := netip.AddrPortFrom(ip.Addr(), uint16(*port))
	return &a
}

// jsonValue is nil for an absent value.
func jsonValue(v any, absent bool) any {
	if absent {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil { // a confidence that is not a number
		return nil
	}
	return b
}

func rtpValues(t *writeq.RTPTotals) [4]any {
	if t == nil {
		return [4]any{}
	}
	return [4]any{count(t.Packets), count(t.Bytes), count(t.Lost), t.JitterUS}
}

func callValues(r *writeq.CallRecord, day storage.Date) []any {
	srcIP, srcPort := address(r.Src)
	dstIP, dstPort := address(r.Dst)
	fwd, rev := rtpValues(r.RTPFwd), rtpValues(r.RTPRev)
	nodes := texts(r.Nodes)
	if nodes == nil {
		nodes = []string{}
	}
	return []any{
		pgDate(day), pgUUID(r.UUID), text(r.CallID), r.FirstAt, r.LastAt, r.AnswerAt, positive(r.SetupMS), positive(r.DurationMS),
		r.Partial, text(r.CloseReason), optText(r.Outcome), status(r.FinalStatus), r.ReleasedBy, optInteger(r.ReleaseStatus), optInteger(r.Q850Cause), optText(r.ReleaseReason),
		optText(r.Caller), optText(r.Callee), optText(r.CallerDigits), optText(r.CalleeDigits), optText(r.CallerRev), optText(r.CalleeRev), optText(r.FromURI), optText(r.ToURI),
		srcIP, srcPort, dstIP, dstPort, nodes, texts(r.UserAgents), texts(r.Codecs),
		fwd[0], fwd[1], fwd[2], fwd[3], rev[0], rev[1], rev[2], rev[3],
		integer(r.Hops), integer(r.Retransmissions), integer(r.Flows),
		jsonValue(r.Corrections, r.Corrections == nil), jsonValue(r.Overflow, r.Overflow == nil), optText(r.AnalysisRef),
	}
}

// scanCall reads callColumns and then the values of more.
func scanCall(row pgx.CollectableRow, more ...any) (*storage.CallRow, error) {
	r := &storage.CallRow{}
	var (
		day                   time.Time
		id                    pgtype.UUID
		srcIP, dstIP          *netip.Prefix
		srcPort, dstPort      *int32
		fwdP, fwdB, fwdL      *int64
		revP, revB, revL      *int64
		fwdJ, revJ            *int64
		corrections, overflow []byte
	)
	err := row.Scan(append([]any{
		&day, &id, &r.CallID, &r.FirstAt, &r.LastAt, &r.AnswerAt, &r.SetupMS, &r.DurationMS,
		&r.Partial, &r.CloseReason, &r.Outcome, &r.FinalStatus, &r.ReleasedBy, &r.ReleaseStatus, &r.Q850Cause, &r.ReleaseReason,
		&r.Caller, &r.Callee, &r.CallerDigits, &r.CalleeDigits, &r.CallerRev, &r.CalleeRev, &r.FromURI, &r.ToURI,
		&srcIP, &srcPort, &dstIP, &dstPort, &r.Nodes, &r.UserAgents, &r.Codecs,
		&fwdP, &fwdB, &fwdL, &fwdJ, &revP, &revB, &revL, &revJ,
		&r.Hops, &r.Retransmissions, &r.Flows, &corrections, &overflow, &r.AnalysisRef,
	}, more...)...)
	if err != nil {
		return nil, err
	}
	r.Day, r.UUID = storage.DateOf(day), id.Bytes
	r.Src, r.Dst = addrPort(srcIP, srcPort), addrPort(dstIP, dstPort)
	r.RTPFwd, r.RTPRev = rtpTotals(fwdP, fwdB, fwdL, fwdJ), rtpTotals(revP, revB, revL, revJ)
	if corrections != nil {
		if err := json.Unmarshal(corrections, &r.Corrections); err != nil {
			return nil, err
		}
	}
	if overflow != nil {
		if err := json.Unmarshal(overflow, &r.Overflow); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func rtpTotals(packets, bytes, lost, jitter *int64) *writeq.RTPTotals {
	if packets == nil || bytes == nil || lost == nil {
		return nil
	}
	return &writeq.RTPTotals{Packets: uint64(*packets), Bytes: uint64(*bytes), Lost: uint64(*lost), JitterUS: jitter}
}

// block is nil for one over the limit, which is not stored.
func block(b []byte) []byte {
	if len(b) > calldetail.MaxBlock {
		return nil
	}
	return b
}

func detailValues(r *writeq.CallRecord, day storage.Date) []any {
	return []any{pgDate(day), pgUUID(r.UUID), calldetail.Schema, int32(r.DetailDictID), block(r.Detail)}
}

func additionValues(r *writeq.LateAddition, day storage.Date) []any {
	return []any{pgDate(day), pgUUID(r.UUID), pgUUID(r.CallUUID), calldetail.Schema, int32(r.DetailDictID), block(r.Detail)}
}

// rowID is the 16-byte identifier of an aggregate row.
func rowID(s string) pgtype.UUID {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		h := sha256.Sum256([]byte(s))
		b = h[:16]
	}
	return pgtype.UUID{Bytes: [16]byte(b), Valid: true}
}

func aggregateValues(r *writeq.AggregateRow, day storage.Date) []any {
	return []any{pgDate(day), rowID(r.RowID), r.Minute, text(r.Node), text(r.SourceAddr), text(r.Name), count(r.Count), r.Correction}
}

func txValues(r *writeq.NonInviteTx, day storage.Date) []any {
	src, srcPort := address(&r.Src)
	dst, dstPort := address(&r.Dst)
	return []any{
		pgDate(day), pgUUID(r.UUID), r.StartAt, r.EndAt, text(r.Node), text(r.Method), status(r.FinalStatus),
		src, srcPort, dst, dstPort, optText(r.FromURI), optText(r.ToURI), integer(r.Messages), int32(r.DetailDictID), block(r.Detail),
	}
}
