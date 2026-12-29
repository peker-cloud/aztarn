// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/chain"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

var january = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

type ledger struct {
	*FileSink
	t       *testing.T
	state   string
	n       int
	bytes   int64
	keep    time.Duration
	deleted []Expired
}

func newLedger(t *testing.T) *ledger {
	l := &ledger{t: t, state: t.TempDir(), bytes: 1 << 40, keep: 365 * 24 * time.Hour}
	l.open()
	return l
}

func (l *ledger) open() {
	l.t.Helper()
	s, err := OpenAudit(l.state)
	if err != nil {
		l.t.Fatal(err)
	}
	s.Limits = func() (int64, time.Duration) { return l.bytes, l.keep }
	s.Deleted = func(e Expired) { l.deleted = append(l.deleted, e) }
	s.MaxFileBytes = 1000
	l.FileSink = s
}

func (l *ledger) add(at time.Time) {
	l.t.Helper()
	l.n++
	if err := l.Write(Record{At: at, Actor: state.Actor{User: "root"}, Action: ActionStorageRestore, Target: fmt.Sprint("target-", l.n), Result: ResultOK}); err != nil {
		l.t.Fatal(err)
	}
}

func (l *ledger) files() (names []string) {
	files, _ := filepath.Glob(filepath.Join(l.state, AuditDir, "audit-*.jsonl"))
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	return names
}

func (l *ledger) records() (out []Record) {
	l.t.Helper()
	for _, f := range l.files() {
		b, err := os.ReadFile(filepath.Join(l.state, AuditDir, f))
		if err != nil {
			l.t.Fatal(err)
		}
		for line := range bytes.Lines(b) {
			var r Record
			if err := json.Unmarshal(line, &r); err != nil {
				l.t.Fatal(err)
			}
			out = append(out, r)
		}
	}
	return out
}

func (l *ledger) verified(want int) {
	l.t.Helper()
	if v := VerifyAudit(l.state); !v.Verified || v.Records != want {
		l.t.Errorf("%+v, want %d records", v, want)
	}
}

// Requirements: 002/FR-025, 008/FR-013
func TestAuditFilesByMonthAndSize(t *testing.T) {
	l := newLedger(t)
	l.add(january)
	l.add(january.AddDate(0, 0, 21).Add(11 * time.Hour)) // the last hour of January
	l.add(january.AddDate(0, 1, 0))
	if got := strings.Join(l.files(), " "); got != "audit-0001.jsonl audit-0002.jsonl" {
		t.Errorf("by month: %s", got)
	}
	l.open() // it goes on where it was
	l.add(january.AddDate(0, 1, 1))
	if n := len(l.files()); n != 2 {
		t.Errorf("%d files after opening it again", n)
	}
	for range 30 {
		l.add(january.AddDate(0, 1, 2))
	}
	for _, f := range l.files() {
		st, err := os.Stat(filepath.Join(l.state, AuditDir, f))
		if err != nil || st.Size() > 1000 || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, st, err)
		}
	}
	if len(l.files()) < 5 || len(l.deleted) != 0 {
		t.Errorf("%v, deleted %+v", l.files(), l.deleted)
	}
	l.verified(34)
}

