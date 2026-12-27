// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

var noon = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)

type change func(*writeq.CallRecord)

func answered(setupMS, durationMS int64) change {
	return func(r *writeq.CallRecord) {
		r.AnswerAt, r.SetupMS, r.DurationMS, r.FinalStatus = new(noon), &setupMS, &durationMS, new(200)
	}
}

// ended has a final status, or 0, and whether it rang before.
func ended(status int, rang bool) change {
	return func(r *writeq.CallRecord) {
		if status != 0 {
			r.FinalStatus = &status
		}
		if rang {
			r.SetupMS = new(int64(1000))
		}
	}
}

func call(changes ...change) *writeq.CallRecord {
	r := &writeq.CallRecord{FirstAt: noon, Day: writeq.DateOf(noon), CloseReason: "bye", CountNode: new("edge-a"), Nodes: []string{"edge-a"}}
	for _, c := range changes {
		c(r)
	}
	return r
}

// The table of final states. The documentation has the same one.
//
// Requirements: 006/FR-006
func TestMetricsByFinalState(t *testing.T) {
	type is struct{ attempt, answered, effective, user, redirected, ineffective int64 }
	for name, c := range map[string]struct {
		r *writeq.CallRecord
		is
	}{
		"answered":                      {call(answered(1000, 5000)), is{1, 1, 1, 1, 0, 0}},
		"answered without 180":          {call(answered(1000, 5000), func(r *writeq.CallRecord) { r.SetupMS = nil }), is{1, 1, 1, 1, 0, 0}},
		"480":                           {call(ended(480, false)), is{1, 0, 1, 1, 0, 0}},
		"486":                           {call(ended(486, false)), is{1, 0, 1, 1, 0, 0}},
		"600":                           {call(ended(600, false)), is{1, 0, 1, 1, 0, 0}},
		"603":                           {call(ended(603, true)), is{1, 0, 1, 1, 0, 0}},
		"cancelled after 180":           {call(ended(487, true)), is{1, 0, 1, 0, 0, 0}},
		"cancelled before 180":          {call(ended(487, false)), is{1, 0, 0, 0, 0, 0}},
		"without an end, after 180":     {call(ended(0, true)), is{1, 0, 1, 0, 0, 0}},
		"without any answer":            {call(ended(0, false)), is{1, 0, 0, 0, 0, 0}},
		"408 after 180":                 {call(ended(408, true)), is{1, 0, 1, 0, 0, 1}},
		"408":                           {call(ended(408, false)), is{1, 0, 0, 0, 0, 1}},
		"500":                           {call(ended(500, false)), is{1, 0, 0, 0, 0, 1}},
		"503 after 183":                 {call(ended(503, true)), is{1, 0, 0, 0, 0, 1}},
		"504":                           {call(ended(504, false)), is{1, 0, 0, 0, 0, 1}},
		"302":                           {call(ended(302, false)), is{1, 0, 0, 0, 1, 0}},
		"404":                           {call(ended(404, false)), is{1, 0, 0, 0, 0, 0}},
		"484":                           {call(ended(484, false)), is{1, 0, 0, 0, 0, 0}},
		"start not observed":            {call(func(r *writeq.CallRecord) { r.Partial = true }), is{}},
		"the collector stopped":         {call(func(r *writeq.CallRecord) { r.CloseReason = "collector_shutdown" }), is{}},
		"the collector stopped, talked": {call(answered(1, 1), func(r *writeq.CallRecord) { r.CloseReason = "collector_shutdown" }), is{1, 1, 1, 1, 0, 0}},
	} {
		n := Of(c.r).Counts
		if got := (is{n[Attempts], n[Answered], n[Effective], n[UserDecided], n[Redirected], n[Ineffective]}); got != c.is || n[Calls] != 1 {
			t.Errorf("%s: %+v of %d calls, want %+v", name, got, n[Calls], c.is)
		}
	}
}

