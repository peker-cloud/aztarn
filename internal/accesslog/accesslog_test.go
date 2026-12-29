// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accesslog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var t0 = time.Date(2026, 12, 23, 23, 0, 0, 0, time.UTC)

type env struct {
	*Log
	t      *testing.T
	dir    string
	clk    *clock.Fake
	reg    *metrics.Registry
	max    int64
	events []observe.Event
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, dir: t.TempDir(), clk: clock.NewFake(t0), reg: metrics.New(), max: 256 << 20}
	e.reopen()
	t.Cleanup(func() { _ = e.close() })
	return e
}

func (e *env) reopen() {
	e.t.Helper()
	if e.Log != nil {
		_ = e.close()
	}
	var err error
	e.Log, err = Open(Options{
		StateDir: e.dir, Retention: func() time.Duration { return 90 * 24 * time.Hour }, MaxBytes: func() int64 { return e.max },
		Clock: e.clk, Metrics: e.reg, Event: func(v observe.Event) { e.events = append(e.events, v) },
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) ok(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) names() (out []string) {
	e.t.Helper()
	files, err := list(filepath.Join(e.dir, Dir))
	e.ok(err)
	for _, f := range files {
		out = append(out, f.name)
	}
	return out
}

func (e *env) records() (out []Record) {
	e.t.Helper()
	for _, name := range e.names() {
		b, err := os.ReadFile(filepath.Join(e.dir, Dir, name))
		e.ok(err)
		for line := range strings.Lines(string(b)) {
			var r Record
			e.ok(json.Unmarshal([]byte(line), &r))
			out = append(out, r)
		}
	}
	return out
}

func (e *env) verified(records int) {
	e.t.Helper()
	if v := Verify(e.dir); !v.Verified || v.Records != records {
		e.t.Errorf("%+v, want %d records", v, records)
	}
}

func (e *env) counted(result string) uint64 {
	return e.reg.Counter("collector_access_log_records_total", result).Value()
}

func search(n int) Record {
	who := WhoIs(&access.Identity{Kind: access.KindToken, ID: "00112233445566aa", Name: "dashboard"})
	from := t0.Add(-time.Hour)
	return Record{
		ID: fmt.Sprint("r", n), Who: who, From: "192.0.2.10", Action: Search, Result: OK, Calls: new(0),
		Object: &Object{Query: new(""), From: &from, To: new(t0)},
	}
}

// Requirements: 004/FR-030
func TestRecordFields(t *testing.T) {
	e := newEnv(t)
	e.ok(e.Write(search(1)))
	e.ok(e.Write(Record{ID: "r2", Action: CallReadRaw, Object: &Object{Call: "0c7f"}, Result: Failed, Code: "AZ-1325"}))
	b, err := os.ReadFile(filepath.Join(e.dir, Dir, "access-2026-12-23-0001.jsonl")) // while it is open
	e.ok(err)
	lines := strings.Split(string(b), "\n")
	want := []string{
		`{"at":"2026-12-23T23:00:00Z","id":"r1","who":{"kind":"token","id":"00112233445566aa","name":"dashboard"},"from":"192.0.2.10","action":"search",` +
			`"object":{"query":"","from":"2026-12-23T22:00:00Z","to":"2026-12-23T23:00:00Z"},"result":"ok","calls":0,"prev_sha256":"` + strings.Repeat("0", 64) + `"}`,
		`{"at":"2026-12-23T23:00:00Z","id":"r2","action":"call.read_raw","object":{"call":"0c7f"},"result":"error","code":"AZ-1325","prev_sha256":"`,
	}
	if len(lines) != 3 || lines[0] != want[0] || !strings.HasPrefix(lines[1], want[1]) || lines[2] != "" {
		t.Errorf("%s", b)
	}
	e.verified(2)
	if n := e.counted("written"); n != 2 {
		t.Errorf("%d counted", n)
	}
}

// Requirements: 004/FR-030
func TestFilesAndChain(t *testing.T) {
	e := newEnv(t)
	big := search(0)
	big.Object.Query = new(strings.Repeat("x", 900_000))
	for range 20 { // over 16 MiB
		e.ok(e.Write(big))
	}
	e.clk.Advance(time.Hour) // midnight
	e.ok(e.Write(search(1)))
	e.clk.AdvanceTo(t0.Add(26 * time.Hour))
	e.ok(e.Write(search(2)))
	e.reopen() // a new file, and the same chain
	e.ok(e.Write(search(3)))
	want := []string{"access-2026-12-23-0001.jsonl", "access-2026-12-23-0002.jsonl", "access-2026-12-24-0001.jsonl", "access-2026-12-25-0001.jsonl", "access-2026-12-25-0002.jsonl"}
	if got := e.names(); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	e.verified(23)
	for _, name := range want[:2] {
		if st, err := os.Stat(filepath.Join(e.dir, Dir, name)); err != nil || st.Size() > FileMax {
			t.Errorf("%s: %v %v", name, st.Size(), err)
		}
	}
	// A clock that goes back does not break the order of the files.
	back := clock.NewFake(t0.Add(-48 * time.Hour))
	e.o.Clock = back
	e.ok(e.Write(search(4)))
	if got := e.names(); !slices.Equal(got, want) {
		t.Errorf("after the clock went back: %v", got)
	}
	e.verified(24)

	last := filepath.Join(e.dir, Dir, want[4])
	good, err := os.ReadFile(last)
	e.ok(err)
	// A line that was cut is no record, and the next file goes on.
	e.ok(os.WriteFile(last, append(slices.Clone(good), `{"at":"2026`...), 0o600))
	e.reopen()
	e.o.Clock = clock.NewFake(t0.Add(27 * time.Hour))
	e.ok(e.Write(search(5)))
	e.verified(25)
	// An edited or removed one shows.
	e.ok(os.WriteFile(last, []byte(strings.Replace(string(good), "r3", "r9", 1)), 0o600))
	if v := Verify(e.dir); v.Verified || !strings.Contains(v.Error, want[4]+":2") {
		t.Errorf("edited: %+v", v)
	}
	e.ok(os.Remove(filepath.Join(e.dir, Dir, want[2])))
	if v := Verify(e.dir); v.Verified || !strings.Contains(v.Error, want[3]+":1") {
		t.Errorf("a file is missing: %+v", v)
	}
	if v := Verify(t.TempDir()); !v.Verified {
		t.Errorf("without records: %+v", v)
	}
}

// Requirements: 004/FR-030
func TestRetentionAndSize(t *testing.T) {
	e := newEnv(t)
	record := func(day int) {
		t.Helper()
		e.clk.AdvanceTo(t0.Add(time.Duration(day) * 24 * time.Hour))
		r := search(day)
		r.Object.Query = new(strings.Repeat("x", 1000))
		e.ok(e.Write(r))
	}
	for day := range 5 {
		record(day)
	}
	e.clk.AdvanceTo(t0.Add(92 * 24 * time.Hour)) // more than 90 days after the second day ended
	e.clean()
	if got := e.names(); len(got) != 4 || got[0] != "access-2026-12-25-0001.jsonl" || len(e.events) != 0 {
		t.Errorf("%v, events %+v", got, e.events)
	}
	// A record says which period is gone, and where the chain begins.
	b, err := os.ReadFile(filepath.Join(e.dir, Dir, e.names()[3]))
	e.ok(err)
	if text := string(b); !strings.Contains(text, `"action":"records.expired","object":{"from":"2026-12-23T00:00:00Z","to":"2026-12-25T00:00:00Z","reason":"retention","last_sha256":"`) {
		t.Error(text)
	}
	if n := e.reg.Counter("collector_access_log_deleted_total", "retention").Value(); n != 2 {
		t.Errorf("%d deleted for their age", n)
	}
	e.verified(4) // the chain begins later

	record(93)
	e.max = e.total + 700 // full: the next record takes the place of the oldest
	record(94)
	if got := e.names(); len(got) != 5 || got[0] != "access-2026-12-26-0001.jsonl" {
		t.Errorf("%v", got)
	}
	if len(e.events) != 1 || e.events[0].Type != observe.EventAccessLogDeleted || e.events[0].Subject != "2026-12-25/2026-12-26" || e.events[0].Threshold != float64(e.max) {
		t.Errorf("%+v", e.events)
	}
	if n := e.reg.Counter("collector_access_log_deleted_total", "size").Value(); n != 1 {
		t.Errorf("%d deleted for the size", n)
	}
	if v := e.reg.Gauge("collector_access_log_bytes").Value(); v != float64(e.total) || e.total > e.max {
		t.Errorf("%v bytes in the metric, %d written, limit %d", v, e.total, e.max)
	}
	e.max = 1 // the file in use is never deleted
	e.ok(e.Write(search(1)))
	if got := e.names(); len(got) != 1 {
		t.Errorf("%v", got)
	}
	e.verified(4) // one of the 94th day, and the two times that something was deleted

	// What Aztarn did not delete shows.
	e.max = 1 << 30
	record(95)
	record(96)
	e.verified(6)
	e.ok(os.Remove(filepath.Join(e.dir, Dir, e.names()[0])))
	if v := Verify(e.dir); v.Verified || !strings.Contains(v.Error, "the records before it were removed") {
		t.Errorf("the oldest file is missing: %+v", v)
	}
}

// A version before 008 deleted files without saying it.
//
// Requirements: 004/FR-030, 008/FR-013
func TestRecordsOfAnEarlierVersion(t *testing.T) {
	e := newEnv(t)
	for day := range 3 {
		e.clk.AdvanceTo(t0.Add(time.Duration(day) * 24 * time.Hour))
		e.ok(e.Write(search(day)))
	}
	e.ok(os.Remove(filepath.Join(e.dir, Dir, e.names()[0])))
	for range 2 { // said once
		l, err := Open(e.o)
		e.ok(err)
		e.verified(3)
		e.ok(l.close())
	}
}

// broken is a file on a disk without space.
type broken struct {
	output
	left     int
	truncate error
	sync     error
}

func (b *broken) Write(p []byte) (int, error) {
	if len(p) <= b.left {
		b.left -= len(p)
		return b.output.Write(p)
	}
	n, _ := b.output.Write(p[:b.left])
	b.left = 0
	return n, errors.New("no space")
}

func (b *broken) Truncate(n int64) error {
	if b.truncate != nil {
		return b.truncate
	}
	return b.output.Truncate(n)
}

func (b *broken) Sync() error { return errors.Join(b.sync, b.output.Sync()) }

// Requirements: 004/FR-030
func TestFullDiskRefuses(t *testing.T) {
	for name, truncate := range map[string]error{"repaired": nil, "not repaired": errors.New("input/output")} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			audit, err := admin.OpenAudit(e.dir)
			e.ok(err)
			e.ok(audit.Write(admin.Record{Action: admin.ActionAgentRevoke, Result: admin.ResultOK}))
			create := e.create
			e.create = func(path string) (output, error) {
				f, err := create(path)
				return &broken{output: f, left: 500, truncate: truncate}, err
			}
			e.ok(e.Write(search(1)))
			if err := e.Write(search(2)); !errcode.Is(err, errcode.AccessLogUnwritable) {
				t.Fatalf("%v", err)
			}
			e.verified(1)
			// Neither a file that cannot be created.
			e.create = func(string) (output, error) { return nil, errors.New("no space") }
			e.clk.Advance(24 * time.Hour)
			if err := e.Write(search(3)); !errcode.Is(err, errcode.AccessLogUnwritable) {
				t.Errorf("%v", err)
			}
			if n := e.counted("failed"); n != 2 {
				t.Errorf("%d failed", n)
			}
			e.create = create
			e.ok(e.Write(search(4)))
			e.verified(2)
			if v := admin.VerifyAudit(e.dir); !v.Verified || v.Records != 1 {
				t.Errorf("the audit: %+v", v)
			}
			e.ok(audit.Write(admin.Record{Action: admin.ActionAgentRevoke, Result: admin.ResultOK}))
		})
	}
}

