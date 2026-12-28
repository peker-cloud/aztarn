// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// A database of the version before gets its new tables, also for the days
// that it has. No stored day is written again, and what their calls do not
// have stays absent.
//
// Requirements: 003/FR-007, 003/FR-022, 006/FR-015, 006/FR-036
func TestMigrateFromBeforeTheAnalysis(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	admin := d.as(t, d.Admin)
	today := storage.DateOf(time.Now())
	yesterday, tomorrow := today.Add(-1), today.Add(1)
	m := d.maintenance(t)
	all := m.migrations
	m.migrations = all[:2]
	if _, err := m.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := d.as(t, d.Maintenance)
	exec := func(text string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(t.Context(), text, args...); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
	}
	// The day and the call, as that version wrote them.
	for _, typ := range []storage.DayType{storage.TypeCall, storage.TypeDetail, storage.TypeMinute, storage.TypeNonInvite, storage.TypeNonInviteTx} {
		exec("INSERT INTO ops.storage_day (type, day, state, origin, prepared_at) VALUES ($1, $2, 'prepared', 'live', now())", string(typ), pgDate(yesterday))
		for _, table := range dayTables[typ] {
			if table != "quality_quarter" {
				exec("CREATE TABLE " + partition(table, yesterday) + " PARTITION OF calls." + table + " FOR VALUES IN ('" + yesterday.String() + "')")
			}
		}
	}
	call := callAt(1, yesterday.Time().Add(time.Hour))
	other := newDatabase(t)
	from := other.open(t, yesterday)
	if err := from.Write(t.Context(), []writeq.Record{call}); err != nil {
		t.Fatal(err)
	}
	cols := value[string](t, admin, "SELECT string_agg(quote_ident(attname), ', ' ORDER BY attnum) FROM pg_attribute WHERE attrelid = 'calls.call'::regclass AND attnum > 0 AND NOT attisdropped")
	row := value[string](t, other.as(t, other.Admin), "SELECT row_to_json(x)::text FROM (SELECT "+cols+" FROM calls.call) x")
	exec("INSERT INTO calls.call ("+cols+") SELECT "+cols+" FROM json_populate_record(NULL::calls.call, $1::json)", row)
	exec("UPDATE ops.storage_day SET min_start = $1, max_start = $1 WHERE type = 'call'", call.FirstAt)
	const fileOf = "SELECT relfilenode::text FROM pg_class WHERE oid = $1::regclass"
	before := value[string](t, admin, fileOf, partition("call", yesterday))

	s := d.open(t, tomorrow)
	if got := value[string](t, admin, fileOf, partition("call", yesterday)); got != before {
		t.Error("the stored day was written again")
	}
	days, err := d.maintenance(t).Days(t.Context())
	if err != nil || !slices.ContainsFunc(days, func(x storage.Day) bool {
		return x.Type == storage.TypeFindingAck && x.Day == yesterday && x.State == storage.DayPrepared
	}) {
		t.Errorf("the findings of the stored calls cannot be acknowledged: %v", err)
	}
	c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: call.UUID}, access.Everything())
	if err != nil || c.State == storage.StateNotFound {
		t.Fatalf("the call: %s, %v", c.State, err)
	}
	if r := c.Row; r.CallID != call.CallID || r.Trunk != nil || r.TrunkOut != nil || r.MOSx100 != nil || r.MOSEstimated != nil || r.MediaClass != nil || r.CountNode != nil || r.Destination != nil ||
		r.FindingRules != nil || r.FindingSeverity != nil || r.Findings != nil || r.AnalysisRef != nil {
		t.Errorf("values that nobody measured: %+v", r)
	}
	late := callAt(2, yesterday.Time().Add(2*time.Hour))
	late.TrunkOut, late.Findings = new(string), []writeq.Finding{{Rule: "media.none", Version: 1, Severity: writeq.SeverityWarning}}
	if err := s.Write(t.Context(), []writeq.Record{late, callAt(3, today.Time())}); err != nil {
		t.Fatal(err)
	}
	const indexed = "SELECT count(*) FROM pg_index i WHERE i.indrelid = $1::regclass AND (pg_get_indexdef(i.indexrelid) LIKE '%trunk_out IS NOT NULL%' OR pg_get_indexdef(i.indexrelid) LIKE '%finding_severity IS NOT NULL%') AND i.indisvalid"
	for day, want := range map[storage.Date]int{yesterday: 0, today: 2, tomorrow: 2} {
		if n := value[int](t, admin, indexed, partition("call", day)); n != want {
			t.Errorf("%s: %d of the new indexes, want %d", day, n, want)
		}
	}

	// The writer adds to every new table of an older day, and the reader
	// only reads.
	w, r := d.as(t, d.Writer), d.as(t, d.Reader)
	for _, table := range []string{"quality_quarter", "finding_ack", "leg_link"} {
		if _, err := w.Exec(t.Context(), insertRaw(table), pgDate(yesterday)); err != nil {
			t.Errorf("%s: %v", table, err)
		}
		if n := value[int](t, r, "SELECT count(*) FROM calls."+table); n != 1 {
			t.Errorf("%s: the reader sees %d rows", table, n)
		}
		if _, err := r.Exec(t.Context(), insertRaw(table), pgDate(yesterday)); sqlState(err) != codeNoPrivilege {
			t.Errorf("%s: the reader writes: %v", table, err)
		}
		if _, err := w.Exec(t.Context(), "DELETE FROM calls."+table); sqlState(err) != codeNoPrivilege {
			t.Errorf("%s: the writer deletes: %v", table, err)
		}
	}
}

