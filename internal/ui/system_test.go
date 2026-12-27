// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui"
)

// Requirements: 005/FR-016
func TestSystem(t *testing.T) {
	s := open(t)
	_, secret := s.Token("admin", nil)
	cookie := s.signIn(secret, false)
	s.Events.Add(observe.Event{Type: observe.EventClockOffset, Subject: "edge-a", Value: 812.4, Threshold: 500, Unit: "ms"})
	s.Events.Add(observe.Event{Type: observe.EventNodeReplaced, Subject: "edge-b", Value: 1})
	page := s.see("/system", cookie)
	if page.status != 200 {
		t.Fatal(page.status)
	}
	for id, want := range map[string][]string{
		"collector": {"Ready", "Calls in progress0 of ", "0 connected of 0 enrolled; 0 revoked", "Write queue0 B of 256 MiB", "Valid API tokens1", "1 of people, 0 of monitoring screens"},
		"storage":   {"Accepts writes", "sqlite", "Days with messages of calls", "Last maintenance"},
		"events":    {"Clock offset of a node above its threshold", "edge-a", "812.4 ms", "500.0 ms", "AZ-1170", "A new session of a node replaced the one it had", "AZ-1180"},
	} {
		for _, x := range want {
			if got := page.one(id); !strings.Contains(got, x) {
				t.Errorf("%s: no %q in %q", id, x, got)
			}
		}
	}
}

// Every value of the status view has a text.
//
// Requirements: 005/FR-005, 005/FR-016
func TestSystemNames(t *testing.T) {
	failing, states, days, events := ui.SystemNames()
	for _, x := range observe.EventTypes {
		if events[string(x)] == "" {
			t.Errorf("no text for the event %s", x)
		}
	}
	for _, x := range storage.DayTypes {
		if days[string(x)] == "" {
			t.Errorf("no text for days of %s", x)
		}
	}
	if len(events) != len(observe.EventTypes) || len(days) != len(storage.DayTypes) || len(failing) != 4 || len(states) != 3 {
		t.Error("texts of values that do not exist")
	}
}

// Requirements: 005/FR-016, 005/FR-022
func TestNotices(t *testing.T) {
	s := open(t)
	_, secret := s.Token("admin", nil)
	_, viewer := s.Token("viewer", []access.Permission{access.ViewCalls})
	_, limited := s.Token("limited", nil, "edge-a")
	person, screen := s.signIn(secret, false), s.signIn(secret, true)
	others := map[string]string{"a viewer": s.signIn(viewer, false), "limited to a node": s.signIn(limited, false), "a monitoring screen": screen}
	const says = "Data was dropped"
	if strings.Contains(s.see("/live", person).body, says) {
		t.Error("a notice of nothing")
	}
	s.Events.Add(observe.Event{Type: observe.EventClockOffset, Subject: "edge-a", Unit: "ms"})
	if strings.Contains(s.see("/live", person).body, says) {
		t.Error("another event is not dropped data")
	}
	s.Events.Add(observe.Event{Type: observe.EventWriteQueueFull, Subject: "writeq", Value: 2, Threshold: 1, Unit: "bytes"})
	s.Events.Add(observe.Event{Type: observe.EventCapReached, Subject: "limits.active_calls", Value: 2, Threshold: 1, Unit: "items"})
	for _, path := range []string{"/live", "/search", "/nodes", "/deep-searches"} {
		if body := s.see(path, person).body; !strings.Contains(body, says) || !strings.Contains(body, "Events: 2,") || !strings.Contains(body, `href="/system#events"`) {
			t.Errorf("%s: no notice", path)
		}
	}
	for who, cookie := range others {
		if body := s.see("/live", cookie).body; strings.Contains(body, says) || strings.Contains(body, "/system") {
			t.Errorf("%s sees it", who)
		}
	}
	s.Clock.Forward(25 * time.Hour)
	if strings.Contains(s.see("/live", person).body, says) {
		t.Error("the notice stays")
	}
}

// The limit that paused the writes is in the notice and in the page.
//
// Requirements: 005/FR-016
func TestPausedStorage(t *testing.T) {
	s := &site{Rig: webrig.Start(t, "../../testdata/golden", func(c *config.Config) { c.Storage.Disk.MaxBytes = 1 }), t: t}
	s.with()
	_, secret := s.Token("admin", nil)
	cookie := s.signIn(secret, false)
	s.Until("the pause", func() bool { return s.Notices().Storage == "paused" })
	body := s.see("/search", cookie).body
	if !strings.Contains(body, "Writes to the storage are paused: it has ") || !strings.Contains(body, "the limit is 1 B") || !strings.Contains(body, `href="/system#storage"`) {
		t.Error("no notice of the pause")
	}
	page := s.see("/system", cookie)
	if got := page.one("storage"); !strings.Contains(got, "Writes paused") {
		t.Errorf("the page has %q", got)
	}
	if got := page.fact("ready"); !strings.Contains(got, "the writes to the storage are paused") {
		t.Errorf("ready: %q", got)
	}
}
