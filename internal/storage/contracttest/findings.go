// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// acknowledgements: the latest one of a call and rule counts, whoever it is
// from. They change nothing of the call, and leave with its day.
func acknowledgements(t *testing.T, s *suite) {
	r, other, older := s.full(1, day1, day1.Time()), s.full(2, day2, day2.Time()), s.full(3, day1, day1.Time().Add(time.Hour))
	s.write(r, other, older)
	at := day2.Time().Add(3*time.Hour + 123_456*time.Microsecond)
	ack := func(c *writeq.CallRecord, rule, state, by, note string) storage.Acknowledgement {
		t.Helper()
		at = at.Add(-time.Second) // the order is that of writing, not that of a clock
		a := storage.Acknowledgement{Call: storage.CallRef{UUID: c.UUID, Day: c.Day}, Rule: rule, State: state, ByID: "id-" + by, ByName: by, At: at, Note: note}
		s.ok(s.Writer.Acknowledge(t.Context(), a))
		return a
	}
	want := func(name string, x map[writeq.UUID][]storage.Acknowledgement) {
		t.Helper()
		got, err := s.Reader.Acknowledgements(t.Context(), []storage.CallRef{{UUID: r.UUID, Day: day1}, {UUID: other.UUID, Day: day2}, {UUID: older.UUID, Day: day1}}, 0)
		if err != nil || !reflect.DeepEqual(got, x) {
			t.Errorf("%s: %v\n%+v\nwant\n%+v", name, err, got, x)
		}
	}
	list := func(a ...storage.Acknowledgement) []storage.Acknowledgement { return a }
	want("without any", map[writeq.UUID][]storage.Acknowledgement{})
	before := s.read(storage.CallRef{UUID: r.UUID})

	long := strings.Repeat("ñ", storage.MaxNote)
	loss, oneWay, far := ack(r, "media.loss", storage.FindingAcknowledged, "ana", ""), ack(r, "media.one-way", storage.FindingAcknowledged, "ana", long), ack(other, "media.loss", storage.FindingAcknowledged, "it's \"b\"", "a 'note'\n%")
	want("two rules and two calls", map[writeq.UUID][]storage.Acknowledgement{r.UUID: list(loss, oneWay), other.UUID: list(far)})
	loss = ack(r, "media.loss", storage.FindingAcknowledged, "luis", "seen")
	want("again, by another person", map[writeq.UUID][]storage.Acknowledgement{r.UUID: list(loss, oneWay), other.UUID: list(far)})
	ack(r, "media.loss", storage.FindingPending, "ana", "")
	want("taken back", map[writeq.UUID][]storage.Acknowledgement{r.UUID: list(oneWay), other.UUID: list(far)})
	if after := s.read(storage.CallRef{UUID: r.UUID}); !reflect.DeepEqual(after.Row, before.Row) {
		t.Error("the call is not the same")
	}

	// Two people at the same time: one of them counts, whole.
	var wg sync.WaitGroup
	for _, by := range []string{"ana", "luis"} {
		wg.Go(func() {
			for range 5 {
				if err := s.Writer.Acknowledge(t.Context(), storage.Acknowledgement{Call: storage.CallRef{UUID: older.UUID, Day: day1}, Rule: "media.loss", State: storage.FindingAcknowledged, ByID: "id-" + by, ByName: by, At: at, Note: by}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	got, err := s.Reader.Acknowledgements(t.Context(), []storage.CallRef{{UUID: older.UUID, Day: day1}}, 0)
	s.ok(err)
	if a := got[older.UUID]; len(a) != 1 || a[0].ByID != "id-"+a[0].ByName || a[0].Note != a[0].ByName {
		t.Errorf("at the same time: %+v", got)
	}
	ack(older, "media.loss", storage.FindingPending, "ana", "")

	// A day of calls that is frozen accepts them.
	for _, typ := range []storage.DayType{storage.TypeCall, storage.TypeDetail} {
		if _, err := s.Maintainer.Freeze(t.Context(), typ, day1); err != nil {
			t.Fatal(err)
		}
	}
	loss = ack(r, "media.loss", storage.FindingAcknowledged, "ana", "later")
	want("on a frozen day", map[writeq.UUID][]storage.Acknowledgement{r.UUID: list(loss, oneWay), other.UUID: list(far)})

	if s.Pause != nil {
		s.Pause(true)
		if err := s.Writer.Acknowledge(t.Context(), loss); !errors.Is(err, storage.ErrPaused) {
			t.Errorf("paused: %v", err)
		}
		s.Pause(false)
	}
	s.drop(storage.TypeFindingAck, day1, storage.DropRetention)
	want("after their day was dropped", map[writeq.UUID][]storage.Acknowledgement{other.UUID: list(far)})
	loss.Call.Day = day1
	if err := s.Writer.Acknowledge(t.Context(), loss); !errors.Is(err, storage.ErrDayDropped) {
		t.Errorf("on a dropped day: %v", err)
	}
	loss.Call.Day = day1.Add(-100)
	if err := s.Writer.Acknowledge(t.Context(), loss); !errors.Is(err, storage.ErrDayDropped) {
		t.Errorf("on a day that was never stored: %v", err)
	}
	if none, err := s.Reader.Acknowledgements(t.Context(), nil, 0); err != nil || len(none) != 0 {
		t.Errorf("of no call: %v %v", none, err)
	}
	if _, err := s.Reader.Acknowledgements(t.Context(), make([]storage.CallRef, storage.MaxList+1), 0); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("of too many calls: %v", err)
	}
}
