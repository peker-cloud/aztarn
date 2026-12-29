// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"errors"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
)

// ErrDayDropped: a day that the read had chosen was dropped before it was
// read. What was read is not complete, so nothing of it is returned.
var ErrDayDropped = errors.New("storage: a day was dropped during the read")

// Searcher is the part of Reader that runs searches (spec 004
// contracts/storage-reading.md).
type Searcher interface {
	// Search runs one step: the calls of [From, To) that match, newest
	// first by start time and UUID.
	Search(ctx context.Context, q SearchStep) (*SearchResult, error)
}

// SearchStep is one step of a search.
type SearchStep struct {
	Query    *query.Query // for stored calls
	Scope    access.Scope // the zero value allows nothing
	From, To time.Time
	Before   *Cursor       // only calls that come after this one, which are older
	Limit    int           // 1–MaxList
	Timeout  time.Duration // of this step; storage.read_timeout when 0
}

// Validate returns ErrInvalid for a step that no backend accepts.
func (q *SearchStep) Validate() error {
	if q.Query == nil || q.Query.Place != query.Calls && q.Query.Place != query.DeepSearch || q.Timeout < 0 {
		return ErrInvalid
	}
	return validRange(q.From, q.To, q.Limit)
}

// SearchResult is what a step found.
type SearchResult struct {
	Rows []CallRow
	More bool // the limit was reached, and the step has more calls
}

// QueryValues are the values of a stored call for the evaluator of the
// search language.
func QueryValues(r *CallRow) *query.Values {
	v := &query.Values{
		Call: r.UUID.String(),
		From: query.Party{User: r.Caller, Digits: r.CallerDigits}, To: query.Party{User: r.Callee, Digits: r.CalleeDigits},
		CallID: &r.CallID, Src: r.Src, Dst: r.Dst, Nodes: r.Nodes, UserAgents: r.UserAgents, Codecs: r.Codecs,
		Code: r.FinalStatus, Duration: r.DurationMS, Ended: &r.LastAt, SRD: r.SetupMS, ReleasedBy: r.ReleasedBy, Q850Cause: r.Q850Cause, Partial: &r.Partial,
	}
	for i, t := range [...]*RTPTotals{r.RTPFwd, r.RTPRev} {
		if t != nil {
			v.Jitter[i], v.Loss[i] = t.JitterUS, query.Loss(t.Packets, t.Lost)
		}
	}
	v.FirstNode, v.Media, v.Analyzed, v.Findings, v.Severity = r.CountNode, r.MediaClass, r.AnalysisRef != nil, r.FindingRules, (*int)(r.FindingSeverity)
	v.TrunkIn, v.TrunkOut, v.Destination = r.Trunk, r.TrunkOut, r.Destination
	v.Tenant, v.TenantOut = r.Tenant, r.TenantOut
	if r.MOSx100 != nil {
		v.MOS = new(float64(*r.MOSx100) / 100)
	}
	return v
}
