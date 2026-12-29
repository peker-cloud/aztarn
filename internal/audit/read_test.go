// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var t0 = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// book is a state directory with both records.
type book struct {
	t      *testing.T
	dir    string
	clk    *clock.Fake
	admin  *admin.FileSink
	access *accesslog.Log
	events []observe.Event
	all    []Entry // that were written, the oldest first
}

func newBook(t *testing.T) *book {
	t.Helper()
	b := &book{t: t, dir: t.TempDir(), clk: clock.NewFake(t0)}
	var err error
	b.admin, err = admin.OpenAudit(b.dir)
	b.ok(err)
	b.admin.MaxFileBytes = 4000
	b.access, err = accesslog.Open(accesslog.Options{
		StateDir: b.dir, Retention: func() time.Duration { return 90 * 24 * time.Hour }, MaxBytes: func() int64 { return 1 << 30 },
		Clock: b.clk, Metrics: metrics.New(), Event: b.event,
	})
	b.ok(err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.access.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return b
}

func (b *book) event(e observe.Event) { b.events = append(b.events, e) }

func (b *book) ok(err error) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
}

func person(name string) state.Actor {
	return state.Actor{Kind: state.ActorUser, ID: "id-of-" + name, User: name, From: "192.0.2.10", Client: "a browser"}
}

func (b *book) did(who state.Actor, action, target, result string, changes ...string) {
	b.t.Helper()
	b.ok(b.admin.Write(admin.Record{At: b.clk.Now().UTC(), Actor: who, Action: action, Target: target, Result: result, Changes: changes}))
	b.all = append(b.all, Entry{At: b.clk.Now().UTC(), Record: Administrative, Action: action})
}

func (b *book) opened(name, call string) {
	b.t.Helper()
	b.ok(b.access.Write(accesslog.Record{
		Who: &accesslog.Who{Kind: access.KindUser, ID: "id-of-" + name, Name: name}, From: "198.51.100.7", Action: accesslog.CallReadRaw,
		Object: &accesslog.Object{Call: call}, Result: accesslog.OK,
	}))
	b.all = append(b.all, Entry{At: b.clk.Now().UTC(), Record: Access, Action: string(accesslog.CallReadRaw)})
}

// fill writes both records during days, each some minutes apart.
func (b *book) fill(days int) {
	for i := range days * 24 {
		b.clk.Advance(time.Hour)
		if i%2 == 0 {
			b.did(person("maria"), admin.ActionUserChange, "juan", admin.ResultOK, fmt.Sprintf("email: %d -> %d", i, i+1))
		} else {
			b.opened("juan", fmt.Sprint("call-", i))
		}
	}
}

func (b *book) reader() *Reader { return NewReader(b.dir, b.clk) }

func everything() *Filter { return &Filter{From: t0.AddDate(0, 0, -1), To: t0.AddDate(1, 0, 0)} }

// pages reads all of a filter.
func (b *book) pages(r *Reader, f *Filter, limit int) (out []Entry) {
	b.t.Helper()
	for cursor := ""; ; {
		p, err := r.Read(context.Background(), "me", f, cursor, limit)
		b.ok(err)
		out = append(out, p.Entries...)
		if len(p.Entries) > limit || p.Partial {
			b.t.Fatalf("%d of %d, partial %v", len(p.Entries), limit, p.Partial)
		}
		if p.Next == "" {
			return out
		}
		if len(p.Entries) != limit {
			b.t.Fatalf("a page of %d with a next one", len(p.Entries))
		}
		cursor = p.Next
	}
}

