// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"errors"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Errors of a backend. Backends wrap them; test with errors.Is.
var (
	// ErrPaused: the free-space or size limit is reached; nothing was
	// stored and the batch can be written later.
	ErrPaused error = &reasonError{"storage: writes are paused", "paused"}
	// ErrUnavailable: the storage does not answer; try again.
	ErrUnavailable error = &reasonError{"storage: not available", "unavailable"}
	// ErrTimeout: a read exceeded storage.read_timeout.
	ErrTimeout = errors.New("storage: read time limit exceeded")
	// ErrInvalid: the request is not valid, such as a limit out of range.
	ErrInvalid = errors.New("storage: request not valid")
)

// reasonError also names itself for counters (writeq reads Reason).
type reasonError struct{ msg, reason string }

func (e *reasonError) Error() string  { return e.msg }
func (e *reasonError) Reason() string { return e.reason }

// MaxList is the largest page of a list.
const MaxList = 1000

// Writer stores closed calls. It is the collector's writeq.CallSink.
type Writer interface {
	// Write stores a batch completely or not at all, and returns once it
	// is committed. A record that is already stored is skipped without
	// error. ErrPaused: the free-space limit was reached; try again later.
	Write(ctx context.Context, batch []writeq.Record) error
	// Acknowledge stores an acknowledgement once it returns. ErrDayDropped:
	// the day of the call keeps none.
	Acknowledge(ctx context.Context, a Acknowledgement) error
	LinkWriter
	Ready(ctx context.Context) error
}

// Reader reads stored calls. Every read ends within storage.read_timeout.
type Reader interface {
	Searcher
	Summer
	TransactionReader
	QualityReader
	AcknowledgementReader
	LinkReader
	// ReadCall reads one row, its detail block and its late additions. A
	// call that is not stored, or that s does not allow, is a result with
	// StateNotFound, not an error.
	ReadCall(ctx context.Context, ref CallRef, s access.Scope) (*StoredCall, error)
	// ReadAggregates returns the values per minute, corrections included.
	ReadAggregates(ctx context.Context, q AggregateRange) (*AggregatePage, error)
}

// Maintainer changes what days are stored. Only internal/storage and the
// aztarn storage commands use it: it decides nothing, the caller does.
type Maintainer interface {
	// Version returns the schema version that is stored and the one this
	// binary knows.
	Version(ctx context.Context) (stored, known int, err error)
	// Migrate applies the pending migrations and returns their number.
	Migrate(ctx context.Context) (int, error)
	// Prepare makes days ready to be written for every data type. A day
	// that exists is left as it is.
	Prepare(ctx context.Context, days ...Date) error
	// Freeze gives a complete day its final form and measures it. A day
	// that is already frozen is only reported.
	Freeze(ctx context.Context, t DayType, d Date) (DaySize, error)
	// MarkArchived records a confirmed upload.
	// entry is the part of the manifest about this type.
	MarkArchived(ctx context.Context, t DayType, d Date, checksum [32]byte, entry []byte) error
	// ReadDay reads one table of a stored day, in the order of the archive
	// or else of the key. fn must not keep the row.
	ReadDay(ctx context.Context, t *DayTable, d Date, sorted bool, fn func(row []any) error) error
	// Drop removes exactly one type of one day and returns the size it had.
	// It never deletes rows, and a drop that was interrupted is finished by
	// the next one.
	Drop(ctx context.Context, t DayType, d Date, reason DropReason) (DaySize, error)
	// Measure returns the stored bytes, with indexes, per data type.
	Measure(ctx context.Context) (map[DayType]int64, error)
	Days(ctx context.Context) ([]Day, error)
	// Lock excludes other maintenance runs until release is called; ok is
	// false while another one is in progress.
	Lock(ctx context.Context) (release func(), ok bool, err error)
	// RecordJob adds a finished step to the history, which keeps the newest
	// MaxJobs.
	RecordJob(ctx context.Context, j Job) error
	// TrimHistory forgets the days that were dropped before t.
	TrimHistory(ctx context.Context, before time.Time) error
}

// CallRef names a call. Day may be zero when it is not known.
type CallRef = writeq.CallRef

// Cursor is a position in a list of calls: after this one.
type Cursor struct {
	Start time.Time
	UUID  writeq.UUID
}

// CallRange selects calls with From <= start < To.
type CallRange struct {
	From, To time.Time
	After    *Cursor // nil for the first page
	Limit    int     // 1–MaxList
}

// Validate returns ErrInvalid for a range that no backend accepts.
func (q CallRange) Validate() error { return validRange(q.From, q.To, q.Limit) }

func validRange(from, to time.Time, limit int) error {
	if limit < 1 || limit > MaxList || !from.Before(to) {
		return ErrInvalid
	}
	return nil
}

// CallRow is the summary row of a call. Detail is always nil in it; times
// have microseconds.
type CallRow = writeq.CallRecord

// RTPTotals are the RTP counters of one direction of a call.
type RTPTotals = writeq.RTPTotals

// CallPage is one page of a list.
type CallPage struct {
	Rows []CallRow
	Next *Cursor // nil when the range has no more calls
}

// State is the result of reading a call.
type State string

