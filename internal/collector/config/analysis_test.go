// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Requirements: 006/FR-004, 006/FR-019
func TestAnalysisDefaults(t *testing.T) {
	c := mustParse(t, "", testEnv(nil, nil))
	if a := c.Analysis; a.SeriesStep.D() != 5*time.Second || a.SeriesMaxBytes != 96<<20 {
		t.Errorf("the defaults of analysis are not the documented ones: %+v", a)
	}
	if n := c.Limits.QualityKeys; n != 5000 {
		t.Errorf("limits.quality_keys is %d", n)
	}
	if d := c.Storage.Retention.QualityMinute.D(); d != 30*day {
		t.Errorf("storage.retention.quality_minute is %v", d)
	}
}

// Requirements: 006/FR-004, 006/FR-019
func TestAnalysisValidation(t *testing.T) {
	const rng = "AZ-1141 "
	for _, c := range []struct{ name, yaml, want string }{
		{"smallest", "analysis: {series_step: 1s, series_max_bytes: 0}\nlimits: {quality_keys: 100}\n", ""},
		{"largest", "analysis: {series_step: 60s, series_max_bytes: 64GiB}\nlimits: {quality_keys: 1000000}\n", ""},
		{"below", "analysis: {series_step: 900ms, series_max_bytes: 1023KiB}\nlimits: {quality_keys: 99}\n", rng + "limits.quality_keys\n" + rng + "analysis.series_step\n" + rng + "analysis.series_max_bytes\n"},
		{"above", "analysis: {series_step: 61s, series_max_bytes: 65GiB}\nlimits: {quality_keys: 1000001}\n", rng + "limits.quality_keys\n" + rng + "analysis.series_step\n" + rng + "analysis.series_max_bytes\n"},
	} {
		if got := storageErrs(t, "storage: {backend: sqlite}\n"+c.yaml, testEnv(pgVars, nil)); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
	for d, want := range map[string]string{
		"1d": "", "36500d": "",
		"12h": rng + "storage.retention.quality_minute\n",
		"36h": "AZ-1140 storage.retention.quality_minute\n",
	} {
		if got := storageErrs(t, "storage: {backend: sqlite, retention: {quality_minute: "+d+"}}\n", testEnv(pgVars, nil)); got != want {
			t.Errorf("quality_minute %s:\n%swant\n%s", d, got, want)
		}
	}
}

// Every key applies with SIGHUP, and a change of the retention is named.
//
// Requirements: 006/FR-004, 006/FR-019
func TestAnalysisReload(t *testing.T) {
	old := mustParse(t, "", testEnv(nil, nil))
	next := mustParse(t, "analysis: {series_step: 10s, series_max_bytes: 0}\nlimits: {quality_keys: 200}\nstorage: {retention: {quality_minute: 60d}}\n", testEnv(nil, nil))
	if r := RestartChanges(old, next); len(r) != 0 {
		t.Errorf("these keys need a restart: %v", r)
	}
	if r := RetentionChanges(old, next); !slices.Equal(r, []string{"storage.retention.quality_minute: 30d -> 60d"}) {
		t.Errorf("changes of the retentions: %q", r)
	}
}

// Rules, thresholds, trunks and numbers are not in the configuration file:
// they are changed where they are used, without a restart (decision D20).
//
// Requirements: 006/FR-027
func TestDefinitionsAreNotConfiguration(t *testing.T) {
	for _, y := range []string{
		"trunks: []\n", "rules: {}\n", "numbers: []\n", "destinations: []\n",
		"analysis: {rules: {}}\n", "analysis: {profile: strict}\n", "analysis: {thresholds: {loss_pct: 1}}\n", "analysis: {trunks: []}\n",
	} {
		key, _, _ := strings.Cut(strings.TrimPrefix(y, "analysis: {"), ":")
		if _, err := Parse([]byte(y), testEnv(nil, nil)); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%q: %v", y, err)
		}
	}
}
