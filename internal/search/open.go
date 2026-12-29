// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// Where a call is.
const (
	CallLive    = "live"
	CallClosing = "closing" // closed, and waiting to be stored
	CallStored  = "stored"
)

// OpenedCall is a call wherever it is. Where is empty when it is unknown or
// outside the scope, and its State is then StateNotFound.
type OpenedCall struct {
	Where string
	storage.StoredCall

	Provisional []live.Provisional // findings so far of a call in progress
}

// CallReader reads one stored call.
type CallReader interface {
	ReadCall(ctx context.Context, ref storage.CallRef, s access.Scope) (*storage.StoredCall, error)
}

// Opener finds a call in the live index, then in the write queue, then in
// the storage: the way that it moves, so it is never missed in between
// (R-10).
type Opener struct {
	Index   *live.Index
	Shards  []*assembly.Shard
	Closer  *closer.Closer
	Queue   *writeq.Queue
	Storage CallReader // nil without a database
	Clock   clock.Clock
}

// Open returns a call. A call outside the scope takes the same way as an
// unknown one. assembly.ErrCopies: try again.
func (o *Opener) Open(ctx context.Context, id writeq.UUID, s access.Scope) (*OpenedCall, error) {
	return o.OpenOn(ctx, storage.CallRef{UUID: id}, s)
}

// OpenOn is Open for a call whose storage day is known.
func (o *Opener) OpenOn(ctx context.Context, ref storage.CallRef, s access.Scope) (*OpenedCall, error) {
	id := ref.UUID
	if row, shard, ok := o.Index.Find(id.String()); ok && s.Allows(row.Places()) {
		c, err := o.Shards[shard].CopyCall(ctx, row.CallID, assembly.UUID(id))
		if err != nil {
			return nil, err
		}
		if c != nil {
			return o.live(c), nil
		}
	}
	rec, late := o.Queue.Find(id)
	if rec != nil && s.Allows(rec.Places()) {
		return waiting(rec, late), nil
	}
	out := &OpenedCall{StoredCall: storage.StoredCall{State: storage.StateNotFound}}
	if o.Storage == nil {
		return out, nil
	}
	c, err := o.Storage.ReadCall(ctx, ref, s)
	if err != nil {
		return nil, err
	}
	out.StoredCall = *c
	if c.State != storage.StateNotFound {
		out.Where = CallStored
		addLate(&out.StoredCall, late)
	}
	return out, nil
}

func (o *Opener) live(c *assembly.Call) *OpenedCall {
	c.ClosedAt = o.Clock.Now()
	row, detail := o.Closer.View(c)
	row.DurationMS = nil // it goes on
	return &OpenedCall{Where: CallLive, Provisional: c.Provisional(), StoredCall: storage.StoredCall{State: storage.StateFound, Row: inMicroseconds(row), Detail: detail}}
}

// waiting reads a record of the queue as the storage will answer it.
func waiting(r *writeq.CallRecord, late []*writeq.LateAddition) *OpenedCall {
	out := &OpenedCall{Where: CallClosing, StoredCall: storage.StoredCall{State: storage.StateFound, Row: inMicroseconds(r)}}
	if len(r.Detail) > calldetail.MaxBlock {
		out.State = storage.StateDetailTooLarge
	} else if d, err := calldetail.DecodeDetail(calldetail.Block{Schema: calldetail.Schema, DictID: r.DetailDictID, Data: r.Detail}); err == nil {
		out.Detail = d
	} else {
		out.State = storage.StateDetailUnreadable
		version(&out.StoredCall, err)
	}
	addLate(&out.StoredCall, late)
	return out
}

func version(c *storage.StoredCall, err error) {
	if u, ok := errors.AsType[*calldetail.Unreadable](err); ok {
		c.Version = u.Version()
	}
}

// addLate adds the late additions that wait in the queue. One can have been
// stored since it was looked up there.
func addLate(c *storage.StoredCall, late []*writeq.LateAddition) {
	for _, a := range late {
		if len(a.Detail) > calldetail.MaxBlock || slices.ContainsFunc(c.Additions, func(have *callv1.LateAddition) bool { return bytes.Equal(have.GetUuid(), a.UUID[:]) }) {
			continue
		}
		d, err := calldetail.DecodeLate(calldetail.Block{Schema: calldetail.Schema, DictID: a.DetailDictID, Data: a.Detail})
		if err != nil {
			version(c, err) // the call itself stays readable
			continue
		}
		c.Additions = append(c.Additions, d)
	}
	rows.SortAdditions(c.Additions)
}

// inMicroseconds returns the row as the databases keep it, so that a call
// does not change when it is stored.
func inMicroseconds(r *writeq.CallRecord) storage.CallRow {
	row := *r
	row.Detail, row.DetailDictID = nil, 0
	row.FirstAt, row.LastAt = row.FirstAt.Truncate(time.Microsecond), row.LastAt.Truncate(time.Microsecond)
	if row.AnswerAt != nil {
		row.AnswerAt = new(row.AnswerAt.Truncate(time.Microsecond))
	}
	return row
}
