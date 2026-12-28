// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

type acknowledged map[writeq.UUID][]storage.Acknowledgement

func (a acknowledged) Acknowledgements(_ context.Context, calls []storage.CallRef, _ time.Duration) (map[writeq.UUID][]storage.Acknowledgement, error) {
	out := map[writeq.UUID][]storage.Acknowledgement{}
	for _, c := range calls {
		if x := a[c.UUID]; x != nil {
			out[c.UUID] = x
		}
	}
	return out, nil
}

// The pages of every state, one after the other, have each call that has a
// finding of it, once and in order, also when nearly all have another state.
//
// Requirements: 006/FR-015
func TestFindingsByState(t *testing.T) {
	rows, acks := calls(2000, t0.Add(-time.Second), 10*time.Second), acknowledged{}
	for i := range rows {
		r := &rows[i]
		if i%11 == 0 {
			continue // not analyzed
		}
		r.AnalysisRef, r.FindingRules = new("conservative@1"), []string{}
		if i%5 == 0 {
			continue // nothing found
		}
		add := func(rule string, s writeq.Severity, by string) {
			r.Findings, r.FindingRules = append(r.Findings, writeq.Finding{Rule: rule, Severity: s, SuppressedBy: by}), append(r.FindingRules, rule)
			if by == "" && (r.FindingSeverity == nil || *r.FindingSeverity < s) {
				r.FindingSeverity = &s
			}
		}
		by := ""
		if i%7 == 0 {
			by = "s1"
		}
		add("media.loss", writeq.SeverityWarning, by)
		if i%3 == 0 {
			add("session.srd", writeq.SeverityInfo, "")
		}
		if i%400 != 1 { // nearly all of them were seen
			acks[r.UUID] = append(acks[r.UUID], storage.Acknowledgement{Rule: "media.loss", State: storage.FindingAcknowledged})
		}
		if i%2 == 0 {
			acks[r.UUID] = append(acks[r.UUID], storage.Acknowledgement{Rule: "session.srd", State: storage.FindingAcknowledged})
		}
	}
	b := newBench(rows)
	b.AcknowledgementReader = acks
	for _, f := range []FindingFilter{
		{State: FindingsPending},
		{State: FindingsPending, Rule: "media.loss"},
		{State: FindingsPending, Severity: writeq.SeverityWarning},
		{State: FindingsPending, Rule: "session.srd", Severity: writeq.SeverityWarning},
		{State: FindingsAcknowledged},
		{State: FindingsAcknowledged, Rule: "session.srd"},
		{State: FindingsSuppressed},
		{State: FindingsSuppressed, Severity: writeq.SeverityCritical},
		{State: FindingsAll},
		{State: FindingsAll, Severity: writeq.SeverityNotice},
	} {
		for _, q := range []string{"", "code:486", "code:486 OR code:200"} {
			var want, got []writeq.UUID
			for i := range b.rows {
				if r := &b.rows[i]; f.has(r, acks[r.UUID]) && (q != "code:486" || *r.FinalStatus == 486) {
					want = append(want, r.UUID)
				}
			}
			r := ask(q, "1d", 30)
			for pages := 0; ; pages++ {
				p, err := b.s.Findings(t.Context(), r, f)
				if err != nil {
					t.Fatalf("%+v %q: %v", f, q, err)
				}
				for i := range p.Calls {
					c := &p.Calls[i]
					got = append(got, c.UUID)
					if !slices.EqualFunc(p.Acknowledged[c.UUID], acks[c.UUID], func(a, b storage.Acknowledgement) bool { return a.Rule == b.Rule }) {
						t.Errorf("%x has other acknowledgements", c.UUID)
					}
				}
				if len(p.Calls) > r.Limit || p.Next != "" && !p.Partial && len(p.Calls) < r.Limit || pages > len(rows) {
					t.Fatalf("%+v %q: a page of %d", f, q, len(p.Calls))
				}
				if p.Next == "" {
					break
				}
				r.Cursor = p.Next
			}
			if !slices.Equal(got, want) {
				t.Errorf("%+v %q: %d calls, want %d", f, q, len(got), len(want))
			}
		}
	}

	// A cursor is of one filter.
	r := ask("", "1d", 1)
	p, err := b.s.Findings(t.Context(), r, FindingFilter{State: FindingsAll})
	if err != nil {
		t.Fatal(err)
	}
	r.Cursor = p.Next
	if _, err := b.s.Findings(t.Context(), r, FindingFilter{State: FindingsPending}); !errcode.Is(err, errcode.SearchCursorInvalid) {
		t.Errorf("with another state: %v", err)
	}
	if _, err := b.s.Calls(t.Context(), r); !errcode.Is(err, errcode.SearchCursorInvalid) {
		t.Errorf("in a search: %v", err)
	}
}
