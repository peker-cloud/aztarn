// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// MaxBackground is how many reads of a Background run at the same time.
const MaxBackground = 4

// MaxDetails is the most calls of one Details.
const MaxDetails = MaxList

// Background reads for jobs, such as deep searches. It has connections of
// its own, so that it never takes the turn of a search, and it keeps at most
// one processor of the database busy for each read (spec 004 R-12).
type Background interface {
	// Search finds what that of a Reader finds. Its rows have only UUID,
	// Day, FirstAt and Nodes.
	Searcher
	Days(ctx context.Context) ([]Day, error)
	// Details reads the blocks of calls of one day, with their late
	// additions, in no order. A call without a stored block gets none.
	// Late additions are looked for in the day of the call and in the ones
	// next to it. fn must not keep a block; its error ends the read and is
	// returned. ErrDayDropped: the details of the day were dropped
	// meanwhile.
	Details(ctx context.Context, day Date, calls []writeq.UUID, fn func(*DetailBlock) error) error
	// Release ends the connections until the next read.
	Release()
}

// DetailBlock is a stored block of a call.
type DetailBlock struct {
	Call  writeq.UUID
	Late  bool             // of a late addition
	Block calldetail.Block // without Data when it was over the limit and not stored
}
