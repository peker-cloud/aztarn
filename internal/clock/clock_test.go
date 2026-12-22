// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clock

import (
	"slices"
	"testing"
	"time"
)

var epoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func TestRealClockMovesForward(t *testing.T) {
	c := Real()
	a := c.Now()
	tm := c.NewTimer(time.Millisecond)
	<-tm.C()
	if !c.Now().After(a) {
		t.Error("real time did not move")
	}
	done := make(chan struct{})
	c.AfterFunc(time.Millisecond, func() { close(done) })
	<-done
	tk := c.NewTicker(time.Millisecond)
	<-tk.C()
	tk.Stop()
}

// Requirements: 012/FR-003
func TestFakeClockMovesOnlyThroughAdvance(t *testing.T) {
	f := NewFake(epoch)
	if !f.Now().Equal(epoch) {
		t.Fatalf("Now = %v", f.Now())
	}
	tm := f.NewTimer(10 * time.Second)
	select {
	case <-tm.C():
		t.Fatal("timer fired before Advance")
	default:
	}
	f.Advance(9 * time.Second)
	select {
	case <-tm.C():
		t.Fatal("timer fired early")
	default:
	}
	f.Advance(time.Second)
	select {
	case got := <-tm.C():
		if !got.Equal(epoch.Add(10 * time.Second)) {
			t.Errorf("fired with %v", got)
		}
	default:
		t.Fatal("timer did not fire at its deadline")
	}
	if !f.Now().Equal(epoch.Add(10 * time.Second)) {
		t.Errorf("Now = %v", f.Now())
	}
}

// Requirements: 012/FR-003
func TestFakeClockFiresInDeadlineOrder(t *testing.T) {
	f := NewFake(epoch)
	var order []string
	f.AfterFunc(3*time.Second, func() { order = append(order, "c") })
	f.AfterFunc(1*time.Second, func() { order = append(order, "a") })
	f.AfterFunc(2*time.Second, func() { order = append(order, "b1") })
	f.AfterFunc(2*time.Second, func() { order = append(order, "b2") }) // same deadline: creation order
	stopped := f.AfterFunc(2*time.Second, func() { order = append(order, "never") })
	if !stopped.Stop() {
		t.Error("Stop on a pending timer returned false")
	}
	f.Advance(5 * time.Second)
	if want := []string{"a", "b1", "b2", "c"}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
}

func TestFakeAfterFuncSeesItsDeadlineAsNow(t *testing.T) {
	f := NewFake(epoch)
	var seen time.Time
	f.AfterFunc(2*time.Second, func() { seen = f.Now() })
	f.Advance(time.Minute)
	if !seen.Equal(epoch.Add(2 * time.Second)) {
		t.Errorf("callback saw %v", seen)
	}
	// A timer scheduled from a callback within the advanced window fires too.
	var chained bool
	f.AfterFunc(time.Second, func() { f.AfterFunc(time.Second, func() { chained = true }) })
	f.Advance(3 * time.Second)
	if !chained {
		t.Error("timer created inside a callback did not fire")
	}
}

func TestFakeTickerTicksAndDropsWhenNotDrained(t *testing.T) {
	f := NewFake(epoch)
	tk := f.NewTicker(time.Second)
	f.Advance(time.Second)
	if got := <-tk.C(); !got.Equal(epoch.Add(time.Second)) {
		t.Errorf("first tick at %v", got)
	}
	f.Advance(5 * time.Second) // channel holds one tick, like time.Ticker
	if got := <-tk.C(); !got.Equal(epoch.Add(2 * time.Second)) {
		t.Errorf("buffered tick at %v", got)
	}
	select {
	case <-tk.C():
		t.Error("ticker buffered more than one tick")
	default:
	}
	tk.Reset(10 * time.Second)
	f.Advance(9 * time.Second)
	select {
	case <-tk.C():
		t.Error("tick before the new period")
	default:
	}
	tk.Stop()
	f.Advance(time.Hour)
	select {
	case <-tk.C():
		t.Error("tick after Stop")
	default:
	}
}

func TestFakeTimerReset(t *testing.T) {
	f := NewFake(epoch)
	tm := f.NewTimer(time.Second)
	if !tm.Reset(5 * time.Second) {
		t.Error("Reset on an active timer returned false")
	}
	f.Advance(4 * time.Second)
	select {
	case <-tm.C():
		t.Fatal("fired at the old deadline")
	default:
	}
	f.Advance(time.Second)
	<-tm.C()
	if tm.Stop() {
		t.Error("Stop on a fired timer returned true")
	}
	if f.Pending() != 0 {
		t.Errorf("%d timers pending", f.Pending())
	}
}

func TestFakeAdvanceTo(t *testing.T) {
	f := NewFake(epoch)
	fired := false
	f.AfterFunc(time.Hour, func() { fired = true })
	f.AdvanceTo(epoch.Add(time.Hour))
	if !fired {
		t.Error("AdvanceTo did not fire the timer")
	}
	f.AdvanceTo(epoch) // never goes back
	if !f.Now().Equal(epoch.Add(time.Hour)) {
		t.Error("AdvanceTo moved time backwards")
	}
}
