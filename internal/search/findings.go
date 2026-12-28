// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// States of a finding in the list of findings.
const (
	FindingsPending      = "pending" // not suppressed, and nobody acknowledged it
	FindingsAcknowledged = "acknowledged"
	FindingsSuppressed   = "suppressed"
	FindingsAll          = "all"
)

// FindingStates are all, the default first.
var FindingStates = []string{FindingsPending, FindingsAcknowledged, FindingsSuppressed, FindingsAll}

// findingsLook is the least that a step of the list of findings reads: many
// calls of a step can have another state.
const findingsLook = 100

// FindingFilter chooses calls by one of their findings, which has all of it.
type FindingFilter struct {
	State    string          // of FindingStates
	Rule     string          // empty: any
	Severity writeq.Severity // at least; 0: any
}

// text identifies the filter in a cursor.
func (f *FindingFilter) text() string {
	return "\x00" + f.State + "\x00" + f.Rule + "\x00" + strconv.Itoa(int(f.Severity))
}

// query is what the storage can tell of the filter: every call that it leaves
// out has no such finding.
func (f *FindingFilter) query() (*query.Query, error) {
	text := "-finding:none"
	if f.State == FindingsPending {
		text = "-severity:none"
		if f.Severity > 0 {
			text = "severity:" + strings.Join(query.Severities[f.Severity-1:], " OR severity:")
			text = "(" + text + ")"
		}
	}
	if f.Rule != "" {
		text += " finding:" + f.Rule
	}
	return query.Parse(text, query.Calls)
}

// has tells whether a call has a finding of the filter.
func (f *FindingFilter) has(r *storage.CallRow, acks []storage.Acknowledgement) bool {
	return slices.ContainsFunc(r.Findings, func(x writeq.Finding) bool {
		if f.Rule != "" && x.Rule != f.Rule || x.Severity < f.Severity {
			return false
		}
		acknowledged := slices.ContainsFunc(acks, func(a storage.Acknowledgement) bool { return a.Rule == x.Rule })
		switch f.State {
		case FindingsPending:
			return x.SuppressedBy == "" && !acknowledged
		case FindingsAcknowledged:
			return acknowledged
		case FindingsSuppressed:
			return x.SuppressedBy != ""
		}
		return true
	})
}

// Findings returns one page of the calls with findings, as Calls does.
func (s *Searcher) Findings(ctx context.Context, r Request, f FindingFilter) (*Page, error) {
	r.findings = &f
	return s.search(ctx, r, query.Calls)
}

// keep keeps the rows of a step that the filter chooses, up to a full page.
func (w *walk) keep(ctx context.Context, found *storage.SearchResult, timeout time.Duration) (full bool, err error) {
	refs := make([]storage.CallRef, len(found.Rows))
	for i := range found.Rows {
		refs[i] = storage.CallRef{UUID: found.Rows[i].UUID, Day: found.Rows[i].Day}
	}
	acks, err := w.s.o.Storage.Acknowledgements(ctx, refs, timeout)
	if err != nil {
		return false, err
	}
	for i := range found.Rows {
		r := &found.Rows[i]
		if len(w.calls) == w.limit {
			return true, nil
		}
		w.seen = &storage.Cursor{Start: r.FirstAt, UUID: r.UUID}
		if w.findings.has(r, acks[r.UUID]) {
			w.calls = append(w.calls, *r)
			if a := acks[r.UUID]; len(a) > 0 {
				w.acks[r.UUID] = a
			}
		}
	}
	return found.More && len(w.calls) == w.limit, nil
}
