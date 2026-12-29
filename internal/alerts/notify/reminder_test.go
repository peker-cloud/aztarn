// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
)

// Only a sender that takes reminders gets them, and they never replace a
// change.
//
// Requirements: 009/FR-031
func TestReminder(t *testing.T) {
	s, plain := &target{}, &target{}
	inTime(t, map[string]Sender{"chat": reminded{s}, "noc": plain}, func(r *rig) {
		r.change("a", alerts.EventStarted, "chat", "noc")
		r.after(0)
		n := alerts.Notice{Alert: alerts.Alert{ID: "a", RemindedAt: time.Now()}, Change: 1, Event: alerts.EventReminder}
		r.hub.Notify("chat", "a", &n)
		r.hub.Notify("noc", "a", &n)
		r.after(0)
		want(t, "chat", s.heard(), "a 1 started, a 1 reminder")
		want(t, "noc", plain.heard(), "a 1 started")
		if s.ids[0] == s.ids[1] {
			t.Error("the reminder has the identifier of the start")
		}
		// What waits is newer.
		s.set(func() { s.takes = time.Second })
		r.change("b", alerts.EventStarted, "chat")
		r.after(0)
		r.change("a", alerts.EventEnded, "chat")
		r.hub.Notify("chat", "a", &n)
		r.after(5 * time.Second)
		want(t, "chat", s.heard(), "b 1 started, a 2 ended")
	})
}
