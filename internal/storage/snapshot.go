// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"io"
)

// Part is one piece of the stored data in a backup (contracts/backup-format.md).
type Part struct {
	// Name starts with ops/ or calls/.
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Rows that end in this part.
	Rows int64 `json:"rows,omitempty"`
	// Columns of a table, in the order of the data.
	Columns []string `json:"columns,omitempty"`
}

// Snapshot is the stored data at one moment, for a backup. Writes go on
// while it is open; days are neither closed nor dropped.
type Snapshot interface {
	Schema() int // stored schema version
	// Write calls put for every part. The reader ends after Part.Size
	// bytes and is valid until put returns.
	Write(ctx context.Context, put func(Part, io.Reader) error) error
	// RecordJob ends the snapshot and records the backup in the history.
	RecordJob(ctx context.Context, j Job) error
	Close() error
}

// NextPart returns the next part of a backup, and io.EOF after the last. A
// part must be read to its end.
type NextPart func() (*Part, io.Reader, error)

// Load is what a Restorer loads.
type Load struct {
	Schema int  // version of the data
	Calls  bool // the backup has the call data
	Bytes  int64
	Next   NextPart
}

// Restorer replaces the stored data. It excludes the collector and
// maintenance while it is open.
type Restorer interface {
	// Empty reports that nothing is stored.
	Empty(ctx context.Context) (bool, error)
	// Load replaces everything stored and then migrates it to the version
	// of this program. After an error in the middle the storage does not open
	// until a restore succeeds.
	Load(ctx context.Context, l Load) error
	RecordJob(ctx context.Context, j Job) error
	Close() error
}
