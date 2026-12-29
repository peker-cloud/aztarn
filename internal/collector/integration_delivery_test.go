// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/alerts/notify/alertmanager"
	"github.com/peker-cloud/aztarn/internal/alerts/notify/webhook"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

// delivery is an engine with real destinations, which can restart.
type delivery struct {
	t       *testing.T
	clk     *clock.Fake
	dir     string
	calls   *quality.Collector
	set     *definitions.Set
	engine  *alerts.Engine
	hub     *notify.Hub
	noc     *receivers.Webhook
	chat    *receivers.Webhook // the one that is silent
	am      *receivers.Alertmanager
	changes map[string]int            // the last one of each alert, as the engine has it
	ended   map[string]bool           //
	heard   map[string]map[string]int // by destination and alert, the last change
	said    map[string]string         // by destination, alert and change, what it was
	uuid    uint32
}

func (d *delivery) start() {
	texts := notify.NewTexts("en")
	d.hub = notify.New(notify.Options{Clock: d.clk})
	keep := func(list []alerts.Alert) error {
		for i := range list {
			d.changes[list[i].ID], d.ended[list[i].ID] = list[i].Change, true
		}
		return nil
	}
	d.engine = alerts.New(alerts.Options{
		Dir: d.dir, Clock: d.clk, Write: state.WriteAtomic, Calls: d.calls, Values: storage.QueryValues, Definitions: func() *definitions.Set { return d.set }, Notify: d.hub, Keep: keep,
		Settings: alerts.Settings{Interval: 15 * time.Second, MaxBytes: 64 << 20, MaxPerRule: 100},
	})
	d.hub.Attach(d.engine)
	hook := func(name string, r *receivers.Webhook) notify.Spec {
		return notify.Spec{Name: name, Key: name, New: func() notify.Sender {
			return webhook.New(webhook.Options{URL: r.URL, Secrets: []string{alertSecret}, Texts: texts, Now: d.clk.Now})
		}}
	}
	d.hub.Configure([]notify.Spec{hook("noc", d.noc), hook("chat", d.chat), {Name: "am", Key: "am", New: func() notify.Sender {
		return alertmanager.New(alertmanager.Options{URLs: []string{d.am.URL}, Texts: texts, Now: d.clk.Now, Known: func() []alerts.Alert { return d.engine.Known("am") }})
	}}})
}

// hears reads what the webhooks got. The same change can come again, with the
// same content.
func (d *delivery) hears() {
	for name, r := range map[string]*receivers.Webhook{"noc": d.noc, "chat": d.chat} {
		for _, q := range r.Got() {
			var doc notify.Document
			if err := json.Unmarshal(q.Body, &doc); err != nil || !q.Signed {
				d.t.Fatalf("%v: %s", err, q.Body)
			}
			for i := range doc.Alerts {
				a := &doc.Alerts[i]
				key, what := fmt.Sprintf("%s %s %d", name, a.ID, a.Change), a.Event+" "+a.Severity
				if was, ok := d.said[key]; ok && was != what {
					d.t.Errorf("%s was %s and is %s", key, was, what)
				}
				d.said[key] = what
				if a.Change < d.heard[name][a.ID] {
					d.t.Errorf("%s got change %d after %d", name, a.Change, d.heard[name][a.ID])
				}
				d.heard[name][a.ID] = a.Change
			}
		}
	}
}

// firing is what Alertmanager must have.
func (d *delivery) firing() (out []string) {
	for _, a := range d.engine.Alerts() {
		out = append(out, a.RuleName+" "+a.Object.Name+" "+a.Severity)
	}
	slices.Sort(out)
	return out
}

func (d *delivery) knows(name string) bool {
	d.hears()
	list, active := d.engine.Alerts(), map[string]bool{}
	for i := range list {
		d.changes[list[i].ID], active[list[i].ID] = list[i].Change, true
	}
	for id, n := range d.changes {
		h, ok := d.heard[name][id]
		switch {
		case active[id] || d.ended[id] && ok:
			ok = h == n
		case ok: // it ended, and somebody was not told yet
			ok = strings.HasPrefix(d.said[fmt.Sprintf("%s %s %d", name, id, h)], alerts.EventEnded)
		default:
			ok = name == "chat"
		}
		if !ok {
			return false
		}
	}
	return true
}

// within waits until a destination knows everything. An answer that was lost
// is only asked for again when the clock goes on: it returns how long.
func (d *delivery) within(what string, most int, done func() bool) (seconds int) {
	d.t.Helper()
	for {
		for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) { //aztarn:allow-sleep the destination answers over a real connection
			if done() {
				return seconds
			}
		}
		if seconds++; seconds > most {
			d.t.Fatalf("at %s %s does not know everything: %v, it heard %v; firing %v, %v", d.clk.Now(), what, d.changes, d.heard[what], d.firing(), d.am.Firing())
		}
		d.clk.Advance(time.Second)
	}
}

