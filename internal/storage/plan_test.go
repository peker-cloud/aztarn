// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

const d24 = 24 * time.Hour

func testPolicy() Policy {
	return Policy{
		Rule:        DayRule{MaxDuration: d24, CloseGrace: 30 * time.Second, LateWindow: 5 * time.Minute},
		Retention:   map[DayType]time.Duration{TypeCall: 30 * d24, TypeDetail: 15 * d24, TypeMinute: 396 * d24, TypeNonInvite: 7 * d24, TypeNonInviteTx: 3 * d24, TypeQualityMinute: 30 * d24, TypeFindingAck: 30 * d24, TypeLegLink: 30 * d24},
		PrepareDays: 7,
	}
}

// allTypes returns the days from first to last for every type.
func allTypes(first, last Date) (out []Day) {
	for d := first; d <= last; d = d.Add(1) {
		for _, t := range DayTypes {
			out = append(out, Day{Type: t, Day: d, State: DayPrepared, Origin: OriginLive})
		}
	}
	return out
}

var planNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// Requirements: 003/FR-010, 003/FR-013
func TestPlanPerType(t *testing.T) {
	today := DateOf(planNow)
	// The collector was stopped for three days: nothing is prepared.
	days := allTypes(today.Add(-40), today.Add(-3))
	p := MakePlan(days, testPolicy(), planNow)
	if len(p.Prepare) != 8 || p.Prepare[0] != today || p.Prepare[7] != today.Add(7) {
		t.Errorf("prepare %v", p.Prepare)
	}
	drops := map[DayType][]Date{}
	last := DropStep{}
	for _, s := range p.Drop {
		if s.Reason != DropRetention || s.Unarchived || s.Day < last.Day {
			t.Errorf("%+v after %+v", s, last)
		}
		if s.Type == TypeCall && last.Type != TypeDetail {
			t.Errorf("rows of %s are dropped before their detail", s.Day)
		}
		drops[s.Type], last = append(drops[s.Type], s.Day), s
	}
	// A day expires at its end plus the retention: with 30 days, day -31
	// ended 30 days and 12 hours ago.
	for typ, newest := range map[DayType]int{TypeCall: -31, TypeDetail: -16, TypeNonInvite: -8, TypeNonInviteTx: -4, TypeQualityMinute: -31, TypeFindingAck: -31, TypeLegLink: -31} {
		if l := drops[typ]; len(l) != 40+newest+1 || l[0] != today.Add(-40) || l[len(l)-1] != today.Add(newest) {
			t.Errorf("%s: dropped %v, want until %s", typ, l, today.Add(newest))
		}
	}
	if len(drops[TypeMinute]) != 0 || len(p.Archive)+len(p.Waiting) != 0 {
		t.Errorf("minutes %v, archive %v, waiting %v", drops[TypeMinute], p.Archive, p.Waiting)
	}
	// A call can be acknowledged or linked on any day: those days are never frozen.
	if len(p.Freeze) != 38*len(DayTypes)-len(p.Drop)-(38-len(drops[TypeFindingAck]))-(38-len(drops[TypeLegLink])) || slices.ContainsFunc(p.Freeze, func(d TypeDay) bool { return d.Type.neverFrozen() }) {
		t.Errorf("%d days to freeze and %d to drop of %d", len(p.Freeze), len(p.Drop), len(days))
	}
	if again := MakePlan(days, testPolicy(), planNow); !reflect.DeepEqual(p, again) {
		t.Error("the plan differs for the same days")
	}
}

// A day that has expired and is not complete stays: a call of it can still
// end.
//
// Requirements: 003/FR-010, 003/FR-014
func TestPlanIncompleteDay(t *testing.T) {
	p := testPolicy()
	p.Retention[TypeCall] = d24
	day := DateOf(planNow).Add(-2)
	days := []Day{{Type: TypeCall, Day: day, State: DayPrepared, Origin: OriginLive}}
	expired, complete := day.Add(2).Time(), p.Rule.CompleteAt(day)
	if !complete.After(expired) {
		t.Fatal("the case needs a day that expires before it is complete")
	}
	for _, c := range []struct {
		at   time.Time
		drop int
	}{{expired.Add(-1), 0}, {expired, 0}, {complete.Add(-1), 0}, {complete, 1}} {
		if got := MakePlan(days, p, c.at); len(got.Drop) != c.drop || len(got.Freeze) != 0 {
			t.Errorf("at %s: %+v", c.at, got)
		}
	}
}

