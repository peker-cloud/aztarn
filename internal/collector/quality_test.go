// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// quality does not import assembly, so it names the reasons again: calls that
// the collector ended by itself are no attempts, and those of a caller are.
//
// Requirements: 006/FR-006
func TestUnfinishedCallsAreNoAttempts(t *testing.T) {
	for reason, want := range map[string]int64{assembly.CloseShutdown: 0, assembly.CloseEvicted: 0, assembly.CloseBye: 1} {
		v := quality.Of(&writeq.CallRecord{CloseReason: reason, FirstAt: time.Now()})
		if v.Counts[quality.Calls] != 1 || v.Counts[quality.Attempts] != want {
			t.Errorf("%s: %+v", reason, v.Counts)
		}
	}
}

// Requirements: 006/FR-020
func TestFoldedCombinationsAreTold(t *testing.T) {
	cfg, path := testConfig(t, "")
	cfg.Limits.QualityKeys = 2
	clk := clock.NewFake(time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC))
	rt, err := New(cfg, path, &syncBuf{}, clk)
	if err != nil {
		t.Fatal(err)
	}
	many := func() {
		for i := range 40 {
			rt.Quality.Call(&writeq.CallRecord{CloseReason: "bye", FirstAt: clk.Now(), CountNode: new("edge-a"), Trunk: new(string(rune('a' + i)))})
		}
	}
	many()
	many()
	if l := eventsOf(rt, observe.EventQualityFolded); len(l) != 1 || l[0].Threshold != 2 || l[0].Value <= 2 {
		t.Errorf("events %+v", l)
	}
	clk.Advance(repeatFoldedEvent)
	many()
	if l := eventsOf(rt, observe.EventQualityFolded); len(l) != 2 {
		t.Errorf("an hour later: %+v", l)
	}
}
