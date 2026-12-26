// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// stored are the counts per minute of a storage, and what was read of them.
type stored struct {
	mu     sync.Mutex
	at     map[time.Time]map[string]uint64
	oldest time.Time
	asked  []search.CountRequest
	err    error
}

func (s *stored) put(at time.Time, name string, n uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at = at.Truncate(time.Minute).UTC()
	if s.at == nil {
		s.at = map[time.Time]map[string]uint64{}
	}
	if s.at[at] == nil {
		s.at[at] = map[string]uint64{}
	}
	s.at[at][name] += n
}

func (s *stored) counts(_ context.Context, r search.CountRequest) (*search.Counts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r)
	if s.err != nil {
		return nil, s.err
	}
	from, _ := time.Parse(time.RFC3339Nano, r.Range.From)
	to, _ := time.Parse(time.RFC3339Nano, r.Range.To)
	out := &search.Counts{}
	if from.Before(s.oldest) {
		out.OldestStored = &s.oldest
	}
	groups := map[string]int{}
	for at, names := range s.at {
		if at.Before(from) || !at.Before(to) {
			continue
		}
		for name, n := range names {
			c := search.Count{At: at, Count: n}
			if len(r.By) > 0 {
				if r.By[0] != storage.ByName {
					return nil, errcode.New(errcode.APIRequestInvalid, "by")
				}
				if _, ok := groups[name]; !ok {
					groups[name] = len(out.Groups)
					out.Groups = append(out.Groups, []string{name})
				}
				c.Group = groups[name]
			}
			out.Points = append(out.Points, c)
		}
	}
	return out, nil
}

func (s *stored) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

func counted(t *testing.T) (*rig, *stored) {
	r, s := newRig(t, 4096), &stored{}
	r.store = s.counts
	return r, s
}

// counts waits for the counts of a panel.
func (r *rig) counts(p *Panel) Counts {
	r.t.Helper()
	r.b.step(r.clk.Now())
	r.b.reads.Wait()
	var c Counts
	e := r.next(p)["counts"]
	if err := json.Unmarshal([]byte(e), &c); err != nil {
		r.t.Fatalf("%q: %v", e, err)
	}
	return c
}

func (r *rig) at(now time.Time) { r.clk.Advance(now.Sub(r.clk.Now())) }

func sum(list []uint64) (n uint64) {
	for _, x := range list {
		n += x
	}
	return n
}

