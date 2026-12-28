// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Limits of a link (spec 007 data-model.md Link).
const (
	MaxLinkEvidence = 4 << 10
	// LinkLead is how long before its link a call can have started: a review
	// list looks at the days of the calls, not of the links.
	LinkLead = 8 * 24 * time.Hour
)

// Link is one side of a link between two calls.
type Link = writeq.Link

// LinkCursor is a position in the list of links: before this one.
type LinkCursor struct {
	FoundAt time.Time
	ID      writeq.UUID
}

// LinkRange selects links that need or had a review: the probable ones, and
// those of any kind that somebody reviewed or that were withdrawn. The newest
// is first.
type LinkRange struct {
	From, To        time.Time // From <= found < To
	State           string    // empty: any
	Method          string    // empty: any
	ConfidenceBelow int       // 0: any
	After           *LinkCursor
	Limit           int // 1–MaxList
}

// Validate returns ErrInvalid for a range that no backend accepts.
func (q LinkRange) Validate() error { return validRange(q.From, q.To, q.Limit) }

// Whole is the range without its pages.
func (q LinkRange) Whole() LinkRange {
	q.After, q.Limit = nil, 1
	return q
}

// Days are the days of the calls whose links can be in the range.
func (q LinkRange) Days() (from, to Date) {
	return DateOf(q.From.Add(-LinkLead)), DateOf(q.To.Add(24 * time.Hour))
}

// LinkWriter adds rows of links.
type LinkWriter interface {
	// AddLinks stores the rows at once or none. A row that is already stored
	// is skipped, and so is one whose day keeps none: kept tells which have a
	// day. ErrPaused: the free-space limit was reached; try again later.
	AddLinks(ctx context.Context, rows []Link) (kept []bool, err error)
}

// LinkReader reads the links of stored calls.
type LinkReader interface {
	// Links returns the current link of each pair, from the side of the calls
	// that are given and by identifier of the other one, whatever its state.
	// calls have their day and are at most MaxList. timeout is that of a
	// SearchStep.
	Links(ctx context.Context, calls []CallRef, timeout time.Duration) (map[writeq.UUID][]Link, error)
	// ReadRows returns the summary rows of calls whose day is known, at most
	// MaxList, in no order. Those that are not stored any more are absent.
	ReadRows(ctx context.Context, calls []CallRef, timeout time.Duration) ([]CallRow, error)
	// ListLinks returns a page of links from the side of the call that
	// started first, and the position after it, nil at the end.
	ListLinks(ctx context.Context, q LinkRange, timeout time.Duration) ([]Link, *LinkCursor, error)
	// CountLinks counts those that ListLinks would return in all its pages.
	// Limit and After have no effect.
	CountLinks(ctx context.Context, q LinkRange, timeout time.Duration) (int64, error)
}

// CutLinks ends a page that was read with one link more than limit.
func CutLinks(l []Link, limit int) ([]Link, *LinkCursor) {
	if len(l) <= limit {
		return l, nil
	}
	return l[:limit], &LinkCursor{FoundAt: l[limit-1].FoundAt, ID: l[limit-1].ID}
}
