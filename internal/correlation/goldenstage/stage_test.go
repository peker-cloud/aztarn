// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package goldenstage

import (
	"slices"
	"testing"

	assemblystage "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/golden"
)

// Requirements: 007/FR-002, 012/FR-002
func TestRender(t *testing.T) {
	ref := func(n byte) correlation.Ref { return correlation.Ref{ID: correlation.ID{n}, Start: int64(n)} }
	call := func(n byte, o ...correlation.Outcome) Call {
		return Call{ID: ref(n).ID, FirstNS: int64(n), Outcomes: o}
	}
	link := func(a, b byte, s correlation.State, confidence int, ev ...correlation.Evidence) correlation.Link {
		return correlation.Link{A: ref(a), B: ref(b), State: s, Confidence: confidence, Evidence: ev}
	}
	header, media := correlation.Evidence{Method: correlation.ByHeader}, correlation.Evidence{Method: correlation.ByFingerprint, InProgress: true}
	moved := link(1, 2, correlation.Automatic, 0, header, media)
	moved.Transfer = true
	calls := []Call{
		call(1),
		call(2, correlation.Outcome{Method: correlation.ByHeader, Result: correlation.Linked}, correlation.Outcome{Method: correlation.BySimilarity, Result: correlation.NotEvaluated, Reason: correlation.Disabled}),
		call(3, correlation.Outcome{Method: correlation.ByFingerprint, Result: correlation.NotEvaluated, Reason: correlation.Encrypted}, correlation.Outcome{Method: correlation.ByReplaces, Result: correlation.None}),
		call(4), call(5),
	}
	links := []correlation.Link{link(4, 5, correlation.Withdrawn, 0, header), link(2, 3, correlation.Automatic, 97, media), moved}
	const want = `links:
  - legs:
      - c1
      - c2
    method: header
    kind: deterministic
    confidence: null
    transfer: true
    also:
      - media_fingerprint
  - legs:
      - c2
      - c3
    method: media_fingerprint
    kind: probable
    confidence: 97
    in_progress: true
groups:
  - - c1
    - c2
    - c3
not_evaluated:
  - leg: c3
    method: media_fingerprint
    reason: encrypted
`
	b := golden.Marshal(Render(calls, links))
	if string(b) != want {
		t.Errorf("%s", b)
	}
}

// The cases without the tag have calls that do not belong together: nothing
// that identifies a call may link them.
//
// Requirements: 007/FR-002
func TestOtherCasesHaveNoLinks(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../../testdata/golden")
	for _, err := range errs {
		t.Error(err)
	}
	several := 0
	for _, c := range cases {
		n, err := run(golden.Input{Case: c})
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(c.Tags, Tag) != (n != nil) {
			t.Errorf("%s: a file only with the tag", c.ID)
		}
		if n != nil {
			continue
		}
		r, err := assemblystage.Load(c)
		if err != nil {
			t.Fatal(err)
		}
		calls, links := Correlate(r)
		if len(calls) > 1 {
			several++
		}
		if len(links) > 0 {
			t.Errorf("%s: %+v", c.ID, links)
		}
	}
	if several == 0 {
		t.Error("no case has several calls")
	}
}