// Requirements: 004/FR-030
func TestFailuresAreSummarized(t *testing.T) {
	e := newEnv(t)
	denied := Record{ID: "r", Code: "AZ-1320"}
	a, b := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("::ffff:192.0.2.11")
	for i := range 100 {
		e.ok(e.Failure(a, denied))
		if i < 2 {
			e.ok(e.Failure(b, denied))
		}
		e.clk.Advance(100 * time.Millisecond)
	}
	e.summarizeDue(false)
	if got := e.records(); len(got) != 2 || got[0].From != "192.0.2.10" || got[1].From != "192.0.2.11" || got[0].Count != 0 || got[0].Action != AccessDenied || got[0].Result != Refused || got[0].Who != nil {
		t.Fatalf("within the minute: %+v", got)
	}
	e.clk.AdvanceTo(t0.Add(time.Minute))
	e.summarizeDue(false)
	got := e.records()[2:]
	if len(got) != 2 || got[0].Count != 99 || got[0].Code != "AZ-1320" || !got[0].At.Equal(t0.Add(100*time.Millisecond)) || !got[0].Until.Equal(t0.Add(9900*time.Millisecond)) || got[1].Count != 1 {
		t.Fatalf("after it: %+v", got)
	}
	if len(e.failed) != 0 || e.counted("summarized") != 2 {
		t.Errorf("%d are kept, %d summarized", len(e.failed), e.counted("summarized"))
	}
	e.ok(e.Failure(a, denied)) // the next minute begins with a record again
	e.clk.Advance(2 * time.Minute)
	e.ok(e.Failure(a, denied))
	if n := len(e.records()); n != 6 {
		t.Errorf("%d records", n)
	}

	// One host has many addresses of IPv6.
	for i := range 50 {
		e.ok(e.Failure(netip.MustParseAddr(fmt.Sprintf("2001:db8::%x", i+1)), denied))
	}
	if n := len(e.records()); n != 7 {
		t.Errorf("%d records after a block of addresses", n)
	}
	e.verified(7)
}

