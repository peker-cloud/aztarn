// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package format

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"
	_ "time/tzdata"
)

// The browser runs the same table (internal/ui/assets/js/format.js).
//
// Requirements: 005/FR-005, 005/FR-029
func TestExamples(t *testing.T) {
	raw, err := os.ReadFile("testdata/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []struct {
		F, Lang, Zone, Out string
		In                 []any
	}
	if err := json.Unmarshal(raw, &examples); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, x := range examples {
		zone, err := time.LoadLocation(x.Zone)
		if err != nil {
			t.Fatal(err)
		}
		f := New(x.Lang, zone)
		n := func(i int) *float64 {
			if v, ok := x.In[i].(float64); ok {
				return &v
			}
			return nil
		}
		at := func(i int) *time.Time {
			s, ok := x.In[i].(string)
			if !ok {
				return nil
			}
			v, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Fatal(err)
			}
			return &v
		}
		whole := func(v float64) int64 { return int64(v) }
		millis := func(v float64) time.Duration { return time.Duration(v) * time.Millisecond }
		var got string
		switch x.F {
		case "number":
			got = Or(n(0), func(v float64) string { return f.Number(whole(v)) })
		case "decimal":
			got = Or(n(0), func(v float64) string { return f.Decimal(v, int(*n(1))) })
		case "percent":
			got = Or(n(0), f.Percent)
		case "bytes":
			got = Or(n(0), func(v float64) string { return f.Bytes(whole(v)) })
		case "duration":
			got = Or(n(0), func(v float64) string { return f.Duration(millis(v)) })
		case "millis":
			got = Or(n(0), func(v float64) string { return f.Millis(millis(v)) })
		case "date":
			got = Or(at(0), f.Date)
		case "time":
			got = Or(at(0), f.Time)
		case "zone":
			got = f.Zone(*at(0))
		case "cell":
			got = f.Over(*at(0), *at(1)).Cell(*at(2))
		case "heading":
			got = f.Over(*at(0), *at(1)).Heading()
		case "clock":
			got = f.Clock(*at(0))
		case "exact":
			got = Or(at(0), f.Exact)
		default:
			t.Errorf("no function %q", x.F)
		}
		seen[x.F]++
		if got != x.Out {
			t.Errorf("%s %s %v: %q, want %q", x.Lang, x.F, x.In, got, x.Out)
		}
	}
	if len(seen) != 13 {
		t.Errorf("functions seen: %v", seen)
	}
	f := New("en", nil)
	for _, v := range []float64{math.NaN(), math.Inf(1)} {
		if f.Decimal(v, 1) != Absent || f.Percent(v) != Absent {
			t.Errorf("%v is shown as a number", v)
		}
	}
	if f.Time(time.Time{}) != Absent || f.Date(time.Time{}) != Absent || f.Exact(time.Time{}) != Absent {
		t.Error("a time that is not known is shown as one")
	}
	if f.Number(math.MinInt64) != "-9,223,372,036,854,775,808" {
		t.Error(f.Number(math.MinInt64))
	}
}
