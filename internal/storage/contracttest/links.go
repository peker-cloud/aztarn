// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// linker makes the two rows of a link, as the collector does.
type linker struct {
	ids storage.Sequence
	at  time.Time
}

func (k *linker) link(a, b *writeq.CallRecord, method, state string, confidence int) []storage.Link {
	k.at = k.at.Add(time.Second)
	kind := "deterministic"
	if confidence != 0 {
		kind = "probable"
	}
	l := storage.Link{
		Call: storage.CallRef{UUID: a.UUID, Day: a.Day}, Other: storage.CallRef{UUID: b.UUID, Day: b.Day}, First: true, Method: method, Kind: kind,
		Confidence: confidence, State: state, Evidence: []byte(`[{"method":"` + method + `"}]`), FoundAt: k.at, At: k.at, ID: k.ids.Next(k.at),
	}
	o := l
	o.ID, o.Call, o.Other, o.First = k.ids.Next(k.at), l.Other, l.Call, false
	return []storage.Link{l, o}
}

func (s *suite) add(l []storage.Link) {
	s.t.Helper()
	kept, err := s.Writer.AddLinks(s.t.Context(), l)
	s.ok(err)
	if len(kept) != len(l) || slices.Contains(kept, false) {
		s.t.Fatalf("kept %v of %d", kept, len(l))
	}
}

func (s *suite) links(calls ...*writeq.CallRecord) map[writeq.UUID][]storage.Link {
	s.t.Helper()
	refs := make([]storage.CallRef, len(calls))
	for i, c := range calls {
		refs[i] = storage.CallRef{UUID: c.UUID, Day: c.Day}
	}
	got, err := s.Reader.Links(s.t.Context(), refs, 0)
	s.ok(err)
	return got
}

// links: a link has a row on the day of each of its calls, and the latest one
// counts. Nothing of the calls changes, and a day leaves whole.
func links(t *testing.T, s *suite) {
	a, b, c := s.full(1, day1, day1.Time().Add(23*time.Hour)), s.full(2, day2, day2.Time()), s.full(3, day2, day2.Time().Add(time.Hour))
	s.write(a, b, c)
	k := &linker{at: day2.Time().Add(2*time.Hour + 123_456*time.Microsecond)}
	want := func(name string, call *writeq.CallRecord, x ...storage.Link) {
		t.Helper()
		slices.SortFunc(x, func(a, b storage.Link) int { return strings.Compare(string(a.Other.UUID[:]), string(b.Other.UUID[:])) })
		if got := s.links(call)[call.UUID]; !reflect.DeepEqual(got, x) {
			t.Errorf("%s:\n%+v\nwant\n%+v", name, got, x)
		}
	}
	want("without any", a)
	before := s.read(storage.CallRef{UUID: a.UUID})

	ab, bc := k.link(a, b, "header", "automatic", 0), k.link(b, c, "similarity", "automatic", 1)
	for i := range bc {
		bc[i].Transfer, bc[i].Note = true, strings.Repeat("ñ", storage.MaxNote)
		bc[i].Evidence = []byte(`[{"method":"similarity","value":"` + strings.Repeat("x", storage.MaxLinkEvidence-40) + `"}]`)
	}
	s.write(&ab[0], &ab[1], &bc[0], &bc[1])
	s.add(ab) // again, after a write whose answer was lost
	want("first leg", a, ab[0])
	want("in the middle, over two days", b, ab[1], bc[0])
	want("last leg", c, bc[1])
	if n := len(s.links(a, b, c)); n != 3 {
		t.Errorf("%d calls with links", n)
	}
	if after := s.read(storage.CallRef{UUID: a.UUID}); !reflect.DeepEqual(after.Row, before.Row) {
		t.Error("the call is not the same")
	}

	refs := []storage.CallRef{{UUID: a.UUID, Day: a.Day}, {UUID: c.UUID, Day: c.Day}, {UUID: b.UUID, Day: a.Day}, {UUID: b.UUID, Day: day2.Add(300)}}
	rows, err := s.Reader.ReadRows(t.Context(), refs, 0)
	s.ok(err)
	slices.SortFunc(rows, func(a, b storage.CallRow) int { return a.FirstAt.Compare(b.FirstAt) })
	if wantRows := []storage.CallRow{before.Row, s.read(storage.CallRef{UUID: c.UUID}).Row}; !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("rows:\n%+v\nwant\n%+v", rows, wantRows)
	}
	if none, err := s.Reader.ReadRows(t.Context(), nil, 0); err != nil || len(none) != 0 {
		t.Errorf("rows of no call: %v %v", none, err)
	}
	if _, err := s.Reader.ReadRows(t.Context(), make([]storage.CallRef, storage.MaxList+1), 0); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("rows of too many calls: %v", err)
	}

	rejected := k.link(b, c, "similarity", "rejected", 99)
	for i := range rejected {
		rejected[i].ByID, rejected[i].ByName, rejected[i].Note, rejected[i].FoundAt = "id-ana", `it's "ana"`, "a 'note'\n%", bc[0].FoundAt
	}
	s.add(rejected)
	want("the latest row", b, ab[1], rejected[0])
	want("the latest row, from the other side", c, rejected[1])

	// The order is that of the identifiers, not that of writing.
	older := k.link(a, c, "platform", "automatic", 0)
	newer := k.link(a, c, "platform", "withdrawn", 0)
	s.add(newer)
	s.add(older)
	want("written late", c, newer[1], rejected[1])

	// A day of calls that is frozen accepts them.
	if _, err := s.Maintainer.Freeze(t.Context(), storage.TypeCall, day1); err != nil {
		t.Fatal(err)
	}
	ab = k.link(a, b, "header", "confirmed", 0)
	s.add(ab)
	want("on a frozen day", a, ab[0], newer[0])

	if s.Pause != nil {
		s.Pause(true)
		if _, err := s.Writer.AddLinks(t.Context(), ab); !errors.Is(err, storage.ErrPaused) {
			t.Errorf("paused: %v", err)
		}
		s.Pause(false)
	}
	s.drop(storage.TypeLegLink, day1, storage.DropRetention)
	want("after its day was dropped", a)
	want("the other side stays", b, ab[1], rejected[0])
	if kept, err := s.Writer.AddLinks(t.Context(), k.link(a, b, "header", "automatic", 0)); err != nil || !slices.Equal(kept, []bool{false, true}) {
		t.Errorf("one side on a dropped day: %v %v", kept, err)
	}
	gone := k.link(a, c, "header", "automatic", 0)
	s.write(&gone[0]) // neither stored nor an error, and under no other day
	want("in a batch, on a dropped day", a)
	if none, err := s.Reader.Links(t.Context(), nil, 0); err != nil || len(none) != 0 {
		t.Errorf("of no call: %v %v", none, err)
	}
	if _, err := s.Reader.Links(t.Context(), make([]storage.CallRef, storage.MaxList+1), 0); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("of too many calls: %v", err)
	}
}

