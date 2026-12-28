// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// ReadTimeout is the read time limit a factory configures.
const ReadTimeout = 500 * time.Millisecond

// Backend is one empty storage under test, migrated but without days.
type Backend struct {
	Writer     storage.Writer
	Reader     storage.Reader
	Background storage.Background
	Maintainer storage.Maintainer

	// FailAfter makes the next Write fail once it has sent n records; when
	// n is the size of the batch, it fails while it commits.
	FailAfter func(n int)
	// SlowReads makes every read take d inside the storage; 0 ends it.
	SlowReads func(d time.Duration)
	// AfterDays runs fn once in the next search, after it has chosen the
	// days to read and before it reads them.
	AfterDays func(fn func())
	// AfterDetailDays is AfterDays for the next Details.
	AfterDetailDays func(fn func())
	// Pause sets whether the free-space limit is reached.
	Pause func(bool)
}

// Factory returns a new backend that is closed when t ends.
type Factory func(t *testing.T) *Backend

// Two complete days in the past.
var (
	day1 = storage.DateOf(time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC))
	day2 = day1.Add(1)
)

// Run checks the rules of contracts/storage-interface.md of 003 and
// contracts/storage-reading.md of 004 on a backend.
func Run(t *testing.T, f Factory) {
	for _, r := range []struct {
		name string
		run  func(t *testing.T, s *suite)
	}{
		{"1_IdempotentBatches", idempotent},
		{"2_FailedWriteStoresNothing", atomic},
		{"3_ReadEqualsWritten", roundTrip},
		{"3_AggregatesIncludeCorrections", aggregates},
		{"3_LateAdditionsInAnyDay", additions},
		{"3_UnreadableDetail", unreadable},
		{"4_StableLists", lists},
		{"5_ExpiredDetail", expired},
		{"6_DropOneTypeOfOneDay", drop},
		{"7_ReadTimeLimit", timeout},
		{"8_DetailTooLarge", tooLarge},
		{"9_Paused", paused},
		{"InvalidRequests", invalid},
		{"Analysis_EveryValue", analysis},
		{"Analysis_Days", analysisDays},
		{"Findings_Acknowledgements", acknowledgements},
		{"Links_Pairs", links},
		{"Links_List", linkList},
		{"Quality_Rows", qualityRows},
		{"Quality_Week", qualityWeek},
		{"Search_1_7_EveryField", searchFields},
		{"Search_1_7_Expected", searchExpected},
		{"Search_1_7_Random", searchRandom},
		{"Search_1_Pages", searchPages},
		{"Search_2_OtherDays", searchOtherDays},
		{"Search_3_Limits", searchLimits},
		{"Search_5_Scope", searchScope},
		{"Search_5_HiddenCalls", searchHidden},
		{"Search_6_DroppedDay", searchDropped},
		{"Search_InvalidSteps", searchInvalid},
		{"Search_Sums", sums},
		{"Search_Transactions", transactions},
		{"Search_Details", details},
		{"Search_DetailsDroppedDay", detailsDropped},
		{"Search_DetailsOwnConnections", detailsConnections},
	} {
		t.Run(r.name, func(t *testing.T) {
			b := f(t)
			enc, err := calldetail.NewEncoder()
			if err != nil {
				t.Fatal(err)
			}
			s := &suite{Backend: b, t: t, enc: enc}
			s.ok(b.Maintainer.Prepare(t.Context(), day1, day2))
			r.run(t, s)
		})
	}
}

type suite struct {
	*Backend
	t   *testing.T
	enc *calldetail.Encoder
	// legs of the whole call of a call, for `group:`. One that is not here
	// has only itself.
	legs map[string][]string
}

func (s *suite) ok(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *suite) drop(typ storage.DayType, d storage.Date, reason storage.DropReason) {
	s.t.Helper()
	_, err := s.Maintainer.Drop(s.t.Context(), typ, d, reason)
	s.ok(err)
}

func (s *suite) write(recs ...writeq.Record) {
	s.t.Helper()
	s.ok(s.Writer.Write(s.t.Context(), recs))
}

