// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

func dayFiles(t *testing.T, dir string) (out []string) {
	t.Helper()
	list, err := filepath.Glob(filepath.Join(dir, "*-*.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		out = append(out, filepath.Base(p))
	}
	return out
}

// Each record goes to the file of its day and type, in WAL mode, and a file
// exists only when something was stored in it.
//
// Requirements: 003/FR-010, 003/FR-016
func TestFilePerDayAndType(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	yesterday := today.Add(-1)
	s := openStore(t, o, yesterday)
	if l := dayFiles(t, o.Dir); len(l) != 0 {
		t.Errorf("files of prepared days: %v", l)
	}
	call := callAt(1, yesterday.Time().Add(23*time.Hour))
	if err := s.Write(t.Context(), []writeq.Record{
		call, &writeq.LateAddition{UUID: writeq.UUID{2}, CallUUID: call.UUID, Day: yesterday, Detail: []byte{1}},
		&writeq.AggregateRows{Rows: []writeq.AggregateRow{{RowID: "a", Minute: today.Time(), Kind: writeq.KindOutcome}, {RowID: "b", Minute: today.Time(), Kind: writeq.KindMethod}}},
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{"aggregates-" + today.String() + ".db", "calls-" + yesterday.String() + ".db", "details-" + yesterday.String() + ".db", "noninvite-" + today.String() + ".db"}
	if l := dayFiles(t, o.Dir); !slices.Equal(l, want) {
		t.Errorf("files %v\nwant %v", l, want)
	}
	for k, f := range s.files.open {
		var mode, sync string
		if err := errors.Join(f.read.QueryRow("PRAGMA journal_mode").Scan(&mode), f.write.QueryRow("PRAGMA synchronous").Scan(&sync)); err != nil || mode != "wal" || sync != "2" {
			t.Errorf("%v: journal_mode %s, synchronous %s, %v", k, mode, sync, err)
		}
		if _, err := f.read.Exec("CREATE TABLE x (y)"); err == nil {
			t.Error("a read connection can write")
		}
	}
	if checkModes {
		for _, name := range append(want, opsName, lockName, ".") {
			if st, err := os.Stat(filepath.Join(o.Dir, name)); err != nil || st.Mode().Perm()&0o077 != 0 {
				t.Errorf("%s: %v %v", name, st.Mode(), err)
			}
		}
	}
	// Another process reads while the collector writes. It changes nothing.
	r, err := OpenReader(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if c, err := r.ReadCall(t.Context(), storage.CallRef{UUID: call.UUID}, access.Everything()); err != nil || c.State == storage.StateNotFound {
		t.Errorf("read by another process: %v %+v", err, c)
	}
	sizes, err := r.DaySizes(t.Context())
	if n := sizes[storage.TypeDay{Type: storage.TypeCall, Day: yesterday}]; err != nil || n == 0 || len(sizes) != 4 {
		t.Errorf("sizes %v %v", sizes, err)
	}
}

// Requirements: 003/FR-016
func TestOpenFilesAreBounded(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	fake := clock.NewFake(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	o.Clock = fake
	today := storage.DateOf(fake.Now())
	var days []storage.Date
	for i := range 18 {
		days = append(days, today.Add(-i))
	}
	s := openStore(t, o, days...)
	most := 0
	see := func() {
		s.files.mu.Lock()
		defer s.files.mu.Unlock()
		most = max(most, len(s.files.open)+1) // ops.db
	}
	var calls []*writeq.CallRecord
	for i, d := range days {
		calls = append(calls, callAt(byte(i+1), d.Time()))
		if err := s.Write(t.Context(), []writeq.Record{calls[i]}); err != nil {
			t.Fatal(err)
		}
		see()
	}
	p, err := s.ListCalls(t.Context(), storage.CallRange{From: today.Add(-60).Time(), To: today.Add(1).Time(), Limit: 100})
	if err != nil || len(p.Rows) != len(days) {
		t.Fatalf("%v: %d rows", err, len(p.Rows))
	}
	for _, r := range calls[:6] {
		if c := readCall(t, s, r); c.State == storage.StateNotFound {
			t.Errorf("call of %s not found", r.Day)
		}
		see()
	}
	if most != maxOpen {
		t.Errorf("%d files open at once, limit %d", most, maxOpen)
	}
	if l := dayFiles(t, o.Dir); len(l) != 2*len(days) {
		t.Errorf("%d files", len(l))
	}

	// While every file is in use, another one has to wait for the next try.
	var used []*file
	for i := range maxOpen - 1 {
		f, err := s.files.acquire(t.Context(), storage.TypeDay{Type: storage.TypeCall, Day: days[i]}, toRead)
		if err != nil {
			t.Fatal(err)
		}
		used = append(used, f)
	}
	if _, err := s.files.acquire(t.Context(), storage.TypeDay{Type: storage.TypeCall, Day: days[17]}, toRead); !errors.Is(err, storage.ErrUnavailable) {
		t.Errorf("one file more than allowed: %v", err)
	}
	for _, f := range used[1:] {
		s.files.release(f)
	}
	fake.Advance(idleAfter + 2*idleCheck)
	open := func() int {
		s.files.mu.Lock()
		defer s.files.mu.Unlock()
		return len(s.files.open)
	}
	for end := time.Now().Add(10 * time.Second); open() != 1 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond) //aztarn:allow-sleep files are closed by a goroutine
	}
	if n := open(); n != 1 {
		t.Errorf("%d files open after %s without use, want the one in use", n, idleAfter)
	}
	s.files.release(used[0])
	// A closed file has no WAL.
	if l, _ := filepath.Glob(filepath.Join(o.Dir, "calls-*-wal")); len(l) != 1 {
		t.Errorf("WAL files %v", l)
	}
}

// Requirements: 003/FR-034, 003/FR-036
func TestOneWriter(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	if _, err := OpenReader(t.Context(), o); !errcode.Is(err, errcode.StorageUnreachable) {
		t.Errorf("read without a directory: %v", err)
	}
	if _, err := OpenMaintenance(t.Context(), o); !errcode.Is(err, errcode.StorageUnreachable) {
		t.Errorf("maintenance without a directory: %v", err)
	}
	if _, err := os.Stat(o.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a command created the directory: %v", err)
	}
	s := openStore(t, o)
	if _, err := Open(t.Context(), o, StartOptions{}); !errcode.Is(err, errcode.StorageOtherWriter) {
		t.Errorf("second collector: %v", err)
	}
	if _, err := OpenMaintenance(t.Context(), o); !errcode.Is(err, errcode.StorageOtherWriter) {
		t.Errorf("maintenance while the collector runs: %v", err)
	}
	closeStore(t, s)
	if err := s.Write(t.Context(), []writeq.Record{callAt(1, time.Now())}); err == nil {
		t.Error("a closed storage accepts records")
	}
	m, err := OpenMaintenance(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), o, StartOptions{}); !errcode.Is(err, errcode.StorageOtherWriter) {
		t.Errorf("collector while maintenance runs: %v", err)
	}
	closeStore(t, m)

	file := testOptions(t)
	if err := os.WriteFile(file.Dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), file, StartOptions{}); !errcode.Is(err, errcode.StorageUnreachable) {
		t.Errorf("a file instead of a directory: %v", err)
	}
	if checkModes {
		if err := os.Chmod(o.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(t.Context(), o, StartOptions{}); !errcode.Is(err, errcode.StorageUnreachable) || !strings.Contains(err.Error(), "0755") {
			t.Errorf("a directory that others can read: %v", err)
		}
	}
}

// Dropping a day deletes its file with its WAL, after the reads that use it.
// Freezing measures it, and both can be repeated.
//
// Requirements: 003/FR-010, 003/FR-014
func TestDropDeletesFiles(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	old := today.Add(-9)
	s := openStore(t, o, old)
	m := s.Maintenance()
	ctx := t.Context()
	call := callAt(1, old.Time())
	if err := s.Write(ctx, []writeq.Record{call, callAt(2, old.Time())}); err != nil {
		t.Fatal(err)
	}
	k := storage.TypeDay{Type: storage.TypeDetail, Day: old}
	p := filepath.Join(o.Dir, "details-"+old.String()+".db")
	if _, err := os.Stat(p + "-wal"); err != nil {
		t.Fatal(err)
	}
	size, err := m.Freeze(ctx, k.Type, k.Day)
	if st, serr := os.Stat(p); err != nil || serr != nil || *size.Rows != 2 || size.Bytes != st.Size() {
		t.Errorf("frozen: %+v, %v %v", size, err, serr)
	}
	if again, err := m.Freeze(ctx, k.Type, k.Day); err != nil || *again.Rows != 2 || again.Bytes != size.Bytes {
		t.Errorf("frozen again: %+v %v", again, err)
	}
	if empty, err := m.Freeze(ctx, storage.TypeMinute, old); err != nil || *empty.Rows != 0 || empty.Bytes != 0 {
		t.Errorf("day without a file: %+v %v", empty, err)
	}
	if _, err := m.Freeze(ctx, k.Type, old.Add(-1)); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("a day that was never stored: %v", err)
	}
	if err := m.MarkArchived(ctx, storage.TypeCall, old, [32]byte{1}, []byte("{}")); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("archived before it was frozen: %v", err)
	}
	if err := m.MarkArchived(ctx, k.Type, old, [32]byte{1}, []byte("{}")); err != nil {
		t.Error(err)
	}

	// The drop waits for a read of the file, and new reads find no detail.
	f, err := s.files.acquire(ctx, k, toRead)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		d, err := m.Drop(ctx, k.Type, k.Day, storage.DropRetention)
		if err == nil && d.Bytes != size.Bytes {
			err = fmt.Errorf("dropped size %d, want %d", d.Bytes, size.Bytes)
		}
		done <- err
	}()
	removing := func() bool {
		s.files.mu.Lock()
		defer s.files.mu.Unlock()
		return s.files.removing[k]
	}
	for !removing() {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep the drop runs in a goroutine
	}
	if c := readCall(t, s, call); c.State != storage.StateDetailExpired {
		t.Errorf("call while its detail is dropped: %s", c.State)
	}
	if err := f.read.QueryRow("SELECT count(*) FROM call_detail").Scan(new(int)); err != nil {
		t.Errorf("the read in progress: %v", err)
	}
	s.files.release(f)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if l, _ := filepath.Glob(p + "*"); len(l) != 0 {
		t.Errorf("left after the drop: %v", l)
	}
	if d, err := m.Drop(ctx, k.Type, k.Day, storage.DropEarly); err != nil || d.Bytes != size.Bytes {
		t.Errorf("dropped again: %+v %v", d, err)
	}
	days, err := m.Days(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.Type == k.Type && d.Day == old && (d.State != storage.DayDropped || d.DropReason != storage.DropRetention || d.ArchivedAt == nil || d.Checksum[0] != 1) {
			t.Errorf("%+v", d)
		}
	}
	if c := readCall(t, s, call); c.State != storage.StateDetailExpired || !c.Archived {
		t.Errorf("after the drop: %+v", c)
	}
	if err := m.TrimHistory(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if after, _ := m.Days(ctx); len(after) != len(days)-1 {
		t.Errorf("%d days after the history was trimmed, %d before", len(after), len(days))
	}
}

