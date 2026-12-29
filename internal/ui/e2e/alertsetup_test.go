// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
)

// Every rule about Aztarn but one, with a destination, in less than a minute.
//
// Requirements: 009/FR-032
func TestAlertSetup(t *testing.T) {
	r, _ := alerting(t)
	p := searching(t, r, browser.Options{Height: 1200})
	p.Go(r.URL + "/alerts")
	begin := time.Now()
	p.Follow("#begin")
	if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
		t.Errorf("wider than the window: %q", wide)
	}
	browser.Accessible(t, p)
	shot(p, "alerts-setup")
	all := browser.Eval[int](p, `document.querySelectorAll("#setup [name=rule]:checked").length`)
	p.Click(`#setup input[value=clock_offset]`)
	p.Click(`#setup input[name=destination][value=chat]`)
	p.Follow("#enable")
	at(t, p, r.URL+"/alerts/rules?saved=1")
	if took := time.Since(begin); took > time.Minute {
		t.Errorf("it took %s", took)
	}
	rules := r.Definitions.Current().Document().Alerts.Rules
	if all < 10 || len(rules) != all-1 {
		t.Errorf("%d rules of %d", len(rules), all)
	}
	for _, x := range rules {
		if !x.Enabled || !slices.Equal(x.Destinations, []string{"chat"}) || x.Template == "clock_offset" {
			t.Errorf("%+v", x)
		}
	}
	if browser.Eval[bool](p, `document.getElementById("offer") !== null`) {
		t.Error("it is offered again")
	}
}
