// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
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
		{"row_id", ColUUID, false},
		{"minute", ColTime, false},
		{"node_id", ColText, false},
		{"source_addr", ColText, false},
		{"name", ColText, false},
		{"count", ColInt, false},
		{"correction", ColBool, false},
	}}
}

// DayTables are the tables with call data. The archive writes them in this
// format, so a change here needs a new version of it.
var DayTables = []DayTable{
	{Name: "calls", Table: "call", Type: TypeCall, Sort: "start_at", Columns: []Column{
		{"call_uuid", ColUUID, false},
		{"call_id", ColText, false},
		{"start_at", ColTime, false},
		{"end_at", ColTime, false},
		{"answer_at", ColTime, true},
		{"setup_ms", ColInt, true},
		{"duration_ms", ColInt, true},
		{"partial", ColBool, false},
		{"close_reason", ColText, false},
		{"outcome", ColText, true},
		{"final_status", ColInt, true},
		{"released_by", ColText, true},
		{"release_status", ColInt, true},
		{"q850_cause", ColInt, true},
		{"release_reason", ColText, true},
		{"caller", ColText, true},
		{"callee", ColText, true},
		{"caller_digits", ColText, true},
		{"callee_digits", ColText, true},
		{"caller_rev", ColText, true},
		{"callee_rev", ColText, true},
		{"from_uri", ColText, true},
		{"to_uri", ColText, true},
		{"src_ip", ColAddress, true},
		{"src_port", ColInt, true},
		{"dst_ip", ColAddress, true},
		{"dst_port", ColInt, true},
		{"nodes", ColList, false},
		{"user_agents", ColList, true},
		{"codecs", ColList, true},
		{"rtp_fwd_packets", ColInt, true},
		{"rtp_fwd_bytes", ColInt, true},
		{"rtp_fwd_lost", ColInt, true},
		{"rtp_fwd_jitter_us", ColInt, true},
		{"rtp_rev_packets", ColInt, true},
		{"rtp_rev_bytes", ColInt, true},
		{"rtp_rev_lost", ColInt, true},
		{"rtp_rev_jitter_us", ColInt, true},
		{"hops", ColInt, false},
		{"retransmissions", ColInt, false},
		{"flows", ColInt, false},
		{"corrections", ColJSON, true},
		{"overflow", ColJSON, true},
		{"trunk", ColText, true},
		{"mos_x100", ColInt, true},
		{"finding_rules", ColList, true},
		{"finding_severity", ColInt, true},
		{"analysis_ref", ColText, true},
		{"correlation_group", ColUUID, true},
		{"tenant", ColText, true},
	}},
	{Name: "details", Table: "call_detail", Type: TypeDetail, Columns: []Column{
		{"call_uuid", ColUUID, false}, {"schema", ColInt, false}, {"detail", ColBlock, true},
	}},
	{Name: "additions", Table: "call_addition", Type: TypeDetail, Columns: []Column{
		{"addition_uuid", ColUUID, false}, {"call_uuid", ColUUID, false}, {"schema", ColInt, false}, {"detail", ColBlock, true},
	}},
	aggregateTable("minute_aggregates", "minute_aggregate", TypeMinute),
	aggregateTable("non_invite_aggregates", "non_invite_aggregate", TypeNonInvite),
	{Name: "non_invite_tx", Table: "non_invite_tx", Type: TypeNonInviteTx, Sort: "start_at", Columns: []Column{
		{"tx_uuid", ColUUID, false},
		{"start_at", ColTime, false},
		{"end_at", ColTime, true},
		{"node_id", ColText, false},
		{"method", ColText, false},
		{"final_status", ColInt, true},
		{"src_ip", ColAddress, false},
		{"src_port", ColInt, false},
		{"dst_ip", ColAddress, false},
		{"dst_port", ColInt, false},
		{"from_uri", ColText, true},
		{"to_uri", ColText, true},
		{"messages", ColInt, false},
		{"detail", ColBlock, true},
	}},
}

// TablesOf returns the tables of a data type.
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
