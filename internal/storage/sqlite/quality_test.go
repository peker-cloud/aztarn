// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// oldVersions are the migrations of each family before the analysis existed.
var oldVersions = map[string]int{opsFamily: 2, "calls": 1, "details": 1, "aggregates": 1, "noninvite": 1, "noninvitetx": 1}

// older writes the files of a closed storage again as the version before the
// analysis left them.
func older(t *testing.T, from, to string) {
	t.Helper()
	list, err := loadMigrations(embedded)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(from, "*.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range files {
		name := filepath.Base(p)
		family, _, _ := strings.Cut(strings.TrimSuffix(name, ".db"), "-")
		n, ok := oldVersions[family]
		if !ok {
			continue
		}
		if err := os.WriteFile(filepath.Join(to, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", dsn(filepath.Join(to, name), ""))
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1) // ATTACH is of a connection
		exec := func(text string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(t.Context(), text, args...); err != nil {
				t.Fatalf("%s: %s: %v", name, text, err)
			}
		}
		names := func(text string) (out []string) {
			t.Helper()
			r, err := db.QueryContext(t.Context(), text)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			for r.Next() {
				var s string
				if err := r.Scan(&s); err != nil {
					t.Fatal(err)
				}
				out = append(out, `"`+s+`"`)
			}
			if err := r.Err(); err != nil {
				t.Fatal(err)
			}
			return out
		}
		if _, err := migrate(t.Context(), db, family, list[family][:n], time.Now()); err != nil {
			t.Fatal(err)
		}
		exec("ATTACH ? AS new", p)
		for _, table := range names("SELECT name FROM main.sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name <> 'schema_version'") {
			where := ""
			if table == `"storage_day"` {
				where = " WHERE type NOT IN ('quality_minute', 'finding_ack', 'leg_link')"
			}
			cols := strings.Join(names("SELECT name FROM pragma_table_info('"+strings.Trim(table, `"`)+"')"), ", ")
			exec("INSERT OR REPLACE INTO main." + table + " (" + cols + ") SELECT " + cols + " FROM new." + table + where)
		}
		exec("DETACH new")
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func indexes(t *testing.T, path string) (out string) {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(path, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.QueryRow("SELECT coalesce(group_concat(name, ' ' ORDER BY name), '') FROM sqlite_schema WHERE type = 'index' AND name IN ('call_finding', 'call_trunk_out')").Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The files of the version before open without being written again. What
// their calls do not have stays absent, and their findings can be
// acknowledged.
//
// Requirements: 003/FR-022, 006/FR-015, 006/FR-036
func TestMigrateFromBeforeTheAnalysis(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	yesterday := today.Add(-1)
	s := openStore(t, o, yesterday)
	call := callAt(1, yesterday.Time().Add(time.Hour))
	if err := s.Write(t.Context(), []writeq.Record{call, &writeq.AggregateRows{Rows: []writeq.AggregateRow{{RowID: "a", Minute: yesterday.Time(), Kind: writeq.KindOutcome}}}}); err != nil {
		t.Fatal(err)
	}
	closeStore(t, s)
	from := o.Dir
	o.Dir = filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(o.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	older(t, from, o.Dir)

	s = openStore(t, o, yesterday)
	if s.Schema != KnownSchema() {
		t.Errorf("schema version %d", s.Schema)
	}
	days, err := s.Days(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []storage.Date{yesterday, today} {
		if !slices.ContainsFunc(days, func(x storage.Day) bool {
			return x.Type == storage.TypeFindingAck && x.Day == d && x.State == storage.DayPrepared
		}) {
			t.Errorf("the findings of the calls of %s cannot be acknowledged", d)
		}
	}
	c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: call.UUID}, access.Everything())
	if err != nil || c.State == storage.StateNotFound {
		t.Fatalf("the call: %s, %v", c.State, err)
	}
	if r := c.Row; r.CallID != call.CallID || r.Trunk != nil || r.TrunkOut != nil || r.MOSx100 != nil || r.MOSEstimated != nil || r.MediaClass != nil || r.CountNode != nil || r.Destination != nil ||
		r.FindingRules != nil || r.FindingSeverity != nil || r.Findings != nil || r.AnalysisRef != nil {
		t.Errorf("values that nobody measured: %+v", r)
	}
	// A call can still arrive for that day, with all of its values.
	late := callAt(2, yesterday.Time().Add(2*time.Hour))
	late.TrunkOut, late.Findings = new("late-carrier"), []writeq.Finding{{Rule: "media.none", Version: 1, Severity: writeq.SeverityWarning}}
	now := callAt(3, today.Time())
	if err := s.Write(t.Context(), []writeq.Record{late, now}); err != nil {
		t.Fatal(err)
	}
	if c := readCall(t, s, late); c.Row.TrunkOut == nil || len(c.Row.Findings) != 1 {
		t.Errorf("a new call of an older day: %+v", c.Row)
	}
	// The file of that day has no index for the trunk.
	for _, text := range []string{"trunk:late-carrier", "trunk.out:late-carrier", "trunk:other"} {
		step := storage.SearchStep{Query: parse(t, text, query.Calls), Scope: access.Everything(), From: yesterday.Time(), To: today.Add(1).Time(), Limit: 50}
		res, err := s.Search(t.Context(), step)
		if err != nil || (len(res.Rows) == 1) != (text != "trunk:other") {
			t.Errorf("%s: %+v, %v", text, res, err)
		}
	}
	for _, k := range []storage.TypeDay{{Type: storage.TypeMinute, Day: yesterday}} {
		f, err := s.files.acquire(t.Context(), k, toWrite)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.write.Exec(insertQuality("quality_quarter"), make([]byte, 16), yesterday.Time().UnixMicro()); err != nil {
			t.Errorf("a quarter of an older day: %v", err)
		}
		s.files.release(f)
	}
	closeStore(t, s)
	if got := indexes(t, filepath.Join(o.Dir, "calls-"+yesterday.String()+".db")); got != "" {
		t.Errorf("rows that were stored got an index: %s", got)
	}
	if got := indexes(t, filepath.Join(o.Dir, "calls-"+today.String()+".db")); got != "call_finding call_trunk_out" {
		t.Errorf("indexes of a new day: %q", got)
	}
}

func insertQuality(table string) string {
	return "INSERT INTO " + table + ` (row_id, at, scope, node_id, trunk, destination, correction, "values") VALUES (?, ?, 'total', '', '', '', 0, x'01')`
}

const insertAck = "INSERT INTO finding_ack (id, call_uuid, rule, state, by_id, by_name, at) VALUES (?, ?, 'media.none', 'acknowledged', '1', 'person', ?)"

const insertLink = "INSERT INTO leg_link (id, call_uuid, other_uuid, other_day, first, method, kind, transfer, state, evidence, found_at, at) VALUES (?, ?, ?, ?, 1, 'header', 'deterministic', 0, 'automatic', '[]', ?, ?)"

// Requirements: 003/FR-023, 006/FR-041, 007/FR-009
func TestBackupOfTheAnalysis(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	s := openStore(t, o)
	tables := map[string]storage.DayType{"quality_minute": storage.TypeQualityMinute, "quality_quarter": storage.TypeMinute, "finding_ack": storage.TypeFindingAck, "leg_link": storage.TypeLegLink}
	for table, typ := range tables {
		f, err := s.files.acquire(t.Context(), storage.TypeDay{Type: typ, Day: today}, toCreate)
		if err != nil {
			t.Fatal(err)
		}
		text, args := insertQuality(table), []any{make([]byte, 16), today.Time().UnixMicro()}
		if table == "finding_ack" {
			text, args = insertAck, []any{make([]byte, 16), make([]byte, 16), today.Time().UnixMicro()}
		}
		if table == "leg_link" {
			text, args = insertLink, []any{make([]byte, 16), make([]byte, 16), bytes.Repeat([]byte{1}, 16), today.String(), today.Time().UnixMicro(), today.Time().UnixMicro()}
		}
		if _, err := f.write.Exec(text, args...); err != nil {
			t.Fatal(err)
		}
		if _, err := f.read.Exec("DELETE FROM " + table); err == nil {
			t.Errorf("%s: a reader can delete", table)
		}
		s.files.release(f)
	}
	p, schema := snapshot(t, o)
	to := testOptions(t)
	if err := p.load(t, to, schema); err != nil {
		t.Fatal(err)
	}
	restored := openStore(t, to)
	for table, typ := range tables {
		f, err := restored.files.acquire(t.Context(), storage.TypeDay{Type: typ, Day: today}, toRead)
		if err != nil || f == nil {
			t.Fatalf("%s: no file, %v", table, err)
		}
		var n int
		if err := f.read.QueryRow(fmt.Sprintf("SELECT count(*) FROM %s WHERE at = %d", table, today.Time().UnixMicro())).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d rows, %v", table, n, err)
		}
		restored.files.release(f)
	}
}
