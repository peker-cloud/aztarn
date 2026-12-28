// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"encoding/json"
	"time"
)

// CallRef names a call. Day may be zero when it is not known.
type CallRef struct {
	UUID UUID
	Day  Date
}

// Link is one side of a link between two calls (spec 007). Rows are only
// added: the one with the highest identifier of a pair counts. A day that
// keeps no links leaves the row out.
type Link struct {
	ID         UUID
	Call       CallRef
	Other      CallRef
	First      bool // Call started before Other
	Method     string
	Kind       string
	Confidence int // percent; 0 when it is not probable
	Transfer   bool
	State      string
	Evidence   json.RawMessage
	FoundAt    time.Time // of the link; the same in every row of the pair
	At         time.Time // of this row
	ByID       string    // who reviewed it; empty when nobody
	ByName     string
	Note       string
}

// linkOverhead approximates the fields of a link in bytes.
const linkOverhead = 256

// Keys implements Record.
func (l *Link) Keys() []string { return []string{"link:" + l.ID.String()} }

// Size implements Record.
func (l *Link) Size() int { return linkOverhead + len(l.Evidence) + len(l.Note) }
func (*Link) isRecord()   {}
