// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlgen

import "github.com/peker-cloud/aztarn/internal/query"

// The columns of both databases have the same names; their types differ.

// lossOf is the formula of query.Loss: packets lost of those expected.
func lossOf(real func(sql) sql, lost, packets sql) sql {
	return "(100 * " + real(lost) + " / NULLIF(" + real(packets) + " + " + real(lost) + ", 0))"
}

func columnsOf(d Dialect, p query.Place) map[string]column {
	if p == query.Transactions {
		return transactions[d]
	}
	return calls[d]
}

var (
	calls        = map[Dialect]map[string]column{PostgreSQL: callColumns(PostgreSQL), SQLite: callColumns(SQLite)}
	transactions = map[Dialect]map[string]column{PostgreSQL: txColumns(PostgreSQL), SQLite: txColumns(SQLite)}
)

func callColumns(d Dialect) map[string]column {
	real := newDialect(d, nil).real
	caller := place{value: "caller", digits: "caller_digits", rev: "caller_rev"}
	callee := place{value: "callee", digits: "callee_digits", rev: "callee_rev"}
	group := sql("correlation_group::text")
	if d == SQLite {
		// hex(NULL) is an empty text, not NULL.
		group = "(CASE WHEN correlation_group IS NOT NULL THEN lower(substr(hex(correlation_group), 1, 8) || '-' || substr(hex(correlation_group), 9, 4) || '-' || substr(hex(correlation_group), 13, 4)" +
			" || '-' || substr(hex(correlation_group), 17, 4) || '-' || substr(hex(correlation_group), 21)) END)"
	}
	return map[string]column{
		"from":     {inNumber, []place{caller}},
		"to":       {inNumber, []place{callee}},
		"number":   {inNumber, []place{caller, callee}},
		"from.raw": {inText, []place{caller}},
		"to.raw":   {inText, []place{callee}},
		"callid":   {inText, []place{{value: "call_id"}}},
		"src":      {inBlock, []place{{value: "src_ip"}}},
		"dst":      {inBlock, []place{{value: "dst_ip"}}},
		"ip":       {inBlock, []place{{value: "src_ip"}, {value: "dst_ip"}}},
		"port":     {inInteger, []place{{value: "src_port"}, {value: "dst_port"}}},
		"node":     {inList, []place{{value: "nodes"}}},
		"code":     {inInteger, []place{{value: "final_status"}}},
		"ua":       {inList, []place{{value: "user_agents"}}},
		"codec":    {inList, []place{{value: "codecs"}}},
		"duration": {inMillis, []place{{value: "duration_ms"}}},
		"srd":      {inMillis, []place{{value: "setup_ms"}}},
		"release":  {inRelease, []place{{value: "q850_cause"}, {value: "released_by"}}},
		"loss":     {inReal, []place{{value: lossOf(real, "rtp_fwd_lost", "rtp_fwd_packets")}, {value: lossOf(real, "rtp_rev_lost", "rtp_rev_packets")}}},
		"jitter":   {inMicros, []place{{value: "rtp_fwd_jitter_us"}, {value: "rtp_rev_jitter_us"}}},
		"partial":  {inFlag, []place{{value: "partial"}}},
		"trunk":    {inText, []place{{value: "trunk"}}},
		"mos":      {inReal, []place{{value: "(" + real("mos_x100") + " / 100)"}}},
		"finding":  {inList, []place{{value: "finding_rules"}}},
		"severity": {inRank, []place{{value: "finding_severity"}}},
		"group":    {inText, []place{{value: group}}},
		"tenant":   {inText, []place{{value: "tenant"}}},
	}
}

// txColumns are those of the traffic outside calls, which is stored with
// its addresses and not with user parts.
func txColumns(d Dialect) map[string]column {
	party := userSQLite
	if d == PostgreSQL {
		party = userPostgres
	}
	from, to := party("from_uri"), party("to_uri")
	return map[string]column{
		"from":     {inDigits, []place{from}},
		"to":       {inDigits, []place{to}},
		"number":   {inDigits, []place{from, to}},
		"from.raw": {inText, []place{from}},
		"to.raw":   {inText, []place{to}},
		"src":      {inBlock, []place{{value: "src_ip"}}},
		"dst":      {inBlock, []place{{value: "dst_ip"}}},
		"ip":       {inBlock, []place{{value: "src_ip"}, {value: "dst_ip"}}},
		"port":     {inInteger, []place{{value: "src_port"}, {value: "dst_port"}}},
		"node":     {inText, []place{{value: "node_id"}}},
		"code":     {inInteger, []place{{value: "final_status"}}},
		"method":   {inText, []place{{value: "method"}}},
	}
}

func newDialect(d Dialect, b *builder) dialect {
	if d == SQLite {
		return &sqlite{b}
	}
	return &postgres{b}
}