// An hour of a destination that does not answer, with two restarts and an
// answer of another one that is lost now and then: the others hear each change
// at once, nobody hears a change as two, and the silent one gets the present
// state at the end. (SC-004, SC-005)
//
// Requirements: 009/FR-005, 009/FR-007, 009/FR-008, 009/FR-015
func TestSilentDestination(t *testing.T) {
	d := &delivery{
		t: t, clk: clock.NewFake(time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)), dir: t.TempDir(), noc: receivers.NewWebhook(alertSecret, false), chat: receivers.NewWebhook(alertSecret, false),
		changes: map[string]int{}, ended: map[string]bool{}, heard: map[string]map[string]int{"noc": {}, "chat": {}}, said: map[string]string{},
	}
	d.am = receivers.NewAlertmanager(d.clk.Now, false)
	d.noc.Now, d.chat.Now = d.clk.Now, d.clk.Now
	d.calls = quality.NewCollector(quality.Options{Push: func(writeq.Record) {}, Clock: d.clk})
	doc := definitions.Document{Format: definitions.Format}
	for i := range 6 {
		doc.Trunks = append(doc.Trunks, definitions.Trunk{Name: fmt.Sprintf("carrier-%d", i), Matches: []definitions.Match{{Network: fmt.Sprintf("192.0.2.1%d", i)}}})
	}
	rule := trunkRule(definitions.AlertMetric, definitions.AlertParameters{Metric: "one_way"}, 10)
	rule.ID, rule.Enabled, rule.Window, rule.MinimumCalls, rule.Critical, rule.Destinations = "00000000000000a1", true, 60, 5, new(60.0), []string{"noc", "chat", "am"}
	doc.Alerts.Rules = []definitions.AlertRule{rule}
	if err := definitions.Validate(&doc); err != nil {
		t.Fatal(err)
	}
	d.set = definitions.Compile(&doc)
	t.Cleanup(func() { d.noc.Close(); d.chat.CloseClientConnections(); d.chat.Close(); d.am.Close() })
	t.Cleanup(func() { d.hub.Close() }) // before
	d.start()

	var asked atomic.Int64
	d.noc.Answer(func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1)%4 == 0 { // it has the message, and its answer is lost
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	end := func(trunk string, oneWay bool) {
		d.uuid++
		at, class := d.clk.Now(), writeq.MediaBoth
		if oneWay {
			class = writeq.MediaOneWay
		}
		r := &writeq.CallRecord{
			UUID: writeq.UUID{byte(d.uuid >> 16), byte(d.uuid >> 8), byte(d.uuid)}, CallID: "call", CloseReason: "bye", FirstAt: at.Add(-31 * time.Second), LastAt: at, Nodes: []string{"edge-a"}, CountNode: new("edge-a"), Trunk: &trunk,
			AnswerAt: new(at.Add(-30 * time.Second)), SetupMS: new(int64(1000)), DurationMS: new(int64(30_000)), FinalStatus: new(200), MediaClass: &class, FindingRules: []string{},
		}
		d.calls.Call(r)
	}
	var slowest, spent time.Duration
	late := 0
	for step := range 4 * 75 {
		switch minute := step / 4; {
		case step == 4*5: // it takes messages and says nothing
			d.chat.Answer(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		case step == 4*20:
			d.chat.Answer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
		case step%4 == 0 && (minute == 30 || minute == 45): // a restart, with changes that nobody was told
			d.hub.Close()
			if err := d.engine.Save(); err != nil {
				t.Fatal(err)
			}
			d.start()
		case step == 4*65:
			d.chat.Answer(nil)
		}
		for i := range 6 {
			trunk := fmt.Sprintf("carrier-%d", i)
			of := 0 // one-way calls of 8
			switch (step/4 + 3*i) / 6 % 3 {
			case 1:
				of = 3
			case 2:
				of = 7
			}
			for n := range 8 {
				end(trunk, n < of && (i > 0 || step < 4*60)) // the first one ends well
			}
		}
		d.clk.Advance(15 * time.Second)
		began := time.Now()
		d.engine.Evaluate()
		took := time.Since(began)
		slowest, spent = max(slowest, took), spent+took
		late = max(late, d.within("noc", 3, func() bool { return d.knows("noc") }))
		d.within("am", 3, func() bool { return slices.Equal(d.am.Firing(), d.firing()) })
	}
	if len(d.changes) < 15 || len(d.ended) < 10 {
		t.Fatalf("only %d alerts, %d ended", len(d.changes), len(d.ended))
	}
	if slowest > 2*time.Second {
		t.Errorf("an evaluation waited %s", slowest)
	}
	// The silent one answers since ten minutes, which is longer than the
	// longest wait between two attempts.
	d.within("chat", 1, func() bool { return d.knows("chat") })
	missed := 0
	for id := range d.changes {
		if _, ok := d.heard["chat"][id]; !ok {
			missed++
		}
	}
	if missed == 0 {
		t.Error("it was told of alerts that began and ended while it was silent")
	}
	states := slices.Sorted(maps.Values(d.said))
	t.Logf("%d alerts, %d changes; %d were over before the silent destination answered; at most %d s after a lost answer; evaluation %s, at most %s", len(d.changes), len(states), missed, late, spent/300, slowest)
	if !slices.ContainsFunc(states, func(s string) bool { return strings.HasPrefix(s, alerts.EventEnded) }) {
		t.Errorf("nothing ended: %v", slices.Compact(states))
	}
}
