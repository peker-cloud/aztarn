// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
)

// Without rules nor destinations nothing is sent and nothing is counted for
// them (SC-010).
//
// Requirements: 009/FR-001a, 009/FR-027
func TestWithoutAlerts(t *testing.T) {
	before := func(c *config.Config) { c.Alerts.Destinations = nil }
	r := newAlertRig(t, before)
	r.play(played{trunk: 1, forth: true, back: true}, played{trunk: 2, status: "503 Service Unavailable"})
	r.ended(2)
	r.pass(2 * time.Minute)
	n := r.Alerts.Counts()
	if n.Bytes != 0 || len(n.Rules) != 0 || len(r.Alerts.Alerts()) != 0 || r.Alerts.Watching() {
		t.Errorf("%+v, watching %t", n, r.Alerts.Watching())
	}
	if len(r.Destinations.Status()) != 0 || len(r.to.Got()) != 0 {
		t.Error("something was sent")
	}
	if s := r.StatusView().Alerts; s.Active+s.Silenced+len(s.Destinations) != 0 {
		t.Errorf("%+v", s)
	}
	entries, err := os.ReadDir(filepath.Join(r.Config().State.Dir, "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Errorf("%s was written", e.Name())
	}
}
