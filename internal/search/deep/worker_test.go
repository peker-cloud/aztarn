// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"google.golang.org/protobuf/proto"
)

// Requirements: 004/FR-006, 004/FR-007
func TestFind(t *testing.T) {
	r := newRig(t)
	var want []writeq.UUID
	for i := range 900 {
		text := "other"
		at := start.Add(-time.Second - time.Duration(i)*90*time.Second)
		if i%100 == 7 {
			text = "7731"
		}
		id := r.db.add(t, i, at, "edge-a", text)
		if i%100 == 7 {
			want = append(want, id)
		}
	}
	late := r.db.rows[50].UUID
	r.db.addLate(t, late, start, "7731 late")
	want = slices.Insert(want, 1, late)

	j := r.finish(r.create(token("a"), lastDay("7731")).ID)
	if j.State != Finished || j.Reason != "" || !j.Progress.CompleteFrom.Equal(j.From) || j.Progress.Calls != 900 || j.Progress.Bytes == 0 || len(j.Skipped) != 0 {
		t.Fatalf("%+v", j.Job)
	}
	found := r.matches(token("a"), j.ID)
	var got []writeq.UUID
	for _, m := range found {
		got = append(got, m.CallUUID)
	}
	if !slices.Equal(got, want) || j.Matches != len(want) {
		t.Fatalf("%v, want %v", got, want)
	}
	m := found[1]
	if !m.Late || m.Hop != 2 || m.Node != "edge-b" || m.Message != "INVITE" || !m.CapturedAt.Equal(start) || m.Context != sip("7731 late") || m.Context[m.Offset:m.Offset+4] != "7731" || m.Encoding != "utf8" {
		t.Errorf("%+v", m)
	}
}

// A media key is neither found nor shown, whoever searches: the matches stay
// in files after a permission is gone (008 R-15).
//
// Requirements: 008/FR-010
func TestMediaKeysAreNotSearched(t *testing.T) {
	const secret = "WVNfX19zZW1jdGwgKCkgewkyMjA7fQp9CnVubGVz"
	r := newRig(t)
	r.db.add(t, 1, start.Add(-time.Minute), "edge-a", "7731\r\na=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:"+secret+"|2^20")
	who := token("a")
	for text, n := range map[string]int{secret: 0, secret[:8]: 0, "7731": 1, "inline:": 1, "AES_CM_128": 1} {
		j := r.finish(r.create(who, lastDay(text)).ID)
		found := r.matches(who, j.ID)
		if j.State != Finished || len(found) != n {
			t.Errorf("%q: %s, %d matches", text, j.State, len(found))
		}
		for _, m := range found {
			if strings.Contains(m.Context, secret[:8]) || !strings.Contains(m.Context, "inline:[hidden]|2^20") || !m.KeysHidden || m.Context[m.Offset:m.Offset+len(text)] != text {
				t.Errorf("%q: %+v", text, m)
			}
		}
	}
}

// Requirements: 004/FR-007
func TestSkipped(t *testing.T) {
	r := newRig(t)
	yesterday := start.Add(-24 * time.Hour)
	for i := range 6 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "7731")
	}
	r.db.add(t, 10, yesterday.Add(time.Minute), "edge-a", "7731")
	r.db.addLate(t, callID(10), start, "7731")
	r.db.blocks[callID(1)][0].Block.Data = nil
	r.db.blocks[callID(2)][0].Block.Data = []byte{1, 2, 3}
	newer, err := proto.Marshal(&callv1.CallDetail{Schema: 99}) // without the text: it is not left out unseen
	if err != nil {
		t.Fatal(err)
	}
	r.db.blocks[callID(3)][0].Block = encoder(t).Compress(99, newer)
	r.db.blocks[callID(4)] = nil
	r.db.dropped["detail "+storage.DateOf(yesterday).String()] = true
	j := r.finish(r.create(token("a"), lastDay("7731")).ID)
	// A stored day without the block of a call: it was dropped in between.
	want := map[string]int64{SkipTooLarge: 1, SkipUnreadable: 2, SkipDropped: 1, SkipExpired: 1}
	if j.State != Finished || !maps.Equal(j.Skipped, want) || j.Progress.Calls != 7 || j.Matches != 3 {
		t.Errorf("%+v", j.Job)
	}
}

// A day whose calls are dropped before they were listed.
//
// Requirements: 004/FR-007
func TestDayDropped(t *testing.T) {
	r := newRig(t)
	r.db.perCall = 5 * time.Millisecond
	yesterday := storage.DateOf(start.Add(-24 * time.Hour))
	for i := range 1000 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*80*time.Second), "edge-a", "7731")
	}
	id := r.create(token("a"), lastDay("7731")).ID
	r.turn()
	r.db.dropped["call "+yesterday.String()] = true
	r.clk.Advance(daysEvery)
	if j := r.finish(id); j.State != Finished || !slices.Equal(j.DroppedDays, []storage.Date{yesterday}) {
		t.Errorf("%+v", j.Job)
	}
}