func insertRaw(table string) string {
	if table == "finding_ack" {
		return "INSERT INTO calls.finding_ack (id, call_uuid, at, call_day, rule, state, by_id, by_name) VALUES (gen_random_uuid(), gen_random_uuid(), now(), $1, 'media.none', 'acknowledged', '1', 'person')"
	}
	if table == "leg_link" {
		return "INSERT INTO calls.leg_link (id, call_uuid, other_uuid, found_at, at, call_day, other_day, first, transfer, method, kind, state, evidence) VALUES (gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), now(), now(), $1, $1, true, false, 'header', 'deterministic', 'automatic', '[]')"
	}
	return `INSERT INTO calls.` + table + ` (row_id, at, day, correction, scope, node_id, trunk, destination, "values") VALUES (gen_random_uuid(), now(), $1, false, 'total', '', '', '', '\x01')`
}

// Requirements: 003/FR-023, 006/FR-041, 007/FR-009
func TestBackupOfTheAnalysis(t *testing.T) {
	t.Parallel()
	from, to := newDatabase(t), newDatabase(t)
	today := storage.DateOf(time.Now())
	from.open(t).Close()
	w := from.as(t, from.Writer)
	tables := []string{"quality_minute", "quality_quarter", "finding_ack", "leg_link"}
	for _, table := range tables {
		if _, err := w.Exec(t.Context(), insertRaw(table), pgDate(today)); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := OpenSnapshot(t.Context(), from.Options, true)
	if err != nil {
		t.Fatal(err)
	}
	var p parts
	if err := errors.Join(snap.Write(t.Context(), p.put), snap.Close()); err != nil {
		t.Fatal(err)
	}
	r, err := OpenRestorer(t.Context(), to.Options)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(r.Load(t.Context(), storage.Load{Schema: snap.Schema(), Calls: true, Next: p.next()}), r.Close()); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		query := "SELECT string_agg(x::text, ' ') FROM calls." + table + " x"
		if a, b := value[string](t, from.as(t, from.Admin), query), value[string](t, to.as(t, to.Admin), query); a != b {
			t.Errorf("%s: %s, restored %s", table, a, b)
		}
	}
}