// Requirements: 006/FR-006, 006/FR-028
func TestMetrics(t *testing.T) {
	v := &Values{}
	media := func(class string) change { return func(r *writeq.CallRecord) { r.MediaClass = &class } }
	rtp := func(packets, lost uint64, jitterUS int64) change {
		return func(r *writeq.CallRecord) {
			r.RTPFwd, r.RTPRev = &writeq.RTPTotals{Packets: packets, Lost: lost, JitterUS: &jitterUS}, &writeq.RTPTotals{Packets: 100}
			r.MOSx100 = new(400)
		}
	}
	for _, r := range []*writeq.CallRecord{
		call(answered(1000, 60_000), media(writeq.MediaBoth), rtp(290, 10, 20_000)),
		call(answered(2000, 30_000), media(writeq.MediaOneWay)),
		call(answered(4000, 30_000)), // its media could not be observed
		call(ended(486, true)), call(ended(503, false)), call(ended(302, false)),
		call(ended(404, false), media(writeq.MediaNone)), // media without an answer is not a share of anything
	} {
		v.Add(Of(r))
	}
	for name, want := range map[string]struct {
		value float64
		of    int64
	}{
		"attempts": {7, 7}, "asr": {300.0 / 7, 7}, "ner": {400.0 / 7, 7}, "ser": {50, 6}, "seer": {400.0 / 6, 6}, "ineffective": {100.0 / 7, 7},
		"acd": {40, 3}, "one_way": {50, 2}, "no_media": {0, 2}, "loss": {2.5, 1}, "mos_p50": {4, 1},
	} {
		if got, of := v.Metric(name); got != want.value || of != want.of {
			t.Errorf("%s is %v of %d, want %v of %d", name, got, of, want.value, want.of)
		}
	}
	if x, of := v.Metric("srd_p95"); relative(x, 4) || of != 3 {
		t.Errorf("setup time is %v s of %d", x, of)
	}
	if x, of := v.Metric("jitter_p95"); relative(x, 20) || of != 1 {
		t.Errorf("jitter is %v ms of %d", x, of)
	}
	for _, m := range MetricNames() {
		if x, of := (&Values{}).Metric(m); x != 0 || of != 0 {
			t.Errorf("%s of nothing is %v of %d", m, x, of)
		}
		if definitions.MetricIndex(m) < 0 {
			t.Errorf("%s has no thresholds", m)
		}
	}
}

// The media of a call counts the same whatever the rules do.
//
// Requirements: 006/FR-028
func TestSharesDoNotDependOnFindings(t *testing.T) {
	r := call(answered(1000, 1000), func(r *writeq.CallRecord) { r.MediaClass = new(writeq.MediaOneWay) })
	plain := Of(r)
	r.Findings = []writeq.Finding{
		{Rule: "media.one-way", Severity: writeq.SeverityCritical, Direction: "caller"},
		{Rule: "media.one-way", Severity: writeq.SeverityCritical, Direction: "callee"},
		{Rule: "sip.options", Severity: writeq.SeverityInfo, SuppressedBy: "s1"},
	}
	v := Of(r)
	if a, _ := plain.Metric("one_way"); a != 100 {
		t.Errorf("one-way media is %v", a)
	}
	if v.Counts[MediaOneWay] != 1 || v.Counts[FindingCalls] != 1 || plain.Counts[FindingCalls] != 0 {
		t.Errorf("counts are %v", v.Counts)
	}
	if want := (Found{"media.one-way", writeq.SeverityCritical, false, 1}); len(v.Findings) != 2 || v.Findings[0] != want || !v.Findings[1].Suppressed {
		t.Errorf("findings are %+v", v.Findings)
	}
	r.Findings = r.Findings[2:]
	if Of(r).Counts[FindingCalls] != 0 {
		t.Error("a call whose findings are all suppressed counts as one with findings")
	}
}
