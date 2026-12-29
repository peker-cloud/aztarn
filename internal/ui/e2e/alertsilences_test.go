// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
)

// An operator silences an alert for two hours, ends that before, and reads
// the history.
//
// Requirements: 009/FR-004, 009/FR-012, 009/FR-020, 009/FR-023
func TestAlertSilences(t *testing.T) {
	r, _ := alerting(t)
	r.AlertRules(clocks("Clocks"))
	ann := r.Person("ann", accounts.Limits{}, accounts.RoleOperator)
	p := browser.Open(t, browser.Options{Lang: "en", Height: 1000})
	enter(p, r, ann)
	r.Offset("edge-a", 700*time.Millisecond)
	r.Evaluate(90 * time.Second)
	id := r.Alerts.Alerts()[0].ID

	p.Go(r.URL + "/alerts")
	p.Until(streaming)
	p.Follow("#active [data-row] a.button")
	if n := browser.Eval[int](p, `document.querySelectorAll("#new [name=rule]:checked, #new [name=node]:checked").length`); n != 2 || browser.Eval[string](p, `document.getElementById("for").value`) != "2h" {
		t.Errorf("%d fields are filled in", n)
	}
	p.Type("#reason", "Changing the NTP server")
	browser.Accessible(t, p)
	shot(p, "alerts-silence")
	p.Follow("#silence")
	at(t, p, r.URL+"/alerts/silences?saved=1")
	browser.Accessible(t, p)
	shot(p, "alerts-silences")
	if s := r.Alerts.Silences(); len(s) != 1 || s[0].EndsAt.Sub(s[0].StartsAt) != 2*time.Hour || s[0].CreatedBy.User != "ann" {
		t.Fatalf("%+v", s)
	}
	r.Alerts.Evaluate()
	p.Go(r.URL + "/alerts")
	if got := p.Text("#quiet"); !strings.Contains(got, "edge-a") || !browser.Eval[bool](p, `document.getElementById("alert-count").hidden`) {
		t.Errorf("silenced: %q", got)
	}
	shot(p, "alerts-silenced")
	p.Go(r.URL + "/alerts/silences")
	p.Follow("#silences-active form button")
	p.Go(r.URL + "/alerts")
	r.Alerts.Evaluate()
	p.Until(`document.querySelector("#active [data-row='` + id + `']") !== null`)

	r.Offset("edge-a", 0)
	r.Evaluate(90 * time.Second)
	p.Go(r.URL + "/alerts/history")
	p.Follow(`#past [data-row="` + id + `"] a`)
	if got := p.Text("main"); !strings.Contains(got, "Changing the NTP server") || !strings.Contains(got, "The value came back within the threshold") {
		t.Errorf("the alert: %q", got)
	}
}
