// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

// The collector starts with the saved definitions, and with the defaults
// when it cannot read them. It says so and leaves the file as it is.
//
// Requirements: 006/FR-027, 006/FR-042
func TestStartWithDefinitions(t *testing.T) {
	for name, c := range map[string]struct {
		content, profile string
		version          int64
		readable         bool
	}{
		"none":    {"", "conservative", 0, true},
		"saved":   {`{"format": 1, "version": 7, "profile": "strict"}`, "strict", 7, true},
		"damaged": {`{"format": 1, "version": 7, "prof`, "conservative", 0, false},
	} {
		cfg, path := testConfig(t, "")
		file := filepath.Join(cfg.State.Dir, state.FileDefinitions)
		if c.content != "" {
			if err := os.WriteFile(file, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var logs syncBuf
		rt, err := New(cfg, path, &logs, clock.Real())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := rt.StatusView()
		if a := s.Analysis; a.Profile != c.profile || a.Version != c.version || (a.Unreadable == "") != c.readable {
			t.Errorf("%s: %+v", name, a)
		}
		if v := rt.Metrics.Gauge("collector_definitions_version").Value(); v != float64(c.version) {
			t.Errorf("%s: version %v in the metrics", name, v)
		}
		told := slices.ContainsFunc(s.Events, func(e observe.Event) bool { return e.Type == observe.EventDefinitionsDefaulted })
		if told == c.readable || strings.Contains(logs.String(), "AZ-1510") == c.readable {
			t.Errorf("%s: event %t, log %s", name, told, logs.String())
		}
		if b, _ := os.ReadFile(file); string(b) != c.content {
			t.Errorf("%s: the file was changed: %s", name, b)
		}
	}
}