func (s *suite) read(ref storage.CallRef) *storage.StoredCall {
	s.t.Helper()
	c, err := s.Reader.ReadCall(s.t.Context(), ref, access.Everything())
	s.ok(err)
	return c
}

// all lists every call of both days in pages of n.
func (s *suite) all(n int, between func()) []storage.CallRow {
	s.t.Helper()
	q := storage.CallRange{From: day1.Time(), To: day2.Add(1).Time(), Limit: n}
	var out []storage.CallRow
	for range 10_000 {
		p, err := s.Reader.ListCalls(s.t.Context(), q)
		s.ok(err)
		if len(p.Rows) > n {
			s.t.Fatalf("a page of %d rows, limit %d", len(p.Rows), n)
		}
		out = append(out, p.Rows...)
		if p.Next == nil {
			return out
		}
		if between != nil {
			between()
		}
		q.After = p.Next
	}
	s.t.Fatal("the list does not end")
	return nil
}

func (s *suite) values(typ storage.DayType, n int) map[string]uint64 {
	s.t.Helper()
	q := storage.AggregateRange{Type: typ, From: day1.Time(), To: day2.Add(1).Time(), Limit: n}
	out := map[string]uint64{}
	for range 10_000 {
		p, err := s.Reader.ReadAggregates(s.t.Context(), q)
		s.ok(err)
		for _, v := range p.Values {
			k := fmt.Sprintf("%s %s %s %s", v.Minute.UTC().Format("01-02T15:04"), v.Node, v.SourceAddr, v.Name)
			if _, dup := out[k]; dup {
				s.t.Errorf("%s is listed twice", k)
			}
			out[k] = v.Count
		}
		if p.Next == nil {
			return out
		}
		q.After = p.Next
	}
	s.t.Fatal("the list does not end")
	return nil
}

func id(kind string, n int) writeq.UUID {
	h := sha256.Sum256(fmt.Appendf(nil, "%s %d", kind, n))
	return writeq.UUID(h[:16])
}

func ptr[T any](v T) *T { return &v }

// rawSIP has bytes that are not text: they must come back unchanged.
const rawSIP = "INVITE sip:5550002@example.org SIP/2.0\r\nCall-ID: c@example.com\r\nX-Bytes: \x00\x01\xff\xfe \xc3\x28\r\n\r\n"

func (s *suite) detail(u writeq.UUID) *callv1.CallDetail {
	return &callv1.CallDetail{
		Schema: callv1.Schema_SCHEMA_V1, CallUuid: u[:],
		Hops: []*callv1.Hop{{Seq: 1, Observations: []*callv1.Observation{{NodeId: "edge-a", CaptureNs: 1_762_770_000_123_456_789, Raw: []byte(rawSIP)}}}},
	}
}

// call returns a record in which only what a row must have is known.
func (s *suite) call(n int, day storage.Date, start time.Time) *writeq.CallRecord {
	s.t.Helper()
	u := id("call", n)
	b, err := s.enc.Detail(s.detail(u))
	s.ok(err)
	return &writeq.CallRecord{
		UUID: u, Day: day, CallID: fmt.Sprintf("call-%d@example.com", n), CloseReason: "timeout",
		FirstAt: start, LastAt: start, Nodes: []string{"edge-a"}, Detail: b.Data, DetailDictID: b.DictID,
	}
}