// Requirements: 004/FR-007
func TestShare(t *testing.T) {
	for _, tc := range []struct {
		share   float64
		workers int
		jobs    int
		perCall time.Duration
	}{
		{0.5, 1, 1, time.Millisecond},
		{0.5, 1, 2, 3 * time.Millisecond},
		{0.05, 1, 1, time.Millisecond},
		{0.5, 1, 1, 900 * time.Millisecond}, // one call takes longer than a turn
	} {
		t.Run(fmt.Sprintf("%v of a processor, %d jobs, %s", tc.share, tc.jobs, tc.perCall), func(t *testing.T) {
			r := newRig(t)
			r.cfg.CPUCores = tc.share
			r.db.perCall = tc.perCall
			for i := range 1000 {
				r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "other")
			}
			var ids []string
			for i := range tc.jobs {
				ids = append(ids, r.create(token(fmt.Sprint(i)), lastDay("7731")).ID)
			}
			// The time in which it works, turn by turn.
			type span struct{ from, to time.Time }
			var spans []span
			for r.clk.Now().Sub(start) < 2*time.Minute {
				from := r.clk.Now()
				wait, worked := r.step(t.Context(), 0, &r.pace[0])
				if !worked {
					break
				}
				spans = append(spans, span{from, r.clk.Now()})
				r.clk.Advance(wait)
			}
			// A batch that takes longer than its share of 10 s cannot be cut.
			most := time.Duration(tc.share * float64(paceWindow))
			total := time.Duration(0)
			for _, s := range spans {
				most = max(most, s.to.Sub(s.from))
				total += s.to.Sub(s.from)
			}
			for _, s := range spans {
				busy := time.Duration(0)
				for _, x := range spans {
					if from := s.to.Add(-paceWindow); x.to.After(from) && !x.to.After(s.to) {
						busy += x.to.Sub(maxTime(x.from, from))
					}
				}
				if busy > most {
					t.Fatalf("busy %s in the 10 s before %s", busy, s.to.Sub(start))
				}
			}
			if all := r.clk.Now().Sub(start); len(spans) > 5 && total < time.Duration(0.6*tc.share*float64(all)) {
				t.Errorf("busy only %s in %s", total, all)
			}
			if tc.jobs == 2 {
				a, b := r.job(ids[0]).Progress.Calls, r.job(ids[1]).Progress.Calls
				if a == 0 || b == 0 || a > 2*b+400 || b > 2*a+400 {
					t.Errorf("%d and %d calls", a, b)
				}
			}
		})
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// Requirements: 004/FR-007
func TestReadRate(t *testing.T) {
	r := newRig(t)
	r.cfg.ReadRate = 1 << 20
	for i := range 400 {
		id := r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "other")
		r.db.blocks[id][0].Block.Data = []byte(strings.Repeat("x", 100<<10)) // not readable, but it counts
	}
	j := r.finish(r.create(token("a"), lastDay("7731")).ID)
	took := r.clk.Now().Sub(start)
	if want := time.Duration(float64(j.Progress.Bytes) / (1 << 20) * float64(time.Second)); j.Progress.Bytes < 400*100<<10 || took < want*9/10 {
		t.Errorf("%d bytes in %s", j.Progress.Bytes, took)
	}
}

// Requirements: 004/FR-023
func TestPause(t *testing.T) {
	r := newRig(t)
	r.db.perCall = 10 * time.Millisecond
	for i := range 1000 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "other")
	}
	j := r.job(r.create(token("a"), lastDay("7731")).ID)
	r.turn()
	expect := func(what string, s State, reason string) {
		t.Helper()
		if j.State != s || j.Reason != reason {
			t.Fatalf("%s: %s %q, want %s %q", what, j.State, j.Reason, s, reason)
		}
	}
	expect("no pressure", Running, "")
	r.pressure.Fill = 0.11
	if r.turn() {
		t.Fatal("it works under pressure")
	}
	expect("queue", Paused, ReasonWriteQueue)
	if n := r.Counts()[Paused]; n != 1 {
		t.Errorf("%d paused", n)
	}
	r.pressure.Fill = 0.06 // not below half yet
	for range 20 {
		r.turn()
	}
	expect("above half", Paused, ReasonWriteQueue)
	r.pressure.Fill = 0.05
	for range 10 {
		r.turn()
	}
	expect("not calm for long enough", Paused, ReasonWriteQueue)
	r.turn()
	r.turn()
	expect("calm", Running, "")
	ran := j.ran
	r.pressure.Dropped = 5
	r.turn()
	at := r.clk.Now()
	expect("drops", Paused, ReasonDrops)
	for j.State == Paused {
		r.turn()
	}
	if d := r.clk.Now().Sub(at); d < dropsFor || d > dropsFor+calmFor+5*time.Second {
		t.Errorf("paused for %s after a drop", d)
	}
	if j.ran-ran > 5*time.Second {
		t.Errorf("the pause counts as time running: %s", j.ran-ran)
	}
	// A pause does not last for ever.
	r.pressure.Fill = 1
	r.turn()
	for range 24 * 60 {
		r.clk.Advance(time.Minute)
		r.turn()
	}
	r.turn()
	expect("a day later", Stopped, ReasonPause)
}

