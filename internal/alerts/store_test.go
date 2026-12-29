// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// A file that cannot be read is kept beside, and the engine begins without
// alerts.
//
// Requirements: 009/FR-015, 009/FR-027
func TestUnreadableState(t *testing.T) {
	for _, text := range []string{"", "{", `{"format": 2}`, `{"format": 1, "alerts": [null]}`, `{"format": 1, "alerts": [{"id": "x", "severity": "high"}]}`} {
		l := newLab(t)
		path := filepath.Join(l.o.Dir, FileState)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		l.start()
		names, _ := filepath.Glob(path + ".unreadable-*")
		if len(names) != 1 {
			t.Fatalf("%q: kept %q", text, names)
		}
		if b, _ := os.ReadFile(names[0]); string(b) != text {
			t.Errorf("%q: kept %q", text, b)
		}
		if len(l.events) != 1 || l.events[0].Type != observe.EventAlertStateUnreadable || l.events[0].Subject != filepath.Base(names[0]) || len(l.e.Alerts()) != 0 {
			t.Errorf("%q: %+v", text, l.events)
		}
	}
}

// All the alerts that there can be are written and read, and the file is
// written once at most for each evaluation.
//
// Requirements: 009/FR-015, 009/FR-027
func TestWholeState(t *testing.T) {
	l := newLab(t)
	writes := 0
	var fail error
	l.o.Write = func(dir, name string, data []byte) error {
		if fail != nil {
			return fail
		}
		writes++
		return state.WriteAtomic(dir, name, data)
	}
	l.start()
	def := oneWayRule()
	l.rules(def)
	measures := l.set.Document().Alerts.Rules[0].Measures()
	for i := range MaxActive {
		v := Value{Value: 4, Unit: "%", Calls: 100, Matching: 4, At: noon}
		a := &Alert{
			ID: newID(), Rule: l.set.Document().Alerts.Rules[0].ID, RuleName: strings.Repeat("r", 100), Note: strings.Repeat("n", 500), Type: def.Type, Object: Object{Kind: definitions.ByTrunk, Name: fmt.Sprintf("carrier-%04d", i)},
			State: StateFiring, Severity: "warning", HighestSeverity: "warning", StartedAt: noon, ConditionSince: noon, RemindedAt: noon, Change: 1, Measures: measures, First: &v, Highest: &v, Last: &v,
		}
		for j := range 16 {
			a.delivered(Delivery{Destination: fmt.Sprintf("destination-%02d", j), Severity: "warning", Change: 1, Event: EventStarted, At: noon, Result: Delivered, Attempts: 1})
		}
		l.e.alerts[a.ID] = a
	}
	l.e.dirty = true
	begin := time.Now()
	l.e.commit()
	t.Logf("written in %v", time.Since(begin))
	info, err := os.Stat(filepath.Join(l.o.Dir, FileState))
	if err != nil || writes != 1 {
		t.Fatal(err, writes)
	}
	t.Logf("%d bytes for each alert", info.Size()/MaxActive)
	was := l.e.Alerts()
	other := New(l.o)
	if got := other.Alerts(); len(got) != MaxActive || !slices.EqualFunc(got, was, func(a, b Alert) bool { return a.ID == b.ID && len(a.Sent) == 16 && a.Last.Value == b.Last.Value }) {
		t.Errorf("%d alerts are read", len(got))
	}

	// What could not be written is written later, and the engine goes on.
	fail = errors.New("the disk is full")
	l.e.dirty = true
	l.e.commit()
	fail, writes = nil, 0
	l.look() // all of them end: their trunks do not exist
	if writes != 1 || len(l.e.Alerts()) != 0 || len(l.kept) != MaxActive {
		t.Errorf("%d writes, %d alerts, %d in the history", writes, len(l.e.Alerts()), len(l.kept))
	}
	l.look()
	l.look()
	if writes != 1 {
		t.Errorf("%d writes without changes", writes)
	}
}

// Requirements: 009/FR-004
func TestDeliveriesAreBounded(t *testing.T) {
	a := &Alert{}
	for i := range MaxDeliveries + 7 {
		a.delivered(Delivery{Destination: "noc", Change: i, Result: Delivered})
	}
	if len(a.Deliveries) != MaxDeliveries || a.MoreDeliveries != 7 || a.Sent["noc"].Change != MaxDeliveries+6 {
		t.Errorf("%d, %d more, %+v", len(a.Deliveries), a.MoreDeliveries, a.Sent)
	}
}