// Requirements: 005/FR-010
func TestTodayInTheZone(t *testing.T) {
	day := func(y int, m time.Month, d, hour, minute int, z *time.Location) time.Time {
		return time.Date(y, m, d, hour, minute, 0, 0, z)
	}
	zone := func(name string) *time.Location {
		z, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	madrid, kolkata := zone("Europe/Madrid"), zone("Asia/Kolkata")
	for name, x := range map[string]struct {
		midnight, now time.Time
	}{
		"UTC":                   {day(2026, 12, 23, 0, 0, time.UTC), day(2026, 12, 23, 15, 30, time.UTC)},
		"half an hour from UTC": {day(2026, 12, 23, 0, 0, kolkata), day(2026, 12, 23, 20, 10, kolkata)},
		"a day of 23 hours":     {day(2027, 3, 28, 0, 0, madrid), day(2027, 3, 28, 12, 0, madrid)},
		"a day of 25 hours":     {day(2027, 10, 31, 0, 0, madrid), day(2027, 10, 31, 23, 59, madrid)},
		"after midnight":        {day(2026, 12, 23, 0, 0, madrid), day(2026, 12, 23, 0, 7, madrid)},
	} {
		t.Run(name, func(t *testing.T) {
			r, s := counted(t)
			r.at(x.now)
			// One in every minute from the day before on.
			for at := x.midnight.Add(-3 * time.Hour); at.Before(x.now); at = at.Add(time.Minute) {
				s.put(at, "answered", 1)
			}
			p, err := r.b.Join(nil, access.Everything(), 25, x.midnight.Location())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			c := r.counts(p)
			want := uint64(x.now.Sub(x.midnight) / time.Minute)
			if !c.TodayFrom.Equal(x.midnight) || c.Today == nil || *c.Today != want {
				t.Errorf("today from %s: %v, want %d", c.TodayFrom, c.Today, want)
			}
			if sum(c.Minutes.Answered) != Minutes-1 { // the current one has none
				t.Errorf("last hour: %v", c.Minutes.Answered)
			}
		})
	}
}

// Requirements: 005/FR-010
func TestLastHour(t *testing.T) {
	r, s := counted(t)
	s.put(t0.Add(-59*time.Minute), "answered", 5)
	s.put(t0.Add(-60*time.Minute), "answered", 100) // before the chart
	s.put(t0.Add(-2*time.Minute), "answered", 7)
	s.put(t0.Add(-2*time.Minute), "failed", 2)
	s.put(t0.Add(-2*time.Minute), "cancelled", 3)
	s.put(t0.Add(-2*time.Minute), "dropped", 1)
	s.put(t0.Add(-2*time.Minute), "evicted", 1)
	r.call("now", 0)
	r.call("before", -125)
	r.call("yesterday", -20*3600)
	p := r.join("from:nobody", access.Everything(), 25)
	c := r.counts(p)
	m := c.Minutes
	if !m.From.Equal(t0.Truncate(time.Minute).Add(-59*time.Minute)) || m.Answered[0] != 5 || m.Answered[57] != 7 || m.Failed[57] != 2 || m.Cancelled[57] != 3 || m.Other[57] != 2 {
		t.Errorf("%+v", m)
	}
	if m.InProgress[59] != 1 || m.InProgress[57] != 1 || sum(m.InProgress) != 2 {
		t.Errorf("in progress, whatever the filter: %v", m.InProgress)
	}
	if *c.Today != 119+2 || c.Reason != nil || !c.AsOf.Equal(t0) {
		t.Errorf("%+v, %d today", c, *c.Today)
	}
}

// Requirements: 005/FR-010, 005/FR-029
func TestLastWeek(t *testing.T) {
	r, s := counted(t)
	before := t0.AddDate(0, 0, -7)
	s.oldest = before.AddDate(0, 0, -1)
	s.put(before, "answered", 4)
	s.put(before, "failed", 5)
	s.put(before.Add(5*time.Minute), "answered", 6)
	p := r.join("", access.Everything(), 25)
	if c := r.counts(p); c.LastWeek[59] != 9 || sum(c.LastWeek) != 9 {
		t.Errorf("%v", c.LastWeek)
	}
	r.at(t0.Add(5 * time.Minute))
	if c := r.counts(p); c.LastWeek[59] != 6 || c.LastWeek[54] != 9 {
		t.Errorf("five minutes later: %v", c.LastWeek)
	}
	s.mu.Lock()
	s.oldest = t0.AddDate(0, 0, -1)
	s.mu.Unlock()
	r.at(t0.Add(20 * time.Minute))
	if c := r.counts(p); c.LastWeek != nil || c.Today == nil || c.Reason != nil {
		t.Errorf("not stored is not zero: %+v", c)
	}

	// The same hour of the clock, which was changed in between.
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	r, s = counted(t)
	r.at(time.Date(2027, 3, 30, 10, 0, 30, 0, madrid))
	s.put(time.Date(2027, 3, 23, 10, 0, 0, 0, madrid), "answered", 3)
	if p, err = r.b.Join(nil, access.Everything(), 25, madrid); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if c := r.counts(p); c.LastWeek[59] != 3 {
		t.Errorf("after the clock was changed: %v", c.LastWeek)
	}
}

// Requirements: 005/FR-030
func TestFinishedHoursAreReadOnce(t *testing.T) {
	r, s := counted(t)
	old := t0.Truncate(time.Hour).Add(-5 * time.Hour)
	s.put(old, "answered", 10)
	a, b := r.join("", access.Everything(), 25), r.join("from:1", access.Everything(), 50)
	if c := r.counts(a); *c.Today != 10 {
		t.Fatalf("%d", *c.Today)
	}
	if r.next(b)["counts"] == "" || s.reads() != 3 {
		t.Errorf("%d reads for two panels of one scope and zone", s.reads())
	}
	r.step()
	if s.reads() != 3 {
		t.Error("read again within the minute")
	}
	s.put(old, "answered", 1) // a correction
	first := s.reads()
	for i := 1; i <= 14; i++ {
		r.at(t0.Add(time.Duration(i) * time.Minute))
		if c := r.counts(a); *c.Today != 10 {
			t.Fatalf("minute %d: %d", i, *c.Today)
		}
	}
	if n := s.reads() - first; n != 14 {
		t.Errorf("%d reads in 14 minutes", n)
	}
	r.at(t0.Add(15 * time.Minute))
	if c := r.counts(a); *c.Today != 11 {
		t.Errorf("the correction does not appear: %d", *c.Today)
	}
	other := r.join("", only(t, "node-a"), 25)
	n := s.reads()
	r.counts(other)
	if s.reads() != n+3 {
		t.Error("another scope is read on its own")
	}
	if i := slices.IndexFunc(s.asked, func(q search.CountRequest) bool { return !q.Identity.Scope.All() }); i != n {
		t.Errorf("the scope of what is read: %d", i)
	}
}

// Requirements: 005/FR-029, 005/FR-030
func TestStorageThatDoesNotAnswer(t *testing.T) {
	r, s := counted(t)
	s.err = errcode.New(errcode.SearchNoProgress)
	r.call("1", 0)
	p := r.join("", access.Everything(), 25)
	c := r.counts(p)
	if c.Today != nil || c.LastWeek != nil || c.Minutes.Answered != nil || c.Reason == nil || *c.Reason != "AZ-1309" {
		t.Errorf("%+v", c)
	}
	if c.Minutes.InProgress[59] != 1 {
		t.Error("the calls in progress do not need the storage")
	}
	r.call("2", 1)
	r.step()
	if u := r.read(r.next(p)["update"]); u.Total != 2 {
		t.Errorf("the list goes on: %+v", u)
	}
	s.mu.Lock()
	s.err = nil
	s.mu.Unlock()
	r.at(t0.Add(time.Minute))
	if c = r.counts(p); c.Reason != nil || c.Today == nil {
		t.Errorf("it answers again: %+v", c)
	}
	n := s.reads()
	r.pressed = true
	r.at(t0.Add(3 * time.Minute))
	r.b.step(r.clk.Now())
	r.b.reads.Wait()
	if s.reads() != n {
		t.Error("read under pressure")
	}
}

// Requirements: 005/FR-030
func TestLook(t *testing.T) {
	r, s := counted(t)
	s.put(t0.Add(-time.Minute), "answered", 2)
	r.call("1", 0)
	r.call("2", 1, on("node-b"), from("5550002"))
	x := r.b.Look(t.Context(), parse(t, "from:5550002"), access.Everything(), 25, time.UTC)
	if len(x.Rows) != 1 || x.Total != 1 || x.Active != 2 || len(x.Nodes) != 2 || x.Nodes[1].Active != 1 || x.Counts == nil || *x.Counts.Today != 4 {
		t.Errorf("%+v", x)
	}
	n := s.reads()
	r.b.Look(t.Context(), nil, access.Everything(), 25, time.UTC)
	if s.reads() != n {
		t.Error("read again within the minute")
	}
	zones := []string{"UTC", "Europe/Madrid", "Asia/Kolkata", "America/Lima"}
	for i := range 2 * maxSums {
		z, err := time.LoadLocation(zones[i%4])
		if err != nil {
			t.Fatal(err)
		}
		r.b.Look(t.Context(), nil, only(t, "node-a", time.Duration(i).String()), 25, z)
	}
	if len(r.b.sums) > maxSums {
		t.Errorf("%d sums in memory", len(r.b.sums))
	}
}

// Requirements: 005/FR-010
func TestCallsThatAreNotStoredYet(t *testing.T) {
	r, s := counted(t)
	now := r.clk.Now()
	s.put(now.Add(-5*time.Minute), "answered", 2)
	r.pending = func(_ access.Scope, add func(time.Time, string, uint64)) {
		add(now.Truncate(time.Minute), "failed", 3)
		add(now.Add(-48*time.Hour).Truncate(time.Minute), "answered", 9)
	}
	p, err := r.b.Join(nil, access.Everything(), 25, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := r.counts(p)
	if *c.Today != 5 || c.Minutes.Failed[Minutes-1] != 3 || sum(c.Minutes.Answered) != 2 {
		t.Errorf("today %d, %v", *c.Today, c.Minutes)
	}
}