// Requirements: 003/FR-014
func TestDropWaitIsBounded(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	fake := clock.NewFake(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	o.Clock = fake
	old := storage.DateOf(fake.Now()).Add(-9)
	s := openStore(t, o, old)
	if err := s.Write(t.Context(), []writeq.Record{callAt(1, old.Time())}); err != nil {
		t.Fatal(err)
	}
	k := storage.TypeDay{Type: storage.TypeCall, Day: old}
	f, err := s.files.acquire(t.Context(), k, toRead)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.Maintenance().Drop(t.Context(), k.Type, k.Day, storage.DropRetention)
		done <- err
	}()
	for waiting := true; waiting; {
		select {
		case err = <-done:
			waiting = false
		case <-time.After(5 * time.Millisecond):
			fake.Advance(time.Second)
		}
	}
	if !errors.Is(err, storage.ErrUnavailable) {
		t.Errorf("drop of a file that is read for long: %v", err)
	}
	// The day is closed, its file is still there and the next run finishes.
	if c := readCall(t, s, callAt(1, old.Time())); c.State == storage.StateNotFound {
		t.Error("the file disappeared")
	}
	s.files.release(f)
	if _, err := s.Maintenance().Drop(t.Context(), k.Type, k.Day, storage.DropRetention); err != nil {
		t.Error(err)
	}
	if l := dayFiles(t, o.Dir); slices.ContainsFunc(l, func(n string) bool { return strings.HasPrefix(n, "calls-") }) {
		t.Errorf("files %v", l)
	}
}

