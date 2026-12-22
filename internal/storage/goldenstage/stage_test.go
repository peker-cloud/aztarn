// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package goldenstage

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	assemblystage "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/ladder"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func TestMain(m *testing.M) { pg.Main(m) }

// summary is the comparable form of a row, with the precision of storage.
func summary(t *testing.T, r writeq.CallRecord) string {
	t.Helper()
	us := func(at time.Time) time.Time { return at.UTC().Truncate(time.Microsecond) }
	r.Detail, r.DetailDictID = nil, 0
	r.FirstAt, r.LastAt = us(r.FirstAt), us(r.LastAt)
	if r.AnswerAt != nil {
		at := us(*r.AnswerAt)
		r.AnswerAt = &at
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Every call of the corpus is stored and read back, and equals its live
// version at the close; the last message of a second copy arrives late.
//
// Requirements: 003/FR-001, 003/FR-002, 003/FR-025
func TestGoldenCallsReadBack(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../../testdata/golden")
	if len(errs) > 0 || len(cases) == 0 {
		t.Fatal(len(cases), errs)
	}
	db := pg.NewRoles(t)
	o := postgres.Options{
		DSN: func(r postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: db.Writer, postgres.RoleReader: db.Reader, postgres.RoleMaintenance: db.Maintenance}[r], nil
		},
		WriterRole: db.WriterRole, ReaderRole: db.ReaderRole,
	}
	cl, err := closer.New(func(writeq.Record) {}, nil, metrics.New())
	if err != nil {
		t.Fatal(err)
	}
	cl.SetDayRule(storage.DayRule{MaxDuration: 24 * time.Hour})
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	type stored struct {
		id   string
		call *assembly.Call
		rec  *writeq.CallRecord
	}
	var all []stored
	days := map[storage.Date]bool{}
	for _, c := range cases {
		if _, err := os.Stat(c.CapturePath()); err != nil {
			t.Fatal(err)
		}
		r, err := assemblystage.Load(c)
		if err != nil {
			t.Fatal(err)
		}
		calls, _ := assemblystage.Assemble(r)
		for _, call := range calls {
			rec := cl.Record(call)
			days[rec.Day] = true
			all = append(all, stored{c.ID, call, rec})
		}
	}
	list := []storage.Date{storage.DateOf(time.Now())}
	for d := range days {
		list = append(list, d)
	}
	s, err := postgres.Open(t.Context(), o, postgres.StartOptions{Maintain: true, Days: list})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	batch := make([]writeq.Record, len(all))
	for i := range all {
		batch[i] = all[i].rec
	}
	if err := s.Write(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		got, err := s.ReadCall(t.Context(), storage.CallRef{UUID: x.rec.UUID})
		if err != nil || got.State != storage.StateFound {
			t.Fatalf("%s: %v %+v", x.id, err, got)
		}
		if g, w := summary(t, got.Row), summary(t, *x.rec); g != w {
			t.Errorf("%s:\n%s\nwant\n%s", x.id, g, w)
		}
		lines := ladder.Stored(got.Detail, got.Additions)
		if len(lines) != len(x.call.Hops) {
			t.Fatalf("%s: %d lines for %d hops", x.id, len(lines), len(x.call.Hops))
		}
		for i, h := range x.call.Hops {
			first := h.First()
			if l := lines[i]; l.Message != h.Line || l.Src != first.Src.String() || l.Dst != first.Dst.String() || l.Late {
				t.Errorf("%s hop %d: %+v, live %s %s %s", x.id, i, l, h.Line, first.Src, first.Dst)
			}
			for j := range h.Observations {
				if !bytes.Equal(got.Detail.GetHops()[i].GetObservations()[j].GetRaw(), h.Observations[j].Raw) {
					t.Errorf("%s hop %d: raw message changed", x.id, i)
				}
			}
		}

		// A second copy of the call whose last message arrived late.
		n := len(got.Detail.GetHops())
		if n < 2 {
			continue
		}
		early := proto.CloneOf(got.Detail)
		last := early.Hops[n-1]
		early.Hops = early.Hops[:n-1]
		rec := *x.rec
		rec.UUID[15] ^= 0xff
		b, err := enc.Detail(early)
		if err != nil {
			t.Fatal(err)
		}
		rec.Detail, rec.DetailDictID = b.Data, b.DictID
		if b, err = enc.Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{last}}); err != nil {
			t.Fatal(err)
		}
		late := &writeq.LateAddition{UUID: rec.UUID, CallUUID: rec.UUID, Day: rec.Day, Detail: b.Data, DetailDictID: b.DictID}
		if err := s.Write(t.Context(), []writeq.Record{&rec, late}); err != nil {
			t.Fatal(err)
		}
		if got, err = s.ReadCall(t.Context(), storage.CallRef{UUID: rec.UUID, Day: rec.Day}); err != nil || len(got.Additions) != 1 {
			t.Fatalf("%s with a late message: %v %+v", x.id, err, got)
		}
		marked := 0
		seen := map[ladder.Line]int{}
		for _, l := range lines {
			seen[l]++
		}
		for i, l := range ladder.Stored(got.Detail, got.Additions) {
			if l.Late {
				marked++
				if want := lines[n-1].Message; l.Message != want {
					t.Errorf("%s: late line %d is %q, want %q", x.id, i, l.Message, want)
				}
				l.Late = false
			}
			seen[l]--
		}
		for l, k := range seen {
			if k != 0 {
				t.Errorf("%s: line %+v differs by %d", x.id, l, k)
			}
		}
		if marked != 1 {
			t.Errorf("%s: %d late lines", x.id, marked)
		}
	}
	t.Logf("%d calls of %d cases", len(all), len(cases))
}