// full returns a record with every field known.
func (s *suite) full(n int, day storage.Date, start time.Time) *writeq.CallRecord {
	r := s.call(n, day, start)
	r.Partial, r.CloseReason = true, "bye"
	r.LastAt = start.Add(61*time.Second + 7*time.Microsecond)
	r.AnswerAt = ptr(start.Add(1500*time.Millisecond + time.Microsecond))
	r.SetupMS, r.DurationMS, r.FinalStatus = ptr(int64(0)), ptr(int64(59500)), ptr(200) // a measured 0 is not absent
	r.Outcome, r.ReleasedBy, r.ReleaseStatus, r.Q850Cause = ptr("answered"), ptr(writeq.ReleasedByCallee), ptr(487), ptr(16)
	r.ReleaseReason = ptr("Q.850;cause=16;text=\"Llamada finalizada: señal \U0001F4DE\"")
	r.Caller, r.Callee, r.FromURI, r.ToURI = ptr("+1-555-0001"), ptr("5550002"), ptr("sip:+1-555-0001@example.com"), ptr("sip:5550002@example.org")
	r.CallerDigits, r.CallerRev, r.CalleeDigits, r.CalleeRev = ptr("15550001"), ptr("10005551"), ptr("5550002"), ptr("2000555")
	r.Src, r.Dst = ptr(netip.MustParseAddrPort("192.0.2.10:5060")), ptr(netip.MustParseAddrPort("[2001:db8::20]:65535"))
	r.Nodes = []string{"edge-a", "edge \"b\", {c}"}
	r.UserAgents, r.Codecs = []string{"Phone/1.0, (x)", "Gateway\\2"}, []string{"PCMA", "OPUS"}
	r.RTPFwd = &writeq.RTPTotals{Packets: 3000, Bytes: 480_000, Lost: 0, JitterUS: ptr(int64(1250))}
	r.RTPRev = &writeq.RTPTotals{Packets: 1 << 40, Bytes: 1 << 50, Lost: 12}
	r.Hops, r.Retransmissions, r.Flows = 7, 1, 2
	r.Overflow = map[string]uint64{"OPTIONS": 3, "other": 1}
	r.Corrections = []writeq.Correction{{Node: "edge-a", OffsetNS: -40_000_123, Source: "measured", Confidence: 0.75}}
	analyzed(r)
	return r
}

func (s *suite) addition(n int, day storage.Date, call writeq.UUID) (*writeq.LateAddition, *callv1.LateAddition) {
	s.t.Helper()
	u := id("addition", n)
	m := &callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: u[:], CallUuid: call[:], Hops: s.detail(call).Hops}
	b, err := s.enc.Late(m)
	s.ok(err)
	return &writeq.LateAddition{UUID: u, CallUUID: call, Day: day, Detail: b.Data, DetailDictID: b.DictID}, m
}

func aggregate(n int, kind, name string, minute time.Time, count uint64, correction bool) writeq.AggregateRow {
	u := id("aggregate", n)
	return writeq.AggregateRow{
		RowID: fmt.Sprintf("%x", u[:]), Minute: minute, Node: "edge-a", SourceAddr: "192.0.2.10",
		Kind: kind, Name: name, Count: count, Correction: correction,
	}
}

