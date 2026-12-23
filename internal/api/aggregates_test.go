// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

func testAggregates(t *testing.T, open opener) {
	r, _ := newEndpoints(t, open)
	minute := t0.Add(-30 * time.Minute)
	a := answer[Aggregates](r, asked{path: "/aggregates/calls?last=1h", token: "all"})
	if a.Step != "1m" || a.CountedBy != "first_node" || a.Other || len(a.Groups) != 1 || len(a.Points) != 1 || a.Points[0].Count != 5 || *a.Points[0].Group != 0 || !a.Points[0].At.Equal(minute) || !a.CompleteFrom.Equal(a.Range.From) {
		t.Errorf("%+v", a)
	}
	a = answer[Aggregates](r, asked{path: "/aggregates/calls?last=1h&step=1h&by=outcome&by=node", token: "all"})
	if len(a.Groups) != 2 || a.Groups[0]["outcome"] != "answered" || a.Groups[0]["node"] != "edge-a" || len(a.Points) != 2 || a.Points[0].Count != 3 || *a.Points[1].Group != 1 {
		t.Errorf("%+v", a)
	}
	if a = answer[Aggregates](r, asked{path: "/aggregates/calls?by=node", token: "calls"}); len(a.Groups) != 1 || a.Groups[0]["node"] != "edge-a" {
		t.Errorf("limited to edge-a: %+v", a)
	}
	a = answer[Aggregates](r, asked{path: "/aggregates/outside-calls?by=method&source=192.0.2.10&method=OPTIONS&method=REGISTER", token: "all"})
	if a.CountedBy != "every_node" || len(a.Points) != 1 || a.Points[0].Count != 7 {
		t.Errorf("%+v", a)
	}
	if a = answer[Aggregates](r, asked{path: "/aggregates/calls?outcome=none", token: "all"}); len(a.Points) != 0 || a.Partial {
		t.Errorf("nothing counted: %+v", a)
	}
	// The steps follow the zone of the request; answer() refuses times that
	// are not in UTC.
	if a = answer[Aggregates](r, asked{path: "/aggregates/calls?last=7d&step=1d&tz=America/Argentina/Buenos_Aires", token: "all"}); len(a.Points) == 0 || a.Points[0].At.Hour() != 3 {
		t.Errorf("days of a zone: %+v", a)
	}
	for _, q := range []string{"?by=method", "?by=node&by=node", "?by=node&by=source&by=outcome", "?step=2m", "?step=60m", "?last=7d&step=1m", "?by=", "?method=OPTIONS"} {
		r.failed(r.do(asked{path: "/aggregates/calls" + q, token: "all"}), 400, errcode.APIRequestInvalid)
	}
	if rec := r.recorded(); len(rec) != 0 {
		t.Errorf("counts leave a record: %+v", rec)
	}
}

// Requirements: 004/FR-010, 004/FR-021, 004/FR-035
func TestAggregateEndpoints(t *testing.T) { testAggregates(t, openSQLite) }