// Requirements: 004/FR-030
func TestFailuresOfManyAddresses(t *testing.T) {
	e := newEnv(t)
	addr := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{198, 18, byte(i >> 8), byte(i)}) }
	for i := range MaxAddresses + 500 {
		e.ok(e.Failure(addr(i), Record{}))
	}
	if len(e.failed) != MaxAddresses+1 {
		t.Errorf("%d addresses are kept", len(e.failed))
	}
	e.summarizeDue(true)
	got := e.records()
	if last := got[len(got)-1]; len(got) != MaxAddresses+2 || last.Count != 499 || last.From != "" {
		t.Errorf("%d records, the last one %+v", len(got), last)
	}
	e.verified(MaxAddresses + 2)
}

// Requirements: 004/FR-030
func TestRun(t *testing.T) {
	e := newEnv(t)
	synced := make(chan struct{}, 100)
	create := e.create
	fail := errors.New("input/output")
	e.create = func(path string) (output, error) {
		f, err := create(path)
		b := &broken{output: f, left: 1 << 20, sync: fail}
		fail = nil // only the first file
		return &watched{b, synced}, err
	}
	e.ok(e.Write(search(1)))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.Run(ctx) }()
	for e.clk.Pending() < 2 {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep the goroutine of Run starts its tickers
	}
	e.clk.Advance(time.Second)
	<-synced
	for e.counted("failed") == 0 {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep the goroutine of Run counts the failure
	}
	var wg sync.WaitGroup
	for i := range 20 { // while Run forces them to the disk
		wg.Go(func() {
			if err := e.Write(search(i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	e.ok(e.Failure(netip.MustParseAddr("192.0.2.10"), Record{}))
	e.ok(e.Failure(netip.MustParseAddr("192.0.2.10"), Record{}))
	e.clk.Advance(time.Second)
	<-synced
	cancel()
	<-done
	if e.f != nil {
		t.Error("the file is open after the end")
	}
	if got := e.names(); len(got) != 2 { // the first one could not be forced to the disk
		t.Errorf("%v", got)
	}
	e.verified(23) // with the failure that was only counted
}

type watched struct {
	*broken
	synced chan struct{}
}

func (w *watched) Sync() error {
	err := w.broken.Sync()
	select {
	case w.synced <- struct{}{}:
	default:
	}
	return err
}

// Requirements: 008/FR-012
func TestRecordOfAPerson(t *testing.T) {
	e := newEnv(t)
	who := &access.Identity{Kind: access.KindUser, ID: "0011223344556677", Name: "ann"}
	e.ok(e.Write(Record{Action: SessionBegin, Who: WhoIs(who), From: "192.0.2.1", Client: "Browser/1.0", Result: OK, Object: &Object{Session: "normal", Method: "oidc", Provider: "company", Groups: []string{"support"}, Roles: []string{"viewer"}}}))
	e.ok(e.Failure(netip.MustParseAddr("192.0.2.1"), Record{Client: "Browser/1.0", Object: &Object{Method: "password"}, Code: "AZ-1701"}))
	b, err := os.ReadFile(filepath.Join(e.dir, Dir, e.names()[0]))
	e.ok(err)
	lines := strings.Split(string(b), "\n")
	if want := `"who":{"kind":"user","id":"0011223344556677","name":"ann"},"from":"192.0.2.1","client":"Browser/1.0","action":"session.begin","object":{"method":"oidc","session":"normal","provider":"company","groups":["support"],"roles":["viewer"]}`; !strings.Contains(lines[0], want) {
		t.Errorf("%s\nwant\n%s", lines[0], want)
	}
	if want := `"from":"192.0.2.1","client":"Browser/1.0","action":"access.denied","object":{"method":"password"},"result":"refused","code":"AZ-1701"`; !strings.Contains(lines[1], want) || strings.Contains(lines[1], "who") {
		t.Errorf("%s\nwant\n%s", lines[1], want)
	}
	if v := Verify(e.dir); !v.Verified || v.Records != 2 {
		t.Errorf("%+v", v)
	}
}

// The newest record is covered once it is on the disk, also while the
// collector is stopped, and no later record hides a change of it.
//
// Requirements: 008/FR-013
func TestNewestRecordAltered(t *testing.T) {
	for name, alter := range map[string]func(b []byte) []byte{
		"edited": func(b []byte) []byte { b[bytes.LastIndex(b, []byte(`"at"`))+8] ^= 1; return b },
		"removed": func(b []byte) []byte {
			b = b[:len(b)-1]
			return b[:bytes.LastIndexByte(b, '\n')+1]
		},
		"all removed": func([]byte) []byte { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			for i := range 3 {
				e.ok(e.Write(search(i)))
			}
			if v := Verify(e.dir); !v.Verified || v.Records != 3 {
				t.Fatalf("before it is on the disk: %+v", v)
			}
			e.ok(e.close())
			if v := Verify(e.dir); !v.Verified {
				t.Fatalf("%+v", v)
			}
			path := filepath.Join(e.dir, Dir, e.names()[0])
			b, err := os.ReadFile(path)
			e.ok(err)
			e.ok(os.WriteFile(path, alter(b), 0o600))
			if v := Verify(e.dir); v.Verified || v.Error == "" {
				t.Errorf("not found: %+v", v)
			}
			e.reopen()
			e.ok(e.Write(search(7)))
			e.ok(e.close())
			if v := Verify(e.dir); v.Verified || v.Error == "" {
				t.Errorf("hidden by the next record: %+v", v)
			}
		})
	}
}