// A file that cannot be written leaves the batch in the journal. It is
// applied before the next batch, and before its day is dropped.
//
// Requirements: 003/FR-006, 003/FR-027
func TestJournalAfterAnError(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	old := storage.DateOf(time.Now()).Add(-3)
	s := openStore(t, o, old)
	ctx := t.Context()
	failAt := func(n int) {
		s.fault = func(step string, i int) error {
			if step == stepFile && i == n {
				s.fault = nil
				return errors.New("no space")
			}
			return nil
		}
	}
	first, second := callAt(1, old.Time()), callAt(2, old.Time())
	failAt(1)
	if err := s.Write(ctx, []writeq.Record{first}); !errors.Is(err, storage.ErrUnavailable) {
		t.Fatalf("%v", err)
	}
	if c := readCall(t, s, first); c.State != storage.StateNotFound {
		t.Errorf("a call whose batch is not complete: %s", c.State)
	}
	if err := s.Write(ctx, []writeq.Record{first, second}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*writeq.CallRecord{first, second} {
		if c := readCall(t, s, r); c.State == storage.StateNotFound {
			t.Errorf("call %v is missing", r.UUID[0])
		}
	}
	if n := o.Metrics.Counter("collector_storage_rows_total", "call").Value(); n != 2 {
		t.Errorf("%d calls counted, want 2", n)
	}
	if n := o.Metrics.Counter("collector_storage_retries_total", "duplicate").Value(); n != 1 {
		t.Errorf("%d batches with stored records, want 1", n)
	}

	third := callAt(3, old.Time())
	failAt(1)
	if err := s.Write(ctx, []writeq.Record{third}); err == nil {
		t.Fatal("no error")
	}
	if err := s.Ready(ctx); err != nil || s.pending {
		t.Errorf("ready: %v, waiting batch %v", err, s.pending)
	}
	failAt(1)
	if err := s.Write(ctx, []writeq.Record{callAt(4, old.Time())}); err == nil {
		t.Fatal("no error")
	}
	if d, err := s.Maintenance().Freeze(ctx, storage.TypeCall, old); err != nil || *d.Rows != 4 {
		t.Errorf("frozen with %+v, %v; want the 4 calls", d, err)
	}

	// A journal that cannot be read stops the writes and is kept.
	if _, err := s.files.ops.write.Exec("INSERT INTO batch_journal (format, data) VALUES (1, x'ff')"); err != nil {
		t.Fatal(err)
	}
	s.pending = true
	if err := s.Write(ctx, []writeq.Record{callAt(5, old.Time())}); !errors.Is(err, errJournal) {
		t.Errorf("journal that cannot be read: %v", err)
	}
	closeStore(t, s)
	if _, err := Open(ctx, o, StartOptions{}); !errcode.Is(err, errcode.StorageUnreachable) || !strings.Contains(err.Error(), "journal") {
		t.Errorf("start: %v", err)
	}
}

// Requirements: 003/FR-027
func TestJournalFormat(t *testing.T) {
	t.Parallel()
	in := &rows.Table{Type: storage.TypeCall, Day: storage.DateOf(time.Date(1965, 1, 1, 0, 0, 0, 0, time.UTC)), Name: "call", Columns: []string{"a", "b", "c", "d"}}
	for i := range 5 {
		in.Rows = append(in.Rows, []any{nil, int64(-i), strings.Repeat("x", i), make([]byte, i*journalChunk/4)})
	}
	var chunks [][]byte
	if err := encodeTable(in, func(b []byte) error { chunks = append(chunks, slices.Clone(b)); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 {
		t.Errorf("%d chunks", len(chunks))
	}
	var got [][]any
	for _, c := range chunks {
		out, err := decodeTable(c)
		if err != nil {
			t.Fatal(err)
		}
		if out.Type != in.Type || out.Day != in.Day || out.Name != in.Name || !slices.Equal(out.Columns, in.Columns) {
			t.Errorf("%+v", out)
		}
		got = append(got, out.Rows...)
	}
	for i, r := range in.Rows {
		if fmt.Sprintf("%#v", got[i][:3]) != fmt.Sprintf("%#v", r[:3]) || got[i][3] == nil || len(got[i][3].([]byte)) != len(r[3].([]byte)) {
			t.Errorf("row %d: %#v", i, got[i][:3])
		}
	}
	short := chunks[1]
	for _, n := range []int{0, 1, 3, 10, len(short) - 1} {
		if _, err := decodeTable(short[:n]); !errors.Is(err, errJournal) {
			t.Errorf("%d bytes of a chunk: %v", n, err)
		}
	}
	if err := encodeTable(&rows.Table{Columns: []string{"a"}, Rows: [][]any{{1.5}}}, nil); err == nil {
		t.Error("a value of an unknown type")
	}
}

// Files of an older version are migrated when they are opened; a newer one
// is left as it is.
//
// Requirements: 003/FR-022
func TestMigrateFiles(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	s := openStore(t, o)
	call := callAt(1, today.Time())
	if err := s.Write(t.Context(), []writeq.Record{call}); err != nil {
		t.Fatal(err)
	}
	closeStore(t, s)

	next := o
	next.migrations = map[string][]migration{}
	base, err := loadMigrations(embedded)
	if err != nil {
		t.Fatal(err)
	}
	for k, l := range base {
		next.migrations[k] = slices.Clone(l)
	}
	next.migrations[opsFamily] = append(next.migrations[opsFamily], migration{version: len(base[opsFamily]) + 1, name: "empty"})
	next.migrations["calls"] = append(next.migrations["calls"], migration{version: len(base["calls"]) + 1, name: "more", sql: "ALTER TABLE call ADD COLUMN more TEXT; CREATE INDEX call_more ON call (more)"})
	if _, err := OpenReader(t.Context(), next); !errcode.Is(err, errcode.StorageMigrationsPending) {
		t.Errorf("a command before the collector migrated: %v", err)
	}
	s = openStore(t, next)
	if s.Schema != len(next.migrations[opsFamily]) {
		t.Errorf("schema version %d", s.Schema)
	}
	if c := readCall(t, s, call); c.State == storage.StateNotFound {
		t.Error("the call disappeared")
	}
	f, err := s.files.acquire(t.Context(), storage.TypeDay{Type: storage.TypeCall, Day: today}, toWrite)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := userVersion(t.Context(), f.write); err != nil || v != len(next.migrations["calls"]) {
		t.Errorf("day file: version %d, %v", v, err)
	}
	if err := f.read.QueryRow("SELECT count(more) FROM call").Scan(new(int)); err != nil {
		t.Error(err)
	}
	s.files.release(f)
	var n int
	if err := s.files.ops.read.QueryRow("SELECT count(*) FROM schema_version WHERE name IN ('initial', 'empty') AND applied_at > 0 AND binary_version <> ''").Scan(&n); err != nil || n != 2 {
		t.Errorf("%d migrations in the history, %v", n, err)
	}
	closeStore(t, s)

	if _, err := Open(t.Context(), o, StartOptions{}); !errcode.Is(err, errcode.StorageSchemaNewer) {
		t.Errorf("newer schema: %v", err)
	}
	if _, err := OpenReader(t.Context(), o); !errcode.Is(err, errcode.StorageSchemaNewer) {
		t.Errorf("a command with a newer schema: %v", err)
	}

	// A migration that fails changes nothing and is tried again.
	failing := next
	failing.migrations = map[string][]migration{opsFamily: append(slices.Clone(next.migrations[opsFamily]), migration{version: len(next.migrations[opsFamily]) + 1, name: "fails", sql: "CREATE TABLE left_over (x); SELECT nothing FROM nowhere"})}
	if _, err := Open(t.Context(), failing, StartOptions{}); !errcode.Is(err, errcode.StorageMigrationFailed) {
		t.Errorf("migration that fails: %v", err)
	}
	db, err := sql.Open("sqlite", dsn(filepath.Join(o.Dir, opsName), ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name = 'left_over'").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d tables of the failed migration, %v", n, err)
	}
}

// Requirements: 003/FR-022
func TestEmbeddedMigrations(t *testing.T) {
	t.Parallel()
	m, err := loadMigrations(embedded)
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range []string{opsFamily, "calls", "details", "aggregates", "noninvite", "noninvitetx", "quality", "acknowledgements", "links"} {
		if len(m[family]) == 0 {
			t.Errorf("no migrations of %s", family)
		}
	}
	if KnownSchema() != len(m[opsFamily]) {
		t.Error("schema version")
	}
	file := func() *fstest.MapFile { return &fstest.MapFile{Data: []byte("SELECT 1")} }
	for name, f := range map[string]fstest.MapFS{
		"a gap":             {"migrations/ops/0001_a.sql": file(), "migrations/ops/0003_b.sql": file()},
		"no number":         {"migrations/ops/first.sql": file()},
		"only in day files": {"migrations/ops/0001_a.sql": file(), "migrations/calls/0001_a.sql": file(), "migrations/calls/0002_b.sql": file()},
	} {
		if _, err := loadMigrations(f); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Requirements: 003/FR-030
func TestLastJobs(t *testing.T) {
	t.Parallel()
	s := openStore(t, testOptions(t))
	m := s.Maintenance()
	if j, err := s.LastJobs(t.Context()); err != nil || j != nil {
		t.Errorf("without jobs: %+v %v", j, err)
	}
	now := time.Now().Truncate(time.Microsecond)
	add := func(typ storage.DayType, day storage.Date, at time.Time, result string) {
		t.Helper()
		if err := m.RecordJob(t.Context(), storage.Job{Kind: storage.JobDrop, Type: typ, Day: day, StartedAt: at, EndedAt: at, Result: result}); err != nil {
			t.Fatal(err)
		}
	}
	add(storage.TypeCall, 1, now.Add(-48*time.Hour), storage.JobFailed) // too old
	add(storage.TypeCall, 2, now.Add(-2*time.Hour), storage.JobFailed)
	add(storage.TypeCall, 2, now.Add(-time.Hour), storage.JobOK) // the next try succeeded
	add("", 0, now, storage.JobFailed)
	// A nightly backup does not tell that maintenance runs.
	if err := m.RecordJob(t.Context(), storage.Job{Kind: storage.JobBackup, StartedAt: now, EndedAt: now.Add(time.Hour), Result: storage.JobOK}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.LastJobs(t.Context()); err != nil || j == nil || !j.At.Equal(now) || j.Failed != 1 {
		t.Errorf("%+v %v", j, err)
	}
	if _, err := s.files.ops.write.Exec("WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < ?) INSERT INTO storage_job (kind, started_at, ended_at) SELECT 'drop', x, x FROM c", storage.MaxJobs); err != nil {
		t.Fatal(err)
	}
	add("", 0, now, storage.JobOK)
	var n int
	if err := s.files.ops.read.QueryRow("SELECT count(*) FROM storage_job").Scan(&n); err != nil || n != storage.MaxJobs {
		t.Errorf("%d jobs kept, %v", n, err)
	}
	release, ok, err := m.Lock(t.Context())
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, ok, _ := s.Maintenance().Lock(t.Context()); ok {
		t.Error("two maintenance runs at the same time")
	}
	release()
}
