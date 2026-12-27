// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"testing"
	"time"
)

// Requirements: 005/FR-001, 005/FR-023, 005/FR-031
func TestUIDefaults(t *testing.T) {
	c := mustParse(t, "", testEnv(nil, nil))
	if u := c.UI; !u.Enabled || u.SessionIdle.D() != 12*time.Hour || u.SessionMax.D() != 7*day || !c.ServesUI() {
		t.Errorf("the defaults of ui are not the documented ones: %+v", u)
	}
	for yaml, want := range map[string]bool{
		"":                            true,
		"ui: {enabled: false}\n":      false,
		"api: {enabled: false}\n":     false,
		"api: {listen: '[::1]:80'}\n": true,
	} {
		if got := mustParse(t, yaml, testEnv(nil, nil)).ServesUI(); got != want {
			t.Errorf("%q serves the UI: %v", yaml, got)
		}
	}
}

// Requirements: 005/FR-023, 005/FR-031
func TestUIValidation(t *testing.T) {
	const rng = "AZ-1141 "
	for _, c := range []struct{ name, yaml, want string }{
		{"smallest", "ui: {session_idle: 5m, session_max: 1h}\n", ""},
		{"largest", "ui: {session_idle: 30d, session_max: 365d}\n", ""},
		{"below", "ui: {session_idle: 4m, session_max: 59m}\n", rng + "ui.session_max\n" + rng + "ui.session_idle\n"},
		{"above", "ui: {session_idle: 31d, session_max: 366d}\n", rng + "ui.session_max\n" + rng + "ui.session_idle\n"},
		{"idle above the absolute one", "ui: {session_idle: 2d, session_max: 1d}\n", rng + "ui.session_idle\n"},
	} {
		if got := storageErrs(t, "storage: {backend: sqlite}\n"+c.yaml, testEnv(pgVars, nil)); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
}