// States of a read.
const (
	StateFound            State = "found"
	StateDetailExpired    State = "detail_expired"    // the row is stored, its detail day was dropped
	StateDetailUnreadable State = "detail_unreadable" // damaged or written by a newer version (AZ-1220)
	StateDetailTooLarge   State = "detail_too_large"  // the block was over the limit and not stored
	StateNotFound         State = "not_found"
)

// StoredCall is a call as it was stored.
type StoredCall struct {
	State      State
	Row        CallRow            // zero when not found
	Detail     *callv1.CallDetail // nil unless found
	Additions  []*callv1.LateAddition
	Rehydrated bool
	Archived   bool   // the archive holds this day
	Version    string // schema and dictionary of an unreadable block
}

// AggregateRange selects minutes with From <= minute < To.
type AggregateRange struct {
	Type     DayType // TypeMinute or TypeNonInvite
	From, To time.Time
	After    *AggregateValue // the last value of the previous page
	Limit    int             // 1–MaxList
}

// Validate returns ErrInvalid for a range that no backend accepts.
func (q AggregateRange) Validate() error {
	if q.Type != TypeMinute && q.Type != TypeNonInvite {
		return ErrInvalid
	}
	return validRange(q.From, q.To, q.Limit)
}

// AggregateValue is the count of one minute: the sum of its row and its
// corrections.
type AggregateValue struct {
	Minute     time.Time
	Node       string
	SourceAddr string
	Name       string
	Count      uint64
}

// AggregatePage is one page of aggregates, ordered by minute, node, source
// address and name.
type AggregatePage struct {
	Values []AggregateValue
	Next   *AggregateValue // nil when the range has no more values
}

// DayType is a kind of data with its own days and retention.
type DayType string

// Data types.
const (
	TypeCall        DayType = "call"
	TypeDetail      DayType = "detail" // with late additions
	TypeMinute      DayType = "minute"
	TypeNonInvite   DayType = "non_invite"
	TypeNonInviteTx DayType = "non_invite_tx"
	// TypeQualityMinute are the statistics per minute. Those per quarter of
	// an hour belong to TypeMinute.
	TypeQualityMinute DayType = "quality_minute"
	// TypeFindingAck are the acknowledgements of findings, by the day of
	// their call. Such a day is never frozen.
	TypeFindingAck DayType = "finding_ack"
	// TypeLegLink are the links of calls with others, by the day of the call
	// (spec 007). Such a day is never frozen.
	TypeLegLink DayType = "leg_link"
)

// DayTypes lists every data type.
var DayTypes = []DayType{TypeCall, TypeDetail, TypeMinute, TypeNonInvite, TypeNonInviteTx, TypeQualityMinute, TypeFindingAck, TypeLegLink}

// DayState is the state of a stored day.
type DayState string

// Day states. Open and complete follow from the clock and are not stored;
// DayRule.State computes them.
const (
	DayPrepared DayState = "prepared"
	DayOpen     DayState = "open"
	DayComplete DayState = "complete"
	DayFrozen   DayState = "frozen"
	DayArchived DayState = "archived"
	DayDropped  DayState = "dropped"
)

// Origins of a day.
const (
	OriginLive       = "live"
	OriginRehydrated = "rehydrated"
)

// DropReason tells why a day was dropped.
type DropReason string

// Drop reasons.
const (
	DropRetention DropReason = "retention"
	DropEarly     DropReason = "early"
	DropExpired   DropReason = "expired_rehydration"
)

// Day is one data type of one day (data-model.md Storage day). Values that
// are not known are nil.
type Day struct {
	Type       DayType
	Day        Date
	State      DayState
	Origin     string
	MinStart   *time.Time // calls only: the start times stored in this day
	MaxStart   *time.Time
	Rows       *int64 // measured when frozen
	Bytes      *int64
	PreparedAt *time.Time
	FrozenAt   *time.Time
	ArchivedAt *time.Time
	DroppedAt  *time.Time
	ExpiresAt  *time.Time // rehydrated days only
	Checksum   []byte     // of the content in the archive
	Entry      []byte     // of the archive manifest
	DropReason DropReason // empty unless dropped
}

// DaySize is the measured size of one type of one day. Rows is nil when
// they were not counted.
type DaySize struct {
	Rows  *int64
	Bytes int64 // with indexes
}

// JobKind is a maintenance step (data-model.md Storage job).
type JobKind string

// Job kinds.
const (
	JobMigrate   JobKind = "migrate"
	JobPrepare   JobKind = "prepare"
	JobDrop      JobKind = "drop"
	JobFreeze    JobKind = "freeze"
	JobArchive   JobKind = "archive"
	JobRehydrate JobKind = "rehydrate"
	JobBackup    JobKind = "backup"
	JobRestore   JobKind = "restore"
)

// Job results.
const (
	JobOK     = "ok"
	JobFailed = "failed"
)

// History limits (data-model.md).
const (
	MaxJobs        = 10_000
	DroppedHistory = 396 * 24 * time.Hour // 13 months
)

// Job is a finished maintenance step. Type and Day are empty when the step
// is not about one.
type Job struct {
	Kind      JobKind
	Type      DayType
	Day       Date
	StartedAt time.Time
	EndedAt   time.Time
	Result    string
	Code      string // AZ code of a failed step
	Rows      *int64
	Bytes     *int64
}

// JobSummary tells about the last maintenance.
type JobSummary struct {
	At     time.Time // end of the newest step
	Failed int       // steps of the last day whose newest try failed
}