func (b *book) same(got []Entry, keep func(*Entry) bool) {
	b.t.Helper()
	want := []Entry{}
	for _, e := range slices.Backward(b.all) {
		if keep(&e) {
			want = append(want, e)
		}
	}
	if len(got) != len(want) {
		b.t.Fatalf("%d records, want %d", len(got), len(want))
	}
	for i := range got {
		if !got[i].At.Equal(want[i].At) || got[i].Record != want[i].Record || got[i].Action != want[i].Action {
			b.t.Fatalf("record %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Requirements: 008/FR-025
func TestReadBothRecords(t *testing.T) {
	b := newBook(t)
	b.fill(5)
	r := b.reader()
	all := func(*Entry) bool { return true }
	for _, limit := range []int{1, 7, 1000} {
		b.same(b.pages(r, everything(), limit), all)
	}
	from, to := t0.Add(26*time.Hour), t0.Add(75*time.Hour)
	b.same(b.pages(r, &Filter{From: from, To: to}, 10), func(e *Entry) bool { return !e.At.Before(from) && e.At.Before(to) })
	for _, record := range []string{Administrative, Access} {
		f := everything()
		f.Record = record
		b.same(b.pages(r, f, 9), func(e *Entry) bool { return e.Record == record })
	}

	p, err := r.Read(context.Background(), "me", everything(), "", 2)
	b.ok(err)
	opened, did := p.Entries[0], p.Entries[1]
	if w := opened.Who; w == nil || w.Kind != "user" || w.Name != "juan" || w.ID != "id-of-juan" || opened.From != "198.51.100.7" || opened.Object["call"] != "call-119" || opened.Result != "ok" {
		t.Errorf("%+v", opened)
	}
	if w := did.Who; w == nil || w.Kind != "user" || w.Name != "maria" || did.Client != "a browser" || did.Object["target"] != "juan" || !slices.Equal(did.Changes, []string{"email: 118 -> 119"}) {
		t.Errorf("%+v", did)
	}
	// Without records.
	p, err = NewReader(t.TempDir(), b.clk).Read(context.Background(), "me", everything(), "", 10)
	if err != nil || len(p.Entries) != 0 || p.Next != "" || p.Partial {
		t.Errorf("%+v %v", p, err)
	}
}

// Requirements: 008/FR-025
func TestFiltersOfRecords(t *testing.T) {
	b := newBook(t)
	b.clk.Advance(time.Minute)
	b.did(person("maria"), admin.ActionUserCreate, "juan", admin.ResultOK)
	b.clk.Advance(time.Minute)
	b.did(state.Actor{User: "root", UID: 0}, admin.ActionStorageRestore, "backup", admin.ResultRefused)
	b.clk.Advance(time.Minute)
	b.did(state.Actor{Kind: state.ActorToken, ID: "tok1", User: "maria"}, admin.ActionUserDisable, "a \"quoted\" <name>", admin.ResultOK)
	b.clk.Advance(time.Minute)
	through := person("juan")
	through.Token = "tok2"
	b.did(through, admin.ActionUserChange, "ana", admin.ResultOK, "tenants: north -> south")
	b.clk.Advance(time.Minute)
	b.opened("juan", "0192-aaaa")
	b.clk.Advance(time.Minute)
	b.opened("ana", "0192-bbbb")
	r := b.reader()
	for name, x := range map[string]struct {
		change func(*Filter)
		want   []int // by the order in which they were written
	}{
		"user by name":           {func(f *Filter) { f.User = "maria" }, []int{0}}, // the token has the name too
		"user by ID":             {func(f *Filter) { f.User = "id-of-juan" }, []int{3, 4}},
		"process":                {func(f *Filter) { f.User = "root" }, []int{1}},
		"token by name":          {func(f *Filter) { f.Token = "maria" }, []int{2}},
		"token of a person":      {func(f *Filter) { f.Token = "tok2" }, []int{3}},
		"action":                 {func(f *Filter) { f.Action = "call.read_raw" }, []int{4, 5}},
		"only a whole action":    {func(f *Filter) { f.Action = "call" }, nil},
		"a family":               {func(f *Filter) { f.Action = "call.*" }, []int{4, 5}},
		"not any text":           {func(f *Filter) { f.Action = "ca*" }, nil},
		"object":                 {func(f *Filter) { f.Object = "0192-aaaa" }, []int{4}},
		"object with characters": {func(f *Filter) { f.Object = `"quoted" <n` }, []int{2}},
		"a change":               {func(f *Filter) { f.Object = "south" }, []int{3}},
		"not a name of a field":  {func(f *Filter) { f.Object = "target" }, nil},
		"address":                {func(f *Filter) { f.Address = "198.51.100.7" }, []int{4, 5}},
		"result":                 {func(f *Filter) { f.Result = "refused" }, []int{1}},
		"two":                    {func(f *Filter) { f.User, f.Address = "juan", "192.0.2.10" }, []int{3}},
		"pattern":                {func(f *Filter) { f.Object = "%" }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := everything()
			x.change(f)
			var got []int
			for _, e := range b.pages(r, f, 1) {
				got = append(got, slices.IndexFunc(b.all, func(w Entry) bool { return w.At.Equal(e.At) }))
			}
			slices.Sort(got)
			if !slices.Equal(got, x.want) {
				t.Errorf("%v, want %v", got, x.want)
			}
		})
	}
	for name, f := range map[string]*Filter{
		"no range": {}, "backwards": {From: t0.Add(time.Hour), To: t0}, "record": {From: t0, To: t0.Add(1), Record: "other"},
		"long": {From: t0, To: t0.Add(1), Object: strings.Repeat("x", 1025)},
	} {
		if _, err := r.Read(context.Background(), "me", f, "", 10); !errcode.Is(err, errcode.APIRequestInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A page goes on where the one before ended, whatever was written or deleted
// in between.
//
// Requirements: 008/FR-025
func TestCursorWhileTheFilesChange(t *testing.T) {
	b := newBook(t)
	b.fill(4)
	r := b.reader()
	first, err := r.Read(context.Background(), "me", everything(), "", 10)
	b.ok(err)
	written := len(b.all)
	b.fill(1)
	second, err := r.Read(context.Background(), "me", everything(), first.Next, 1000)
	b.ok(err)
	b.all = b.all[:written]
	b.same(append(first.Entries, second.Entries...), func(*Entry) bool { return true })

	// The file where it was, and those before it, are gone.
	files, err := filepath.Glob(filepath.Join(b.dir, accesslog.Dir, "access-2026-12-2[3-6]*.jsonl"))
	if err != nil || len(files) < 3 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		b.ok(os.Remove(f))
	}
	p, err := r.Read(context.Background(), "me", everything(), first.Next, 1000)
	b.ok(err)
	for _, e := range p.Entries {
		if e.Record == Access && e.At.Before(time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("%+v", e)
		}
	}
	if len(p.Entries) < 40 {
		t.Errorf("%d records", len(p.Entries))
	}
}

// slowClock ends the time of a search after some questions.
type slowClock struct {
	clock.Clock
	left int
}

func (c *slowClock) Now() time.Time {
	if c.left--; c.left < 0 {
		return c.Clock.Now().Add(time.Hour)
	}
	return c.Clock.Now()
}

// A search that takes long gives what it found, and goes on from there.
//
// Requirements: 008/FR-025
func TestPartialSearch(t *testing.T) {
	b := newBook(t)
	b.fill(60)
	f := everything()
	f.Object = "call-1" // needs to read all
	cursor, partial := "", 0
	var got []Entry
	for {
		r := NewReader(b.dir, &slowClock{b.clk, 2})
		p, err := r.Read(context.Background(), "me", f, cursor, 1000)
		b.ok(err)
		got = append(got, p.Entries...)
		if cursor = p.Next; cursor == "" {
			break
		}
		if !p.Partial {
			t.Fatal("neither partial nor full")
		}
		if partial++; partial > 100 {
			t.Fatal("it does not end")
		}
	}
	whole := b.pages(b.reader(), f, 1000)
	if partial < 2 || len(whole) < 200 || len(got) != len(whole) {
		t.Errorf("%d parts: %d records, want %d", partial, len(got), len(whole))
	}
	for i := range got {
		if !got[i].At.Equal(whole[i].At) {
			t.Fatalf("record %d", i)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.reader().Read(ctx, "me", f, "", 1000); !errors.Is(err, context.Canceled) {
		t.Errorf("after the client left: %v", err)
	}
}

// Requirements: 008/FR-025
func TestOneSearchForEach(t *testing.T) {
	b := newBook(t)
	r := b.reader()
	end, err := r.begin("maria")
	b.ok(err)
	if _, err := r.Read(context.Background(), "maria", everything(), "", 1); !errcode.Is(err, errcode.SearchBusy) {
		t.Errorf("%v", err)
	}
	if _, err := r.Read(context.Background(), "juan", everything(), "", 1); err != nil {
		t.Errorf("%v", err)
	}
	end()
	if _, err := r.Read(context.Background(), "maria", everything(), "", 1); err != nil {
		t.Errorf("%v", err)
	}
}

// Lines of the versions before 008, damaged ones and one that was cut.
//
// Requirements: 008/FR-025, 008/FR-021
func TestOldAndDamagedLines(t *testing.T) {
	dir := t.TempDir()
	for sub, text := range map[string]string{
		"audit/audit-0001.jsonl": `{"at":"2026-12-23T10:00:00Z","actor":{"uid":0,"user":"root"},"action":"token_create","target":"t1","result":"ok","prev_sha256":""}
not JSON
{"at":"2026-12-23T11:00:00Z","actor":{"uid":1000,"user":"ops","api_token":"0011"},"action":"definitions_change","target":"6","result":"ok","prev_sha256":""}

{"at":"not a time","action":"x"}
{"at":"2026-12-23T11:30:00Z"}
{"at":"2026-12-23T12:00:00Z","actor":{"uid":0,"user":"root"},"action":"token_revoke","target":"t1","result":"ok","prev_sha256":""}
{"at":"2026-12-23T12:30:00Z","actor":{"uid":0,"us`,
		"access/access-2026-12-23-0001.jsonl": `{"at":"2026-12-23T10:30:00Z","id":"r1","who":{"kind":"token","id":"0011","name":"dashboard"},"from":"192.0.2.10","action":"call.read_raw","object":{"call":"c1"},"result":"ok","prev_sha256":""}
{"at":"2026-12-23T10:31:00Z","id":"r2","who":null,"from":"192.0.2.11","action":"access.denied","result":"refused","code":"AZ-1320","count":7,"until":"2026-12-23T10:31:50Z","prev_sha256":""}
`,
	} {
		path := filepath.Join(dir, sub)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	p, err := NewReader(dir, clock.NewFake(t0)).Read(context.Background(), "me", everything(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, e := range p.Entries {
		who := "nobody"
		if e.Who != nil {
			who = e.Who.Kind + " " + cmp.Or(e.Who.Name, e.Who.ID)
		}
		got += fmt.Sprintln(e.At.Format("15:04"), who, e.Action, e.Count)
	}
	if want := "12:00 process root token_revoke 0\n11:00 token ops definitions_change 0\n10:31 nobody access.denied 7\n10:30 token dashboard call.read_raw 0\n10:00 process root token_create 0\n"; got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

// Lines are read from the last one, however long they are and wherever the
// blocks end.
//
// Requirements: 008/FR-025
func TestBackwards(t *testing.T) {
	var want []string
	for i := range 40 {
		want = append(want, strings.Repeat(string(rune('a'+i%26)), 1+i*i*400))
	}
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte(strings.Join(want, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	b := &backwards{f: f, start: st.Size()}
	for i, w := range slices.Backward(want) {
		line, err := b.last()
		if err != nil || string(line) != w {
			t.Fatalf("line %d: %d bytes %v, want %d", i, len(line), err, len(w))
		}
	}
	if _, err := b.last(); err == nil {
		t.Error("more lines than the file has")
	}
}

// Requirements: 008/FR-025
func FuzzCursor(f *testing.F) {
	f.Add("")
	f.Add(position{Administrative: &place{"audit-0001.jsonl", 10}}.text())
	f.Add(position{&place{"audit-0001.jsonl", 1 << 62}, &place{"../../etc/passwd", 1}}.text())
	dir := f.TempDir()
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "audit"), 0o700),
		os.WriteFile(filepath.Join(dir, "audit", "audit-0001.jsonl"), []byte(`{"at":"2026-12-23T10:00:00Z","actor":{"uid":0,"user":"root"},"action":"token_create","result":"ok"}`+"\n"), 0o600)); err != nil {
		f.Fatal(err)
	}
	r := NewReader(dir, clock.NewFake(t0))
	f.Fuzz(func(t *testing.T, s string) {
		p, err := parseCursor(s)
		if err != nil {
			if !errcode.Is(err, errcode.SearchCursorInvalid) {
				t.Fatal(err)
			}
			return
		}
		if p != nil {
			if again, err := parseCursor(p.text()); err != nil || again.text() != p.text() {
				t.Fatalf("%+v %v", again, err)
			}
		}
		page, err := r.Read(context.Background(), "me", everything(), s, 10)
		if err != nil || len(page.Entries) > 1 || page.Next != "" {
			t.Fatalf("%+v %v", page, err)
		}
	})
}

// Requirements: 008/FR-025
func TestExport(t *testing.T) {
	b := newBook(t)
	b.fill(2)
	b.clk.Advance(time.Minute)
	b.did(person("maria"), admin.ActionUserCreate, "=cmd|' /C calc'!A0", admin.ResultOK, "+1", "two, \"lines\"")
	r := b.reader()
	started := 0
	start := func() error { started++; return nil }

	var out bytes.Buffer
	b.ok(r.Export(context.Background(), "me", everything(), CSV, &out, start))
	rows, err := csv.NewReader(&out).ReadAll()
	b.ok(err)
	if len(rows) != len(b.all)+1 || !slices.Equal(rows[0], columns) || started != 1 {
		t.Fatalf("%d rows for %d records", len(rows), len(b.all))
	}
	if row := rows[1]; row[8] != "user.create" || row[4] != "maria" || row[10] != "'+1\ntwo, \"lines\"" || !strings.Contains(row[9], "=cmd|") || row[9][0] != '{' {
		t.Errorf("%q", row)
	}
	for _, row := range rows[1:] {
		for _, cell := range row {
			if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
				t.Errorf("a spreadsheet would run %q", cell)
			}
		}
	}

	out.Reset()
	b.ok(r.Export(context.Background(), "me", everything(), JSON, &out, start))
	var doc struct {
		Records  []JSONEntry `json:"records"`
		Complete bool        `json:"complete"`
	}
	b.ok(json.Unmarshal(out.Bytes(), &doc))
	if len(doc.Records) != len(b.all) || !doc.Complete || doc.Records[0].Object["target"] != "=cmd|' /C calc'!A0" || doc.Records[0].Who.Name != "maria" || doc.Records[0].Code != nil {
		t.Errorf("%d records, complete %v: %+v", len(doc.Records), doc.Complete, doc.Records[0])
	}

	// One that ends before says from when it has everything.
	big := newBook(t)
	big.fill(40)
	out.Reset()
	b.ok(NewReader(big.dir, &slowClock{big.clk, 4}).Export(context.Background(), "me", &Filter{From: t0, To: t0.AddDate(1, 0, 0), User: "maria"}, CSV, &out, start))
	rows, err = csv.NewReader(&out).ReadAll()
	b.ok(err)
	if last := rows[len(rows)-1]; len(rows) < 3 || last[11] != Incomplete || last[0] != rows[len(rows)-2][0] {
		t.Errorf("%d rows, last %q", len(rows), last)
	}

	// Refused before the first byte.
	out.Reset()
	no := errors.New("no")
	if err := r.Export(context.Background(), "me", everything(), JSON, &out, func() error { return no }); !errors.Is(err, no) || out.Len() != 0 {
		t.Errorf("%v, %d bytes", err, out.Len())
	}
	if err := r.Export(context.Background(), "me", everything(), "xlsx", &out, start); !errcode.Is(err, errcode.APIRequestInvalid) {
		t.Errorf("%v", err)
	}
}