// linkList: what needs or had a review, once for each pair, from the call
// that started first, in stable pages.
func linkList(t *testing.T, s *suite) {
	var calls []*writeq.CallRecord
	for i := range 8 {
		d := []storage.Date{day1, day2}[i%2]
		calls = append(calls, s.full(i+1, d, d.Time().Add(time.Duration(i)*time.Minute)))
		s.write(calls[i])
	}
	k := &linker{at: day2.Time().Add(time.Hour)}
	from := k.at
	sim := func(i, j, confidence int) storage.Link {
		l := k.link(calls[i], calls[j], "similarity", "automatic", confidence)
		s.add(l)
		return l[0]
	}
	s.add(k.link(calls[0], calls[1], "header", "automatic", 0)) // certain: nobody has to look at it
	one, two := sim(0, 2, 80), sim(1, 3, 90)
	media := k.link(calls[2], calls[4], "media_fingerprint", "automatic", 70)
	s.add(media)
	rejected := k.link(calls[5], calls[6], "similarity", "automatic", 75)
	s.add(rejected)
	found := rejected[0].FoundAt
	rejected = k.link(calls[5], calls[6], "similarity", "rejected", 75)
	rejected[0].FoundAt, rejected[1].FoundAt = found, found
	s.add(rejected)
	gone := k.link(calls[6], calls[7], "header", "withdrawn", 0)
	s.add(gone)
	to := k.at.Add(time.Second)

	list := func(q storage.LinkRange, pages int) (out []storage.Link) {
		t.Helper()
		if q.From.IsZero() {
			q.From, q.To = from, to
		}
		for n := 1; ; n++ {
			l, next, err := s.Reader.ListLinks(t.Context(), q, 0)
			s.ok(err)
			out = append(out, l...)
			if next == nil {
				if n != pages {
					t.Errorf("%d pages, want %d", n, pages)
				}
				return out
			}
			q.After = next
		}
	}
	for _, c := range []struct {
		name  string
		q     storage.LinkRange
		pages int
		want  []storage.Link
	}{
		{"all", storage.LinkRange{Limit: 100}, 1, []storage.Link{gone[0], rejected[0], media[0], two, one}},
		{"in pages", storage.LinkRange{Limit: 2}, 3, []storage.Link{gone[0], rejected[0], media[0], two, one}},
		{"exactly one page", storage.LinkRange{Limit: 5}, 1, []storage.Link{gone[0], rejected[0], media[0], two, one}},
		{"pending", storage.LinkRange{State: "automatic", Limit: 2}, 2, []storage.Link{media[0], two, one}},
		{"rejected", storage.LinkRange{State: "rejected", Limit: 9}, 1, []storage.Link{rejected[0]}},
		{"method", storage.LinkRange{State: "automatic", Method: "similarity", Limit: 9}, 1, []storage.Link{two, one}},
		{"below", storage.LinkRange{ConfidenceBelow: 80, Limit: 9}, 1, []storage.Link{rejected[0], media[0]}},
		{"range", storage.LinkRange{From: one.FoundAt, To: two.FoundAt, Limit: 9}, 1, []storage.Link{one}},
		{"before all", storage.LinkRange{From: from.Add(-time.Hour), To: from, Limit: 9}, 1, nil},
	} {
		if got := list(c.q, c.pages); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n%+v\nwant\n%+v", c.name, got, c.want)
		}
		if c.q.From.IsZero() {
			c.q.From, c.q.To = from, to
		}
		n, err := s.Reader.CountLinks(t.Context(), c.q, 0)
		if s.ok(err); n != int64(len(c.want)) {
			t.Errorf("%s: %d counted, want %d", c.name, n, len(c.want))
		}
	}
	if _, err := s.Reader.CountLinks(t.Context(), storage.LinkRange{From: to, To: from}, 0); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("counting a range that ends before it begins: %v", err)
	}
	if _, _, err := s.Reader.ListLinks(t.Context(), storage.LinkRange{From: from, To: to}, 0); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("without a limit: %v", err)
	}
}
