// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// States of an acknowledgement.
const (
	FindingAcknowledged = "acknowledged"
	FindingPending      = "pending"
)

// MaxNote is the longest note, in characters.
const MaxNote = 500

// Acknowledgement says that somebody reviewed the findings of a rule in a
// call, or took that back (spec 006 data-model.md Acknowledgement). They are
// only added; the latest one counts.
type Acknowledgement struct {
	Call   CallRef // with its day
	Rule   string
	State  string
	ByID   string
	ByName string
	At     time.Time
	Note   string
}

// AcknowledgementReader reads who acknowledged the findings of calls.
type AcknowledgementReader interface {
	// Acknowledgements returns the latest one of each rule, without those
	// that were taken back. calls have their day and are at most MaxList.
	// timeout is that of a SearchStep.
	Acknowledgements(ctx context.Context, calls []CallRef, timeout time.Duration) (map[writeq.UUID][]Acknowledgement, error)
}

// Sequence gives identifiers that grow, also within a millisecond or when the
// clock goes back (UUID version 7 of RFC 9562). Its zero value is ready; it
// is not for several goroutines.
type Sequence struct{ last uint64 }

// Next returns the next one.
func (s *Sequence) Next(now time.Time) (u writeq.UUID) {
	s.last = max(s.last+1, uint64(now.UnixMilli())<<12)
	_, _ = rand.Read(u[8:])
	binary.BigEndian.PutUint64(u[:8], s.last>>12<<16|7<<12|s.last&0xfff)
	u[8] = u[8]&0x3f | 0x80
	return u
}
