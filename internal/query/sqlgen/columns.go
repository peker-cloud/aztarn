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

// counts are the columns of the counts of calls that a scope looks at.
var counts = map[string]column{
	"tenant": {of: []place{{value: "tenants"}}, kind: inList},
	"trunk":  {of: []place{{value: "trunks"}}, kind: inList},
	"node":   {of: []place{{value: "node_id"}}},
}

// analyzed is when the findings of a call are known.
const analyzed sql = "(analysis_ref IS NOT NULL)"

func callColumns(d Dialect) map[string]column {
	real := newDialect(d, nil).real
	caller := place{value: "caller", digits: "caller_digits", rev: "caller_rev"}
	callee := place{value: "callee", digits: "callee_digits", rev: "callee_rev"}
	return map[string]column{
		"from":        {kind: inNumber, of: []place{caller}},
		"to":          {kind: inNumber, of: []place{callee}},
		"number":      {kind: inNumber, of: []place{caller, callee}},
		"from.raw":    {kind: inText, of: []place{caller}},
		"to.raw":      {kind: inText, of: []place{callee}},
		"callid":      {kind: inText, of: []place{{value: "call_id"}}},
		"src":         {kind: inBlock, of: []place{{value: "src_ip"}}},
		"dst":         {kind: inBlock, of: []place{{value: "dst_ip"}}},
		"ip":          {kind: inBlock, of: []place{{value: "src_ip"}, {value: "dst_ip"}}},
		"port":        {kind: inInteger, of: []place{{value: "src_port"}, {value: "dst_port"}}},
		"node":        {kind: inList, of: []place{{value: "nodes"}}},
		"node.first":  {kind: inText, of: []place{{value: "count_node"}}},
		"media":       {kind: inText, of: []place{{value: "media_class"}}},
		"code":        {kind: inInteger, of: []place{{value: "final_status"}}},
		"ua":          {kind: inList, of: []place{{value: "user_agents"}}},
		"codec":       {kind: inList, of: []place{{value: "codecs"}}},
		"duration":    {kind: inMillis, of: []place{{value: "duration_ms"}}},
		"ended":       {kind: inTime, of: []place{{value: "end_at"}}},
		"srd":         {kind: inMillis, of: []place{{value: "setup_ms"}}},
		"release":     {kind: inRelease, of: []place{{value: "q850_cause"}, {value: "released_by"}}},
		"loss":        {kind: inReal, of: []place{{value: lossOf(real, "rtp_fwd_lost", "rtp_fwd_packets")}, {value: lossOf(real, "rtp_rev_lost", "rtp_rev_packets")}}},
		"jitter":      {kind: inMicros, of: []place{{value: "rtp_fwd_jitter_us"}, {value: "rtp_rev_jitter_us"}}},
		"partial":     {kind: inFlag, of: []place{{value: "partial"}}},
		"trunk":       {kind: inText, names: ofTrunks, of: []place{{value: "trunk"}, {value: "trunk_out"}}},
		"trunk.in":    {kind: inText, names: ofTrunks, of: []place{{value: "trunk"}}},
		"trunk.out":   {kind: inText, names: ofTrunks, of: []place{{value: "trunk_out"}}},
		"destination": {kind: inText, of: []place{{value: "destination"}}},
		"mos":         {kind: inReal, of: []place{{value: "(" + real("mos_x100") + " / 100)"}}},
		"finding":     {kind: inList, of: []place{{value: "finding_rules"}}, known: analyzed},
		"severity":    {kind: inRank, of: []place{{value: "finding_severity"}}, known: analyzed},
		"group":       {kind: inCalls, of: []place{{value: "call_uuid"}}},
		"tenant":      {kind: inText, names: ofTenants, of: []place{{value: "tenant"}, {value: "tenant_out"}}},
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
		"from":     {kind: inDigits, of: []place{from}},
		"to":       {kind: inDigits, of: []place{to}},
		"number":   {kind: inDigits, of: []place{from, to}},
		"from.raw": {kind: inText, of: []place{from}},
		"to.raw":   {kind: inText, of: []place{to}},
		"src":      {kind: inBlock, of: []place{{value: "src_ip"}}},
		"dst":      {kind: inBlock, of: []place{{value: "dst_ip"}}},
		"ip":       {kind: inBlock, of: []place{{value: "src_ip"}, {value: "dst_ip"}}},
		"port":     {kind: inInteger, of: []place{{value: "src_port"}, {value: "dst_port"}}},
		"node":     {kind: inText, of: []place{{value: "node_id"}}},
		"code":     {kind: inInteger, of: []place{{value: "final_status"}}},
		"method":   {kind: inText, of: []place{{value: "method"}}},
	}
}

func newDialect(d Dialect, b *builder) dialect {
	if d == SQLite {
		return &sqlite{b}
	}
	return &postgres{b}
}