// Requirements: 008/FR-013
func TestAuditRecordsExpire(t *testing.T) {
	l := newLedger(t)
	for m := range 12 {
		l.add(january.AddDate(0, m, 0))
		l.add(january.AddDate(0, m, 1))
	}
	l.keep = 92 * 24 * time.Hour
	l.add(january.AddDate(0, 12, 0)) // October to December stay
	if len(l.deleted) != 1 {
		t.Fatalf("%+v", l.deleted)
	}
	d := l.deleted[0]
	if d.Reason != ExpiredByAge || d.Records != 18 || !d.From.Equal(january) || !d.To.Equal(january.AddDate(0, 8, 1)) {
		t.Errorf("%+v", d)
	}
	got := l.records()
	if len(got) != 8 || got[0].Prev != d.Last || got[6].Action != ActionAuditExpired || got[6].Target != "2026-01-10/2026-09-11" || got[6].Expired == nil || *got[6].Expired != d || got[7].Action != ActionStorageRestore {
		t.Errorf("%+v", got)
	}
	l.verified(8)
	// Another one, after which the record of the first is gone too.
	l.keep = 30 * 24 * time.Hour
	if err := l.Clean(january.AddDate(1, 5, 0)); err != nil {
		t.Fatal(err)
	}
	if len(l.deleted) != 2 || len(l.files()) != 2 {
		t.Errorf("%v %+v", l.files(), l.deleted)
	}
	l.verified(3) // the last file of before stays: it was the one in use
	if err := l.Clean(january.AddDate(1, 5, 0)); err != nil || len(l.deleted) != 3 {
		t.Errorf("%v %+v", err, l.deleted)
	}
	l.verified(2)

	// By size, with another process that wrote meanwhile and deletes nothing.
	l = newLedger(t)
	other, err := OpenAudit(l.state)
	if err != nil {
		t.Fatal(err)
	}
	other.MaxFileBytes = 1000
	l.bytes = 5000
	for i := range 200 {
		at := january.Add(time.Duration(i) * time.Minute)
		if i%3 == 0 {
			if err := other.Write(Record{At: at, Action: ActionStorageRehydrate, Target: "other", Result: ResultOK}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		l.add(at)
	}
	total := int64(0)
	for _, f := range l.files() {
		st, err := os.Stat(filepath.Join(l.state, AuditDir, f))
		if err != nil {
			t.Fatal(err)
		}
		total += st.Size()
	}
	if total > 5500 || total < 3000 || len(l.deleted) < 5 || l.deleted[0].Reason != ExpiredBySize {
		t.Errorf("%d bytes after %d times", total, len(l.deleted))
	}
	kept, gone := len(l.records()), 0
	for _, d := range l.deleted {
		gone += d.Records
	}
	if kept+gone != 200+len(l.deleted) {
		t.Errorf("%d kept and %d deleted of %d", kept, gone, 200+len(l.deleted))
	}
	l.verified(kept)
}

// What was not deleted by Aztarn shows.
//
// Requirements: 002/FR-025, 008/FR-013
func TestAlteredAuditRecords(t *testing.T) {
	made := func(t *testing.T) *ledger {
		l := newLedger(t)
		for i := range 24 {
			l.add(january.AddDate(0, i/2, i%2))
		}
		l.keep = 200 * 24 * time.Hour
		l.add(january.AddDate(0, 11, 2))
		if len(l.deleted) != 1 || len(l.files()) < 5 {
			t.Fatalf("%v %+v", l.files(), l.deleted)
		}
		l.verified(len(l.records()))
		return l
	}
	for name, alter := range map[string]func(l *ledger, name func(i int) string){
		"one byte": func(l *ledger, name func(int) string) {
			b, _ := os.ReadFile(name(1))
			_ = os.WriteFile(name(1), bytes.Replace(b, []byte(`"root"`), []byte(`"rooT"`), 1), 0o600)
		},
		"a line removed": func(l *ledger, name func(int) string) {
			b, _ := os.ReadFile(name(1))
			_, rest, _ := bytes.Cut(b, []byte("\n"))
			_ = os.WriteFile(name(1), rest, 0o600)
		},
		"a line added": func(l *ledger, name func(int) string) {
			b, _ := os.ReadFile(name(1))
			line, _, _ := bytes.Cut(b, []byte("\n"))
			_ = os.WriteFile(name(1), append(append(line, '\n'), b...), 0o600)
		},
		"moved": func(l *ledger, name func(int) string) {
			b, _ := os.ReadFile(name(1))
			lines := bytes.SplitAfter(b, []byte("\n"))
			_ = os.WriteFile(name(1), append(bytes.Clone(lines[1]), lines[0]...), 0o600)
		},
		"a file":          func(l *ledger, name func(int) string) { _ = os.Remove(name(1)) },
		"the oldest file": func(l *ledger, name func(int) string) { _ = os.Remove(name(0)) },
		"the first record": func(l *ledger, name func(int) string) {
			b, _ := os.ReadFile(name(0))
			_, rest, _ := bytes.Cut(b, []byte("\n"))
			_ = os.WriteFile(name(0), rest, 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := made(t)
			files := l.files()
			alter(l, func(i int) string { return filepath.Join(l.state, AuditDir, files[i]) })
			v := VerifyAudit(l.state)
			if v.Verified || !strings.Contains(v.Error, "audit-") {
				t.Errorf("not found: %+v", v)
			}
		})
	}
}

// A line that a power failure cut is not a record, and the next one does not
// continue it.
//
// Requirements: 008/FR-013
func TestAuditAfterACutLine(t *testing.T) {
	l := newLedger(t)
	l.add(january)
	path := filepath.Join(l.state, AuditDir, "audit-0001.jsonl")
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(b, []byte(`{"at":"2026-01`)...), 0o600); err != nil {
		t.Fatal(err)
	}
	l.open()
	l.add(january.Add(time.Minute))
	l.add(january.Add(2 * time.Minute))
	if n := len(l.files()); n != 2 {
		t.Errorf("%d files", n)
	}
	l.verified(3)
}

// The newest record has no other that holds its hash. A change of it, or a
// file cut at its end, is found all the same, also with the collector
// stopped, and no later record hides it.
//
// Requirements: 008/FR-013
func TestNewestRecordAltered(t *testing.T) {
	path := func(l *ledger) string {
		names := l.files()
		return filepath.Join(l.state, AuditDir, names[len(names)-1])
	}
	for name, alter := range map[string]func(l *ledger) error{
		"edited": func(l *ledger) error {
			b, err := os.ReadFile(path(l))
			i := bytes.LastIndex(b, []byte("target-"))
			b[i] = 'T'
			return errors.Join(err, os.WriteFile(path(l), b, 0o600))
		},
		"removed": func(l *ledger) error {
			b, err := os.ReadFile(path(l))
			b = b[:len(b)-1]
			return errors.Join(err, os.WriteFile(path(l), b[:bytes.LastIndexByte(b, '\n')+1], 0o600))
		},
		"the file removed": func(l *ledger) error { return os.Remove(path(l)) },
		"every file removed": func(l *ledger) (err error) {
			for _, f := range l.files() {
				err = errors.Join(err, os.Remove(filepath.Join(l.state, AuditDir, f)))
			}
			return err
		},
	} {
		for _, stopped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, stopped %t", name, stopped), func(t *testing.T) {
				l := newLedger(t)
				for i := range 6 {
					l.add(january.Add(time.Duration(i) * time.Minute))
				}
				if v := VerifyAudit(l.state); !v.Verified || v.Records != 6 || v.Files < 2 {
					t.Fatalf("%+v", v)
				}
				if err := alter(l); err != nil {
					t.Fatal(err)
				}
				if v := VerifyAudit(l.state); v.Verified || v.Error == "" {
					t.Errorf("not found: %+v", v)
				}
				if stopped {
					l.open()
				}
				l.add(january.Add(time.Hour))
				l.add(january.Add(2 * time.Hour))
				if v := VerifyAudit(l.state); v.Verified || v.Error == "" {
					t.Errorf("hidden by the next record: %+v", v)
				}
			})
		}
	}
}

// Requirements: 008/FR-013, 008/FR-024
func TestEndOfTheChain(t *testing.T) {
	l := newLedger(t)
	end := filepath.Join(l.state, AuditDir, chain.EndFile)
	l.add(january)
	first, err := os.ReadFile(end)
	if err != nil {
		t.Fatal(err)
	}
	l.add(january.Add(time.Minute))

	// After a power failure it can be that of an earlier record.
	if err := os.WriteFile(end, first, 0o600); err != nil {
		t.Fatal(err)
	}
	l.open()
	l.add(january.Add(2 * time.Minute))
	if v := VerifyAudit(l.state); !v.Verified || v.Records != 3 {
		t.Errorf("%+v", v)
	}

	// A version before 008 left none: the first start writes it.
	if err := os.Remove(end); err != nil {
		t.Fatal(err)
	}
	if v := VerifyAudit(l.state); !v.Verified {
		t.Errorf("%+v", v)
	}
	l.open()
	if _, ok := chain.End(filepath.Join(l.state, AuditDir)); !ok {
		t.Error("no end after the start")
	}
}
