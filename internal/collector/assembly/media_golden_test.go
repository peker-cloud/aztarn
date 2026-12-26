// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly_test

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// The live panel and the search give the same totals of a call.
//
// Requirements: 005/FR-003
func TestLiveTotalsAreThoseOfTheStoredCall(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../../testdata/golden")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	cl, err := closer.New(func(writeq.Record) {}, nil, metrics.New())
	if err != nil {
		t.Fatal(err)
	}
	cl.SetDayRule(storage.DayRule{})
	short := func(x *writeq.RTPTotals) *live.Totals {
		if x == nil {
			return nil
		}
		return &live.Totals{Packets: x.Packets, Lost: x.Lost}
	}
	both, one := 0, 0
	for _, c := range cases {
		loaded, err := goldenstage.Load(c)
		if err != nil {
			t.Fatal(err)
		}
		calls, _ := goldenstage.Assemble(loaded)
		for _, call := range calls {
			got := call.Row().Media
			r := cl.Record(call)
			if want := (live.Media{FromCaller: short(r.RTPFwd), FromCallee: short(r.RTPRev)}); !got.Same(want) {
				t.Errorf("%s: %+v and %+v, stored %+v and %+v", c.ID, got.FromCaller, got.FromCallee, want.FromCaller, want.FromCallee)
			}
			switch {
			case got.FromCaller != nil && got.FromCallee != nil:
				both++
			case got.FromCaller != nil || got.FromCallee != nil:
				one++
			}
		}
	}
	if both < 5 || one < 1 {
		t.Errorf("%d calls with both directions, %d with one", both, one)
	}
}