// Requirements: 003/FR-015, 003/FR-017
func TestPlanArchive(t *testing.T) {
	today := DateOf(planNow)
	p := testPolicy()
	p.Archive, p.BeforeDrop = map[DayType]bool{TypeCall: true, TypeDetail: true}, true
	day := func(typ DayType, ago int, s DayState) Day {
		return Day{Type: typ, Day: today.Add(-ago), State: s, Origin: OriginLive}
	}
	days := append(
		allTypes(today, today.Add(7)),
		day(TypeCall, 40, DayPrepared), day(TypeCall, 41, DayFrozen), day(TypeCall, 42, DayArchived), day(TypeCall, 43, DayDropped),
		day(TypeNonInvite, 40, DayFrozen), day(TypeCall, 5, DayFrozen), day(TypeCall, 6, DayArchived), day(TypeMinute, 5, DayFrozen),
	)
	at := func(typ DayType, ago int) TypeDay { return TypeDay{typ, today.Add(-ago)} }
	want := Plan{
		Drop:    []DropStep{{TypeDay: at(TypeCall, 42), Reason: DropRetention}, {TypeDay: at(TypeNonInvite, 40), Reason: DropRetention}},
		Freeze:  []TypeDay{at(TypeCall, 40)},
		Archive: []TypeDay{at(TypeCall, 41), at(TypeCall, 40), at(TypeCall, 5)},
		Waiting: []TypeDay{at(TypeCall, 41), at(TypeCall, 40)},
	}
	if got := MakePlan(days, p, planNow); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	p.BeforeDrop = false
	got := MakePlan(days, p, planNow)
	unarchived := 0
	for _, s := range got.Drop {
		if s.Unarchived {
			unarchived++
		}
	}
	if len(got.Drop) != 4 || unarchived != 2 || len(got.Waiting) != 0 {
		t.Errorf("before_drop off: %+v", got)
	}
}

// Requirements: 003/FR-013, 003/FR-020
func TestPlanRehydrated(t *testing.T) {
	at := planNow
	d := Day{Type: TypeCall, Day: DateOf(planNow).Add(-200), State: DayFrozen, Origin: OriginRehydrated, ExpiresAt: &at}
	if p := MakePlan([]Day{d}, testPolicy(), planNow.Add(-1)); len(p.Drop)+len(p.Freeze)+len(p.Archive) != 0 {
		t.Errorf("before its expiry: %+v", p)
	}
	if p := MakePlan([]Day{d}, testPolicy(), planNow); len(p.Drop) != 1 || p.Drop[0].Reason != DropExpired {
		t.Errorf("at its expiry: %+v", p.Drop)
	}
}

// Requirements: 003/FR-030, 003/FR-037
func TestOverdue(t *testing.T) {
	today := DateOf(planNow)
	days := allTypes(today, today.Add(3))
	if n := PreparedAhead(days, planNow); n != 3 {
		t.Errorf("%d days ahead, want 3", n)
	}
	if n := PreparedAhead(days[:len(days)-len(DayTypes)-1], planNow); n != 1 {
		t.Errorf("%d days ahead with a type missing, want 1", n)
	}
	p := testPolicy()
	if d := DropDelay(days, p, planNow); d != 0 {
		t.Errorf("delay %s without expired days", d)
	}
	days = append(days, Day{Type: TypeCall, Day: today.Add(-33), State: DayFrozen, Origin: OriginLive})
	if d := DropDelay(days, p, planNow); d != 60*time.Hour {
		t.Errorf("delay %s, want 60h", d)
	}
	p.Archive, p.BeforeDrop = map[DayType]bool{TypeCall: true}, true
	if d := DropDelay(days, p, planNow); d != 0 {
		t.Errorf("a day that waits for the archive is %s overdue", d)
	}
}
