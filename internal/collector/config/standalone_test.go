// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"testing"
	"time"
)

// Standalone mode has other defaults for the same keys and variables.
//
// Requirements: 003/FR-016
func TestStandaloneDefaults(t *testing.T) {
	c, err := ParseStandalone(nil, Env{Hostname: func() (string, error) { return "collector.example.net", nil }})
	if err != nil {
		t.Fatal(err)
	}
	r := c.Storage.Retention
	if !c.Standalone || c.Storage.Backend != BackendSQLite || time.Duration(r.Calls) != 7*day || time.Duration(r.Details) != 7*day || time.Duration(r.MinuteAggregates) != 90*day {
		t.Errorf("defaults: %+v", c.Storage)
	}
	if errs := Validate(c, 64); len(errs) != 0 {
		t.Errorf("the defaults are not valid: %v", errs)
	}
	c, err = ParseStandalone([]byte("storage: {retention: {calls: 30d}}\n"), Env{Getenv: func(k string) string {
		return map[string]string{"AZTARN_COLLECTOR_STORAGE_RETENTION_DETAILS": "5d"}[k]
	}})
	if err != nil || time.Duration(c.Storage.Retention.Calls) != 30*day || time.Duration(c.Storage.Retention.Details) != 5*day {
		t.Errorf("file and variable: %v %+v", err, c.Storage.Retention)
	}
	if _, err := ParseStandalone([]byte("standalone: true\n"), Env{}); err == nil {
		t.Error("standalone is not a key")
	}
	if d := Defaults(); d.Standalone || d.Storage.Backend != BackendPostgres {
		t.Error("the defaults of the collector changed")
	}
}