// Requirements: 004/FR-007
func TestLimits(t *testing.T) {
	r := newRig(t)
	for i := range 1000 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "7731")
	}
	r.cfg.MaxResults = 250
	j := r.finish(r.create(token("a"), lastDay("7731")).ID)
	if j.State != Stopped || j.Reason != ReasonResults || j.Matches != 250 || !j.Progress.CompleteFrom.After(r.db.rows[250].FirstAt) || j.Progress.CompleteFrom.After(r.db.rows[248].FirstAt) {
		t.Errorf("%+v", j.Job)
	}
	r.cfg.MaxResults, r.cfg.MaxDuration, r.db.perCall = 10000, config.Duration(time.Minute), 200*time.Millisecond
	begin := r.clk.Now()
	j = r.finish(r.create(token("a"), lastDay("7731")).ID)
	if d := r.clk.Now().Sub(begin); j.State != Stopped || j.Reason != ReasonDuration || j.Matches == 0 || d < time.Minute || d > 3*time.Minute {
		t.Errorf("%s after %s with %d matches", j.Reason, d, j.Matches)
	}
}

// Requirements: 004/FR-007
func TestStorageErrors(t *testing.T) {
	r := newRig(t)
	r.db.add(t, 1, start.Add(-time.Hour), "edge-a", "7731")
	id := r.create(token("a"), lastDay("7731")).ID
	r.db.err = storage.ErrUnavailable
	for range 3 {
		r.turn()
	}
	r.db.err = nil
	if j := r.finish(id); j.State != Finished || j.Matches != 1 {
		t.Errorf("after a short failure: %+v", j.Job)
	}
	r.db.err = storage.ErrUnavailable
	if j := r.finish(r.create(token("a"), lastDay("7731")).ID); j.State != Failed || j.Reason != ReasonStorage {
		t.Errorf("%+v", j.Job)
	}
	// A search that takes too long is cut into shorter ones, and the times
	// grow again.
	r.db.err = nil
	r.db.timeouts = func(q storage.SearchStep) bool { return q.To.Sub(q.From) > 5*time.Minute }
	r.db.steps = nil
	if j := r.finish(r.create(token("a"), lastDay("7731")).ID); j.State != Finished || j.Matches != 1 {
		t.Errorf("%+v", j.Job)
	}
	if slices.Max(r.db.steps) <= 5*time.Minute || len(r.db.steps) < 100 {
		t.Errorf("%d steps", len(r.db.steps))
	}
}

// A cancelled job ends at once and its read within a second, with the real
// worker.
//
// Requirements: 004/FR-008
func TestCancelRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := limits()
		db := &calls{clk: clock.Real(), blocks: map[writeq.UUID][]storage.DetailBlock{}, dropped: map[string]bool{}}
		db.add(t, 1, time.Now().Add(-time.Minute), "edge-a", "7731")
		reading, ended := make(chan struct{}, 1), time.Time{}
		db.onRead = func(ctx context.Context) {
			reading <- struct{}{}
			<-ctx.Done()
			ended = time.Now()
		}
		m, err := Open(options(t, db, clock.Real(), &cfg, func() Pressure { return Pressure{} }))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { m.Run(ctx); close(done) }()
		j, err := m.Create(token("a"), lastDay("7731"), nil)
		if err != nil {
			t.Fatal(err)
		}
		<-reading
		asked := time.Now()
		if got, err := m.Cancel(token("a"), j.ID); err != nil || got.State != Cancelled || got.Reason != ReasonRequest {
			t.Errorf("%+v %v", got, err)
		}
		synctest.Wait()
		if d := ended.Sub(asked); ended.IsZero() || d > time.Second {
			t.Errorf("the read ended after %s", d)
		}
		time.Sleep(5 * time.Second) //aztarn:allow-sleep the time of the bubble
		db.mu.Lock()
		if db.released == 0 {
			t.Error("the connections stay without a job")
		}
		db.mu.Unlock()

		// The end of the program interrupts the next one.
		j, err = m.Create(token("a"), lastDay("7731"), nil)
		if err != nil {
			t.Fatal(err)
		}
		<-reading
		cancel()
		<-done
		if got, _ := m.Get(token("a"), j.ID); got.State != Interrupted {
			t.Errorf("%s at the end", got.State)
		}
	})
}
