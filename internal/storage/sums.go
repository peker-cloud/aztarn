// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Summer adds the counts per minute (spec 004 R-11).
type Summer interface {
	// SumAggregates adds counts by time step and group, ordered by both. A
	// step or group without counts is absent.
	SumAggregates(ctx context.Context, q SumStep) ([]Sum, error)
	// LargestGroups returns the keys of the groups with the largest counts
	// of the whole step range, the largest first. Groups of q is not used.
	LargestGroups(ctx context.Context, q SumStep, limit int) ([][]string, error)
}

// TransactionReader reads the traffic outside calls that is stored in full
// (spec 004 R-24).
type TransactionReader interface {
	// Transactions is Search over them.
	Transactions(ctx context.Context, q SearchStep) (*TransactionResult, error)
	// ReadTransaction reads one with its messages. One that is not stored,
	// or that s does not allow, has StateNotFound.
	ReadTransaction(ctx context.Context, id writeq.UUID, s access.Scope) (*StoredTransaction, error)
}

// Dimension is what counts are kept apart by.
type Dimension string

// Dimensions. A name is an outcome of calls or a method outside calls.
const (
	ByNode   Dimension = "node"
	BySource Dimension = "source"
	ByName   Dimension = "name"
)

// Bounds of a SumStep.
const (
	MaxTimeSteps  = 1500
	MaxGroups     = 100
	MaxDimensions = 2
	maxFilter     = 100
)

// SumStep selects counts and how they are added.
type SumStep struct {
	Type DayType // TypeMinute or TypeNonInvite
	// Scope is by the node that a count belongs to and, of calls, by their
	// tenants and trunks; the zero value allows nothing.
	Scope access.Scope
	// Bounds are whole minutes in ascending order. Time step i has the
	// minutes with Bounds[i] <= minute < Bounds[i+1].
	Bounds []time.Time
	By     []Dimension // none: everything is one group, with index 0
	// Groups are the keys that are kept apart, in the order of By. Counts of
	// other keys are added together as OtherGroups.
	Groups [][]string
	// Filters: any of the values; all when empty.
	Nodes, Sources, Names []string
	Timeout               time.Duration // storage.read_timeout when 0
}

// Validate returns ErrInvalid for a step that no backend accepts.
func (q *SumStep) Validate() error {
	if q.Type != TypeMinute && q.Type != TypeNonInvite || q.Timeout < 0 || len(q.Bounds) < 2 || len(q.Bounds) > MaxTimeSteps+1 ||
		len(q.By) > MaxDimensions || len(q.Groups) > MaxGroups || max(len(q.Nodes), len(q.Sources), len(q.Names)) > maxFilter {
		return ErrInvalid
	}
	for i, b := range q.Bounds {
		if !b.Equal(b.Truncate(time.Minute)) || i > 0 && !q.Bounds[i-1].Before(b) {
			return ErrInvalid
		}
	}
	for i, d := range q.By {
		if d != ByNode && d != BySource && d != ByName || slices.Contains(q.By[:i], d) {
			return ErrInvalid
		}
	}
	for _, g := range q.Groups {
		if len(g) != len(q.By) {
			return ErrInvalid
		}
	}
	return nil
}

// OtherGroups is Sum.Group of the groups that were added together.
const OtherGroups = -1

// Sum is the count of a group in a time step.
type Sum struct {
	Step  int // index of its start in SumStep.Bounds
	Group int // index in SumStep.Groups, or OtherGroups
	Count uint64
}

// TransactionRow is a stored transaction. Detail is always nil in it; times
// have microseconds.
type TransactionRow = writeq.NonInviteTx

// TransactionResult is what a step over transactions found.
type TransactionResult struct {
	Rows []TransactionRow
	More bool // the limit was reached, and the step has more
}

// StoredTransaction is a transaction as it was stored. A State of
// StateDetailUnreadable or StateDetailTooLarge still has its Row.
type StoredTransaction struct {
	State   State
	Row     TransactionRow
	Detail  *callv1.CallDetail // its messages; nil unless found
	Version string             // schema and dictionary of an unreadable block
}

// ValidateTransactions is SearchStep.Validate for Transactions.
func (q *SearchStep) ValidateTransactions() error {
	if q.Query == nil || q.Query.Place != query.Transactions || q.Timeout < 0 {
		return ErrInvalid
	}
	return validRange(q.From, q.To, q.Limit)
}

// TransactionValues are the values of a transaction for the evaluator of
// the search language.
func TransactionValues(r *TransactionRow) *query.Values {
	party := func(uri *string) query.Party {
		if uri == nil {
			return query.Party{}
		}
		return query.NewParty(query.UserPart(*uri))
	}
	return &query.Values{
		From: party(r.FromURI), To: party(r.ToURI), Src: &r.Src, Dst: &r.Dst, Nodes: []string{r.Node}, Code: r.FinalStatus, Method: &r.Method,
	}
}

// Decode sets the transaction and reads its block; nil is one that was over
// the limit.
func (t *StoredTransaction) Decode(row *TransactionRow, dict uint32, block []byte) error {
	t.State, t.Row = StateFound, *row
	if block == nil {
		t.State = StateDetailTooLarge
		return nil
	}
	d, err := calldetail.DecodeDetail(calldetail.Block{Schema: calldetail.Schema, DictID: dict, Data: block})
	if u, ok := errors.AsType[*calldetail.Unreadable](err); ok {
		t.State, t.Version = StateDetailUnreadable, u.Version()
		return nil
	}
	t.Detail = d
	return err
}
