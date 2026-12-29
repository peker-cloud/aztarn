// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// analyzed sets every value that the analysis gives a call.
func analyzed(r *writeq.CallRecord) {
	at := r.FirstAt.Truncate(time.Microsecond)
	r.Trunk, r.TrunkOut, r.Destination, r.CountNode = ptr("carrier-a"), ptr("carrier-b"), ptr("mobile"), ptr("edge-a")
	r.Tenant, r.TenantOut = ptr("customer-a"), ptr("customer-b")
	r.MOSx100, r.MOSEstimated, r.MediaClass, r.AnalysisRef = ptr(412), ptr(false), ptr(writeq.MediaOneWay), ptr("standard@12")
	r.FindingRules, r.FindingSeverity = []string{"media.one-way", "clock.offset-applied"}, ptr(writeq.SeverityWarning)
	r.Findings = []writeq.Finding{
		{
			Rule: "media.one-way", Version: 1, Severity: writeq.SeverityWarning, Direction: writeq.FromCallee, Node: "edge-a",
			Measured: &writeq.Quantity{Value: 42.5, Unit: "s"}, Threshold: &writeq.Quantity{Value: 10, Unit: "s", Origin: writeq.OriginDefault},
			Parameters: map[string]any{"min_duration": 10.0, "source": "either", "contact": true}, From: &at, To: ptr(at.Add(42500 * time.Millisecond)),
			Evidence: []string{"message:3", "stream:edge-a:0"}, Confidence: ptr(0.7),
		},
		{Rule: "clock.offset-applied", Version: 2, Severity: writeq.SeverityInfo, SuppressedBy: "s-1", EvidenceCut: true},
	}
}

// Every value of the analysis comes back, at its limits too. What is absent
// stays apart from what is empty: a call that was not analyzed is not one
// without findings.
func analysis(t *testing.T, s *suite) {
	absent, none, full, limits := s.call(1, day1, day1.Time()), s.call(2, day1, day1.Time()), s.call(3, day1, day1.Time()), s.call(4, day1, day1.Time())
	none.AnalysisRef, none.FindingRules, none.Findings, none.MOSEstimated = ptr("standard@1"), []string{}, []writeq.Finding{}, ptr(true)
	analyzed(full)
	analyzed(limits)
	name := strings.Repeat("t", 64)
	limits.Trunk, limits.TrunkOut, limits.Destination, limits.CountNode = &name, &name, &name, ptr(strings.Repeat("n", 128))
	limits.Tenant, limits.TenantOut = &name, &name
	limits.AnalysisRef, limits.MOSx100, limits.FindingSeverity = ptr(strings.Repeat("p", 117)+"@"+fmt.Sprint(1<<32)), ptr(100), ptr(writeq.SeverityCritical)
	limits.FindingRules, limits.Findings = nil, nil
	for i := range writeq.MaxFindings {
		rule := fmt.Sprintf("media.rule-%02d", i)
		limits.FindingRules = append(limits.FindingRules, rule)
		limits.Findings = append(limits.Findings, writeq.Finding{Rule: rule, Version: 1, Severity: writeq.SeverityInfo})
	}
	size := func() int {
		b, err := json.Marshal(limits.Findings)
		s.ok(err)
		return len(b)
	}
	limits.Findings[0].Node = "x"
	limits.Findings[0].Node += strings.Repeat("ñ", (writeq.MaxFindingsBytes-size())/2)
	if n := size(); n < writeq.MaxFindingsBytes-1 || n > writeq.MaxFindingsBytes {
		t.Fatalf("%d bytes of findings", n)
	}
	all := []*writeq.CallRecord{absent, none, full, limits}
	for _, r := range all {
		s.write(r)
	}
	for i, r := range all {
		s.same(fmt.Sprintf("call %d", i), s.read(storage.CallRef{UUID: r.UUID}).Row, r)
	}
	listed := map[writeq.UUID]storage.CallRow{}
	for _, r := range s.all(3, nil) {
		listed[r.UUID] = r
	}
	for i, r := range all {
		s.same(fmt.Sprintf("listed call %d", i), listed[r.UUID], r)
	}
}

// The days of statistics and acknowledgements follow the rules of the other
// types. Retention removes them whole, each by itself.
func analysisDays(t *testing.T, s *suite) {
	state := func(typ storage.DayType, d storage.Date) storage.DayState {
		t.Helper()
		days, err := s.Maintainer.Days(t.Context())
		s.ok(err)
		for _, x := range days {
			if x.Type == typ && x.Day == d {
				return x.State
			}
		}
		return ""
	}
	r := s.full(1, day1, day1.Time())
	s.write(r)
	for _, typ := range []storage.DayType{storage.TypeQualityMinute, storage.TypeFindingAck, storage.TypeLegLink} {
		if got := state(typ, day1); got != storage.DayPrepared {
			t.Errorf("%s: %q after preparing the day", typ, got)
		}
		s.drop(typ, day1, storage.DropRetention)
		if a, b := state(typ, day1), state(typ, day2); a != storage.DayDropped || b != storage.DayPrepared {
			t.Errorf("%s: %q, and %q the day after", typ, a, b)
		}
	}
	size, err := s.Maintainer.Freeze(t.Context(), storage.TypeQualityMinute, day2)
	s.ok(err)
	if got := state(storage.TypeQualityMinute, day2); got != storage.DayFrozen || size.Rows == nil || *size.Rows != 0 {
		t.Errorf("frozen: %q, %+v", got, size)
	}
	if c := s.read(storage.CallRef{UUID: r.UUID}); c.State != storage.StateFound {
		t.Errorf("the call: %s", c.State)
	}
}
