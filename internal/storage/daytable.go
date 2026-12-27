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
	// Added marks a nullable column that archives of an earlier version do
	// not have. Their checksum does not cover it.
	Added bool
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

func aggregateTable(name, table string, t DayType) DayTable {
	return DayTable{Name: name, Table: table, Type: t, Sort: "minute", Columns: []Column{
		{"row_id", ColUUID, false, false},
		{"minute", ColTime, false, false},
		{"node_id", ColText, false, false},
		{"source_addr", ColText, false, false},
		{"name", ColText, false, false},
		{"count", ColInt, false, false},
		{"correction", ColBool, false, false},
	}}
}

// DayTables are the tables that the archive has. It writes them in this
// format, so a change here needs a new version of it, except for a new
// column that is Added.
var DayTables = []DayTable{
	{Name: "calls", Table: "call", Type: TypeCall, Sort: "start_at", Columns: []Column{
		{"call_uuid", ColUUID, false, false},
		{"call_id", ColText, false, false},
		{"start_at", ColTime, false, false},
		{"end_at", ColTime, false, false},
		{"answer_at", ColTime, true, false},
		{"setup_ms", ColInt, true, false},
		{"duration_ms", ColInt, true, false},
		{"partial", ColBool, false, false},
		{"close_reason", ColText, false, false},
		{"outcome", ColText, true, false},
		{"final_status", ColInt, true, false},
		{"released_by", ColText, true, false},
		{"release_status", ColInt, true, false},
		{"q850_cause", ColInt, true, false},
		{"release_reason", ColText, true, false},
		{"caller", ColText, true, false},
		{"callee", ColText, true, false},
		{"caller_digits", ColText, true, false},
		{"callee_digits", ColText, true, false},
		{"caller_rev", ColText, true, false},
		{"callee_rev", ColText, true, false},
		{"from_uri", ColText, true, false},
		{"to_uri", ColText, true, false},
		{"src_ip", ColAddress, true, false},
		{"src_port", ColInt, true, false},
		{"dst_ip", ColAddress, true, false},
		{"dst_port", ColInt, true, false},
		{"nodes", ColList, false, false},
		{"user_agents", ColList, true, false},
		{"codecs", ColList, true, false},
		{"rtp_fwd_packets", ColInt, true, false},
		{"rtp_fwd_bytes", ColInt, true, false},
		{"rtp_fwd_lost", ColInt, true, false},
		{"rtp_fwd_jitter_us", ColInt, true, false},
		{"rtp_rev_packets", ColInt, true, false},
		{"rtp_rev_bytes", ColInt, true, false},
		{"rtp_rev_lost", ColInt, true, false},
		{"rtp_rev_jitter_us", ColInt, true, false},
		{"hops", ColInt, false, false},
		{"retransmissions", ColInt, false, false},
		{"flows", ColInt, false, false},
		{"corrections", ColJSON, true, false},
		{"overflow", ColJSON, true, false},
		{"trunk", ColText, true, false},
		{"mos_x100", ColInt, true, false},
		{"finding_rules", ColList, true, false},
		{"finding_severity", ColInt, true, false},
		{"analysis_ref", ColText, true, false},
		{"correlation_group", ColUUID, true, false},
		{"tenant", ColText, true, false},
		{"trunk_out", ColText, true, true},
		{"mos_estimated", ColBool, true, true},
		{"media_class", ColText, true, true},
		{"count_node", ColText, true, true},
		{"destination", ColText, true, true},
		{"findings", ColJSON, true, true},
	}},
	{Name: "details", Table: "call_detail", Type: TypeDetail, Columns: []Column{
		{"call_uuid", ColUUID, false, false}, {"schema", ColInt, false, false}, {"detail", ColBlock, true, false},
	}},
	{Name: "additions", Table: "call_addition", Type: TypeDetail, Columns: []Column{
		{"addition_uuid", ColUUID, false, false}, {"call_uuid", ColUUID, false, false}, {"schema", ColInt, false, false}, {"detail", ColBlock, true, false},
	}},
	aggregateTable("minute_aggregates", "minute_aggregate", TypeMinute),
	aggregateTable("non_invite_aggregates", "non_invite_aggregate", TypeNonInvite),
	{Name: "non_invite_tx", Table: "non_invite_tx", Type: TypeNonInviteTx, Sort: "start_at", Columns: []Column{
		{"tx_uuid", ColUUID, false, false},
		{"start_at", ColTime, false, false},
		{"end_at", ColTime, true, false},
		{"node_id", ColText, false, false},
		{"method", ColText, false, false},
		{"final_status", ColInt, true, false},
		{"src_ip", ColAddress, false, false},
		{"src_port", ColInt, false, false},
		{"dst_ip", ColAddress, false, false},
		{"dst_port", ColInt, false, false},
		{"from_uri", ColText, true, false},
		{"to_uri", ColText, true, false},
		{"messages", ColInt, false, false},
		{"detail", ColBlock, true, false},
	}},
}

// Older returns the table as archives of an earlier version have it, nil when
// it never got a column.
func (t *DayTable) Older() *DayTable {
	i := slices.IndexFunc(t.Columns, func(c Column) bool { return c.Added })
	if i < 0 {
		return nil
	}
	o := *t
	o.Columns = t.Columns[:i] // new columns go last
	return &o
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
