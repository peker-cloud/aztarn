// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"slices"
	"time"
)

// ColumnKind is the type of a column outside the database: in the archive and
// in the rows of ReadDay and Load.
type ColumnKind int

// Column kinds, with the Go type of a value that is not absent.
const (
	ColUUID    ColumnKind = iota // [16]byte
	ColTime                      // int64, microseconds since 1970 UTC
	ColInt                       // int64
	ColBool                      // bool
	ColText                      // string
	ColAddress                   // string, an IP address
	ColList                      // []string
	ColJSON                      // string
	// ColBlock is a Protobuf message, []byte, without compression. The
	// database stores it in the columns dict_id and block.
	ColBlock
)

// Column is one column of a DayTable.
type Column struct {
	Name     string
	Kind     ColumnKind
	Nullable bool
	// Added is not 0 for a nullable column that archives of an earlier version
	// do not have, and grows with each version that added some to the table.
	// Their checksum does not cover it.
	Added int
}

// DayTable is a table with one part per day.
type DayTable struct {
	// Name is the one in the archive; Table the one in the database.
	Name, Table string
	Type        DayType
	// Columns in the order of the data model, without the day. The first
	// one is the key.
	Columns []Column
	// Sort is the column that orders the rows of the archive; the key
	// decides between equal values.
	Sort string
}

func aggregateTable(name, table string, t DayType, more ...Column) DayTable {
	return DayTable{Name: name, Table: table, Type: t, Sort: "minute", Columns: append([]Column{
		{"row_id", ColUUID, false, 0},
		{"minute", ColTime, false, 0},
		{"node_id", ColText, false, 0},
		{"source_addr", ColText, false, 0},
		{"name", ColText, false, 0},
		{"count", ColInt, false, 0},
		{"correction", ColBool, false, 0},
	}, more...)}
}

// DayTables are the tables that the archive has. It writes them in this
// format, so a change here needs a new version of it, except for a new
// column that is Added.
var DayTables = []DayTable{
	{Name: "calls", Table: "call", Type: TypeCall, Sort: "start_at", Columns: []Column{
		{"call_uuid", ColUUID, false, 0},
		{"call_id", ColText, false, 0},
		{"start_at", ColTime, false, 0},
		{"end_at", ColTime, false, 0},
		{"answer_at", ColTime, true, 0},
		{"setup_ms", ColInt, true, 0},
		{"duration_ms", ColInt, true, 0},
		{"partial", ColBool, false, 0},
		{"close_reason", ColText, false, 0},
		{"outcome", ColText, true, 0},
		{"final_status", ColInt, true, 0},
		{"released_by", ColText, true, 0},
		{"release_status", ColInt, true, 0},
		{"q850_cause", ColInt, true, 0},
		{"release_reason", ColText, true, 0},
		{"caller", ColText, true, 0},
		{"callee", ColText, true, 0},
		{"caller_digits", ColText, true, 0},
		{"callee_digits", ColText, true, 0},
		{"caller_rev", ColText, true, 0},
		{"callee_rev", ColText, true, 0},
		{"from_uri", ColText, true, 0},
		{"to_uri", ColText, true, 0},
		{"src_ip", ColAddress, true, 0},
		{"src_port", ColInt, true, 0},
		{"dst_ip", ColAddress, true, 0},
		{"dst_port", ColInt, true, 0},
		{"nodes", ColList, false, 0},
		{"user_agents", ColList, true, 0},
		{"codecs", ColList, true, 0},
		{"rtp_fwd_packets", ColInt, true, 0},
		{"rtp_fwd_bytes", ColInt, true, 0},
		{"rtp_fwd_lost", ColInt, true, 0},
		{"rtp_fwd_jitter_us", ColInt, true, 0},
		{"rtp_rev_packets", ColInt, true, 0},
		{"rtp_rev_bytes", ColInt, true, 0},
		{"rtp_rev_lost", ColInt, true, 0},
		{"rtp_rev_jitter_us", ColInt, true, 0},
		{"hops", ColInt, false, 0},
		{"retransmissions", ColInt, false, 0},
		{"flows", ColInt, false, 0},
		{"corrections", ColJSON, true, 0},
		{"overflow", ColJSON, true, 0},
		{"trunk", ColText, true, 0},
		{"mos_x100", ColInt, true, 0},
		{"finding_rules", ColList, true, 0},
		{"finding_severity", ColInt, true, 0},
		{"analysis_ref", ColText, true, 0},
		{"correlation_group", ColUUID, true, 0},
		{"tenant", ColText, true, 0},
		{"trunk_out", ColText, true, 1},
		{"mos_estimated", ColBool, true, 1},
		{"media_class", ColText, true, 1},
		{"count_node", ColText, true, 1},
		{"destination", ColText, true, 1},
		{"findings", ColJSON, true, 1},
		{"tenant_out", ColText, true, 2},
	}},
	{Name: "details", Table: "call_detail", Type: TypeDetail, Columns: []Column{
		{"call_uuid", ColUUID, false, 0}, {"schema", ColInt, false, 0}, {"detail", ColBlock, true, 0},
	}},
	{Name: "additions", Table: "call_addition", Type: TypeDetail, Columns: []Column{
		{"addition_uuid", ColUUID, false, 0}, {"call_uuid", ColUUID, false, 0}, {"schema", ColInt, false, 0}, {"detail", ColBlock, true, 0},
	}},
	aggregateTable("minute_aggregates", "minute_aggregate", TypeMinute, Column{"tenants", ColList, true, 1}, Column{"trunks", ColList, true, 1}),
	aggregateTable("non_invite_aggregates", "non_invite_aggregate", TypeNonInvite),
	{Name: "non_invite_tx", Table: "non_invite_tx", Type: TypeNonInviteTx, Sort: "start_at", Columns: []Column{
		{"tx_uuid", ColUUID, false, 0},
		{"start_at", ColTime, false, 0},
		{"end_at", ColTime, true, 0},
		{"node_id", ColText, false, 0},
		{"method", ColText, false, 0},
		{"final_status", ColInt, true, 0},
		{"src_ip", ColAddress, false, 0},
		{"src_port", ColInt, false, 0},
		{"dst_ip", ColAddress, false, 0},
		{"dst_port", ColInt, false, 0},
		{"from_uri", ColText, true, 0},
		{"to_uri", ColText, true, 0},
		{"messages", ColInt, false, 0},
		{"detail", ColBlock, true, 0},
	}},
}