// text is the comparable form of a row: absent and empty differ, times
// have microseconds.
func text(r writeq.CallRecord) string {
	us := func(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }
	r.Detail, r.DetailDictID = nil, 0
	r.FirstAt, r.LastAt = us(r.FirstAt), us(r.LastAt)
	if r.AnswerAt != nil {
		r.AnswerAt = ptr(us(*r.AnswerAt))
	}
	b, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (s *suite) same(what string, got storage.CallRow, want *writeq.CallRecord) {
	s.t.Helper()
	if got.Detail != nil {
		s.t.Errorf("%s: the row holds the detail block", what)
	}
	if g, w := text(got), text(*want); g != w {
		s.t.Errorf("%s:\n%s\nwant\n%s", what, g, w)
	}
}

// mixed is a batch with every kind of record.
func (s *suite) mixed(n int) []writeq.Record {
	start := day1.Time().Add(10 * time.Hour)
	a, b := s.full(n, day1, start), s.call(n+1, day2, start.Add(24*time.Hour))
	late, _ := s.addition(n, day1, a.UUID)
	return []writeq.Record{
		a, b, late,
		&writeq.AggregateRows{Rows: []writeq.AggregateRow{
			aggregate(n, "outcome", "answered", start, 5, false), aggregate(n+1, "method", "OPTIONS", start, 9, false),
		}},
		&writeq.NonInviteTx{
			UUID: id("tx", n), Day: day1, StartAt: start, Node: "edge-a", Method: "OPTIONS", Messages: 1,
			Src: netip.MustParseAddrPort("192.0.2.10:5060"), Dst: netip.MustParseAddrPort("198.51.100.20:5060"), Detail: a.Detail, DetailDictID: a.DetailDictID,
		},
	}
}

// stored checks how many records of the batches from mixed(0..) are
// visible: all of them, each once, or none.
func (s *suite) stored(batches int) {
	s.t.Helper()
	if n := len(s.all(storage.MaxList, nil)); n != 2*batches {
		s.t.Errorf("%d calls stored, want %d", n, 2*batches)
	}
	var want uint64
	for i := range batches {
		c := s.read(storage.CallRef{UUID: id("call", 10*i), Day: day1})
		if c.State != storage.StateFound || len(c.Additions) != 1 {
			s.t.Errorf("call %d: %s with %d additions, want 1", i, c.State, len(c.Additions))
		}
		want += 5
	}
	sum := uint64(0)
	for _, n := range s.values(storage.TypeMinute, storage.MaxList) {
		sum += n
	}
	if sum != want {
		s.t.Errorf("the aggregates count %d, want %d", sum, want)
	}
}

func idempotent(t *testing.T, s *suite) {
	first, second := s.mixed(0), s.mixed(10)
	s.write(first...)
	s.write(first...)
	s.stored(1)
	s.write(append(slices.Clone(first), second...)...)
	s.stored(2)
	s.write(append(slices.Clone(second), second...)...) // the same record twice in a batch
	s.stored(2)
	s.write()
}

func atomic(t *testing.T, s *suite) {
	s.write(s.mixed(0)...)
	batch := s.mixed(10)
	for n := range len(batch) + 1 {
		s.FailAfter(n)
		if err := s.Writer.Write(t.Context(), batch); err == nil {
			t.Fatalf("failure after %d records: no error", n)
		}
		s.stored(1)
		if c := s.read(storage.CallRef{UUID: id("call", 10)}); c.State != storage.StateNotFound {
			t.Errorf("failure after %d records: call %s", n, c.State)
		}
	}
	s.write(batch...) // the queue tries again
	s.stored(2)
}

func roundTrip(t *testing.T, s *suite) {
	start := day1.Time().Add(23*time.Hour + 59*time.Minute + 59*time.Second + 123_456_789*time.Nanosecond)
	recs := []*writeq.CallRecord{s.full(1, day1, start), s.call(2, day1, start.Add(time.Microsecond))}
	// A redirected call: its times are not in its day.
	recs = append(recs, s.full(3, day2, time.Date(1999, 1, 1, 0, 0, 0, 1000, time.UTC)))
	for _, r := range recs {
		s.write(r)
	}
	for i, r := range recs {
		for _, ref := range []storage.CallRef{{UUID: r.UUID, Day: r.Day}, {UUID: r.UUID}} {
			c := s.read(ref)
			if c.State != storage.StateFound || c.Rehydrated || c.Archived || c.Version != "" || len(c.Additions) != 0 {
				t.Fatalf("call %d: %+v", i, c)
			}
			s.same(fmt.Sprintf("call %d", i), c.Row, r)
			if !proto.Equal(c.Detail, s.detail(r.UUID)) || !bytes.Equal(c.Detail.GetHops()[0].GetObservations()[0].GetRaw(), []byte(rawSIP)) {
				t.Errorf("call %d: detail changed: %v", i, c.Detail)
			}
		}
	}
	for i, r := range s.all(10, nil) {
		s.same(fmt.Sprintf("listed call %d", i), r, recs[i])
	}
	if c := s.read(storage.CallRef{UUID: id("nothing", 1)}); c.State != storage.StateNotFound || c.Detail != nil {
		t.Errorf("unknown call: %+v", c)
	}
	days, err := s.Reader.Days(t.Context())
	s.ok(err)
	i := slices.IndexFunc(days, func(d storage.Day) bool { return d.Type == storage.TypeCall && d.Day == day2 })
	if i < 0 || days[i].MinStart == nil || days[i].MinStart.UTC().Year() != 1999 {
		t.Errorf("the start times of a day are not kept: %+v", days)
	}
}

func aggregates(t *testing.T, s *suite) {
	m := day1.Time().Add(10 * time.Hour)
	rows := func(r ...writeq.AggregateRow) { s.write(&writeq.AggregateRows{Rows: r}) }
	rows(
		aggregate(1, "outcome", "answered", m, 10, false), aggregate(2, "outcome", "failed", m, 3, false),
		aggregate(3, "outcome", "answered", m.Add(time.Minute), 7, false), aggregate(4, "method", "REGISTER", m, 100, false),
	)
	rows(aggregate(5, "outcome", "answered", m, 2, true), aggregate(6, "outcome", "answered", m, 1, true)) // two corrections
	rows(aggregate(7, "outcome", "answered", m.Add(24*time.Hour), 4, false))
	for _, page := range []int{1, 2, 100} {
		got := s.values(storage.TypeMinute, page)
		want := map[string]uint64{
			"11-10T10:00 edge-a 192.0.2.10 answered": 13, "11-10T10:00 edge-a 192.0.2.10 failed": 3,
			"11-10T10:01 edge-a 192.0.2.10 answered": 7, "11-11T10:00 edge-a 192.0.2.10 answered": 4,
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("pages of %d: %v\nwant %v", page, got, want)
		}
	}
	if got := s.values(storage.TypeNonInvite, 100); len(got) != 1 || got["11-10T10:00 edge-a 192.0.2.10 REGISTER"] != 100 {
		t.Errorf("non-INVITE: %v", got)
	}
}

func additions(t *testing.T, s *suite) {
	r := s.full(1, day1, day1.Time())
	a1, m1 := s.addition(1, day1, r.UUID)
	a2, m2 := s.addition(2, day2, r.UUID) // stored under another day (R-02)
	other, _ := s.addition(3, day1, id("call", 99))
	s.write(a1, other) // it can arrive before its call
	s.write(r)
	s.write(a2)
	s.write(a1, a2)
	for _, ref := range []storage.CallRef{{UUID: r.UUID, Day: day1}, {UUID: r.UUID}} {
		c := s.read(ref)
		if c.State != storage.StateFound || len(c.Additions) != 2 {
			t.Fatalf("%s with %d additions", c.State, len(c.Additions))
		}
		for _, want := range []*callv1.LateAddition{m1, m2} {
			if !slices.ContainsFunc(c.Additions, func(a *callv1.LateAddition) bool { return proto.Equal(a, want) }) {
				t.Errorf("addition %x is missing or changed", want.GetUuid())
			}
		}
		if !proto.Equal(c.Detail, s.detail(r.UUID)) {
			t.Error("the detail of the call changed")
		}
	}
}

func unreadable(t *testing.T, s *suite) {
	newer, damaged := s.full(1, day1, day1.Time()), s.full(2, day1, day1.Time())
	newer.DetailDictID = 9999
	damaged.Detail = append([]byte{1}, damaged.Detail...)
	s.write(newer, damaged)
	for _, r := range []*writeq.CallRecord{newer, damaged} {
		c := s.read(storage.CallRef{UUID: r.UUID, Day: day1})
		if c.State != storage.StateDetailUnreadable || c.Detail != nil {
			t.Errorf("%s with detail %v", c.State, c.Detail)
		}
		if want := fmt.Sprintf("dictionary %d", r.DetailDictID); !strings.Contains(c.Version, want) {
			t.Errorf("version %q does not name %s", c.Version, want)
		}
		s.same("row", c.Row, r)
	}
}

func lists(t *testing.T, s *suite) {
	start := day1.Time().Add(23*time.Hour + 50*time.Minute)
	var batch []writeq.Record
	want := map[writeq.UUID]bool{}
	for i := range 60 {
		at := start.Add(time.Duration(i/5) * time.Minute) // five calls share each start time
		r := s.call(i, storage.DateOf(at), at)
		batch, want[r.UUID] = append(batch, r), true
	}
	s.write(batch...)
	n := 1000
	got := s.all(7, func() {
		at := start.Add(3*time.Hour + time.Duration(n)*time.Second)
		s.write(s.call(n, storage.DateOf(at), at))
		n++
	})
	for i, r := range got {
		delete(want, r.UUID)
		if i == 0 {
			continue
		}
		p := got[i-1]
		if c := p.FirstAt.Compare(r.FirstAt); c > 0 || c == 0 && bytes.Compare(p.UUID[:], r.UUID[:]) >= 0 {
			t.Errorf("row %d (%s %s) does not follow %s %s", i, r.FirstAt, r.UUID, p.FirstAt, p.UUID)
		}
	}
	if len(want) > 0 {
		t.Errorf("%d calls are missing", len(want))
	}
	// The range includes its start and excludes its end.
	p, err := s.Reader.ListCalls(t.Context(), storage.CallRange{From: start, To: start.Add(time.Minute), Limit: 100})
	s.ok(err)
	if len(p.Rows) != 5 || p.Next != nil {
		t.Errorf("%d calls in the first minute, want 5", len(p.Rows))
	}
}

func expired(t *testing.T, s *suite) {
	r := s.full(1, day1, day1.Time())
	a, _ := s.addition(1, day1, r.UUID)
	s.write(r, a)
	s.drop(storage.TypeDetail, day1, storage.DropRetention)
	for _, ref := range []storage.CallRef{{UUID: r.UUID, Day: day1}, {UUID: r.UUID}} {
		c := s.read(ref)
		if c.State != storage.StateDetailExpired || c.Detail != nil || len(c.Additions) != 0 {
			t.Fatalf("%s with %d additions", c.State, len(c.Additions))
		}
		s.same("row", c.Row, r)
	}
}

func drop(t *testing.T, s *suite) {
	m := func(d storage.Date) time.Time { return d.Time().Add(time.Hour) }
	r1, r2 := s.full(1, day1, m(day1)), s.full(2, day2, m(day2))
	s.write(r1, r2, &writeq.AggregateRows{Rows: []writeq.AggregateRow{
		aggregate(1, "outcome", "answered", m(day1), 1, false), aggregate(2, "outcome", "answered", m(day2), 2, false),
		aggregate(3, "method", "OPTIONS", m(day1), 3, false),
	}})
	check := func(minutes, nonInvite int, state1 storage.State) {
		t.Helper()
		if n := len(s.values(storage.TypeMinute, 100)); n != minutes {
			t.Errorf("%d minutes, want %d", n, minutes)
		}
		if n := len(s.values(storage.TypeNonInvite, 100)); n != nonInvite {
			t.Errorf("%d non-INVITE minutes, want %d", n, nonInvite)
		}
		if c := s.read(storage.CallRef{UUID: r1.UUID}); c.State != state1 {
			t.Errorf("call of the first day: %s, want %s", c.State, state1)
		}
		if c := s.read(storage.CallRef{UUID: r2.UUID}); c.State != storage.StateFound {
			t.Errorf("call of the second day: %s", c.State)
		}
	}
	check(2, 1, storage.StateFound)
	s.drop(storage.TypeMinute, day1, storage.DropRetention)
	check(1, 1, storage.StateFound)
	s.drop(storage.TypeNonInvite, day1, storage.DropRetention)
	check(1, 0, storage.StateFound)
	s.drop(storage.TypeDetail, day1, storage.DropRetention)
	check(1, 0, storage.StateDetailExpired)
	s.drop(storage.TypeCall, day1, storage.DropEarly)
	check(1, 0, storage.StateNotFound)
	days, err := s.Reader.Days(t.Context())
	s.ok(err)
	dropped := map[storage.DayType]storage.DropReason{}
	for _, d := range days {
		if d.State == storage.DayDropped {
			if d.Day != day1 || d.DroppedAt == nil {
				t.Errorf("dropped day %+v", d)
			}
			dropped[d.Type] = d.DropReason
		}
	}
	if len(dropped) != 4 || dropped[storage.TypeCall] != storage.DropEarly || dropped[storage.TypeMinute] != storage.DropRetention {
		t.Errorf("history of dropped days: %v", dropped)
	}
}

func timeout(t *testing.T, s *suite) {
	r := s.full(1, day1, day1.Time())
	s.write(r)
	ref := storage.CallRef{UUID: r.UUID, Day: day1}
	calls := storage.CallRange{From: day1.Time(), To: day2.Time(), Limit: 10}
	minutes := storage.AggregateRange{Type: storage.TypeMinute, From: calls.From, To: calls.To, Limit: 10}
	s.SlowReads(20 * ReadTimeout)
	for name, read := range map[string]func() error{
		"call":       func() error { _, err := s.Reader.ReadCall(t.Context(), ref, access.Everything()); return err },
		"list":       func() error { _, err := s.Reader.ListCalls(t.Context(), calls); return err },
		"aggregates": func() error { _, err := s.Reader.ReadAggregates(t.Context(), minutes); return err },
		"quality": func() error {
			return s.Reader.ReadQuality(t.Context(), storage.QualityRange{From: calls.From, To: calls.To, Access: access.Everything()}, func(*writeq.QualityRow) error { return nil })
		},
	} {
		start := time.Now()
		if err := read(); !errors.Is(err, storage.ErrTimeout) {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 10*ReadTimeout {
			t.Errorf("%s ended after %s, limit %s", name, d, ReadTimeout)
		}
	}
	s.SlowReads(0)
	for range 40 { // more reads than connections
		if c := s.read(ref); c.State != storage.StateFound {
			t.Fatalf("after the time limit: %s", c.State)
		}
	}
}

// noise does not compress and is not a valid block.
func noise(n int) []byte {
	b := make([]byte, 0, n+32)
	for i := uint64(0); len(b) < n; i++ {
		h := sha256.Sum256(binary.BigEndian.AppendUint64(nil, i))
		b = append(b, h[:]...)
	}
	return b[:n]
}

func tooLarge(t *testing.T, s *suite) {
	over, limit, small := s.full(1, day1, day1.Time()), s.full(2, day1, day1.Time()), s.full(3, day1, day1.Time())
	over.Detail = noise(calldetail.MaxBlock + 1)
	limit.Detail = over.Detail[:calldetail.MaxBlock]
	s.write(over, limit, small)
	for _, c := range []struct {
		r    *writeq.CallRecord
		want storage.State
	}{{over, storage.StateDetailTooLarge}, {limit, storage.StateDetailUnreadable}, {small, storage.StateFound}} {
		got := s.read(storage.CallRef{UUID: c.r.UUID, Day: day1})
		if got.State != c.want {
			t.Errorf("block of %d bytes: %s, want %s", len(c.r.Detail), got.State, c.want)
		}
		s.same("row", got.Row, c.r)
	}
}

func paused(t *testing.T, s *suite) {
	s.write(s.mixed(0)...)
	batch := s.mixed(10)
	s.Pause(true)
	if err := s.Writer.Write(t.Context(), batch); !errors.Is(err, storage.ErrPaused) {
		t.Errorf("write while paused: %v", err)
	}
	s.stored(1) // reads go on
	s.Pause(false)
	s.write(batch...)
	s.stored(2)
}

func invalid(t *testing.T, s *suite) {
	ctx, from, to := t.Context(), day1.Time(), day2.Time()
	for _, q := range []storage.CallRange{{From: from, To: to}, {From: from, To: to, Limit: storage.MaxList + 1}, {From: to, To: from, Limit: 1}} {
		if _, err := s.Reader.ListCalls(ctx, q); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if _, err := s.Reader.ReadAggregates(ctx, storage.AggregateRange{Type: storage.TypeCall, From: from, To: to, Limit: 1}); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("aggregates of calls: %v", err)
	}
}

// Batch returns a batch with every kind of record for other tests of stored
// data. Its records differ from those of another n.
func Batch(t *testing.T, n int, day storage.Date) []writeq.Record {
	t.Helper()
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	s := &suite{t: t, enc: enc}
	at := day.Time().Add(time.Hour)
	call := s.full(10*n, day, at)
	late, _ := s.addition(n, day, call.UUID)
	return []writeq.Record{
		call, s.call(10*n+1, day, at.Add(time.Minute)), late,
		&writeq.AggregateRows{Rows: []writeq.AggregateRow{
			aggregate(10*n, writeq.KindOutcome, "answered", at, 2, false), aggregate(10*n+1, writeq.KindMethod, "OPTIONS", at, 5, true),
		}},
		&writeq.NonInviteTx{
			UUID: id("transaction", n), Day: day, StartAt: at, Method: "OPTIONS", Messages: 2, Node: "edge-a", Detail: call.Detail, DetailDictID: call.DetailDictID,
			Src: netip.MustParseAddrPort("192.0.2.10:5060"), Dst: netip.MustParseAddrPort("198.51.100.20:5060"),
		},
	}
}