// Older returns the table as archives of earlier versions have it, the newest
// first; nothing when it never got a column.
func (t *DayTable) Older() (out []*DayTable) {
	for i := len(t.Columns) - 1; i > 0; i-- { // new columns go last
		if t.Columns[i].Added > t.Columns[i-1].Added {
			o := *t
			o.Columns = t.Columns[:i]
			out = append(out, &o)
		}
	}
	return out
}

// InArchive tells whether a table is one of those that the archive has.
func InArchive(table string) bool {
	return slices.ContainsFunc(DayTables, func(t DayTable) bool { return t.Table == table })
}

// TablesOf returns the tables of a data type that the archive has.
func TablesOf(t DayType) (out []*DayTable) {
	for i := range DayTables {
		if DayTables[i].Type == t {
			out = append(out, &DayTables[i])
		}
	}
	return out
}

// Rehydrated is one data type of a day that was read back.
type Rehydrated struct {
	Type DayType
	Rows int64
	// Starts are the smallest and largest start; nil without rows.
	Starts *[2]time.Time
	// ArchivedAt, Checksum and Entry are those of the archive.
	ArchivedAt time.Time
	Checksum   [32]byte
	Entry      []byte
	ExpiresAt  time.Time
}

// Rehydrator brings one archived day back (R-18). It works beside a running
// collector and holds the lock of maintenance.
type Rehydrator interface {
	Days(ctx context.Context) ([]Day, error)
	// Measure returns the stored bytes per data type.
	Measure(ctx context.Context) (map[DayType]int64, error)
	// Load writes the rows of a table where no reader sees them. next
	// returns nil after the last row; it may reuse the row.
	Load(ctx context.Context, t *DayTable, next func() ([]any, error)) error
	// Read reads what Load wrote, in the order of the key.
	Read(ctx context.Context, t *DayTable, fn func(row []any) error) error
	// Attach makes the loaded types readable, all or none.
	Attach(ctx context.Context, types []Rehydrated) error
	RecordJob(ctx context.Context, j Job) error
	// Close removes what was loaded and not attached.
	Close() error
}
