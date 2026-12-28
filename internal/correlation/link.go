// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"encoding/json"
	"slices"
	"time"
)

// State of a link.
type State string

// The states. Only the first two join legs.
const (
	Automatic State = "automatic"
	Confirmed State = "confirmed"
	Rejected  State = "rejected"
	Withdrawn State = "withdrawn"
)

// Joins tells whether a link with this state joins its legs.
func (s State) Joins() bool { return s == Automatic || s == Confirmed }

// MaxEvidence bounds the evidence of a link, as it is stored.
const MaxEvidence = 4 << 10

// Evidence is what a method saw. A field that the method does not have is
// absent.
type Evidence struct {
	Method Method `json:"method"`

	Name     string   `json:"name,omitempty"`  // of the header
	Value    string   `json:"value,omitempty"` // of the header
	Messages []uint32 `json:"messages,omitempty"`

	Message uint32 `json:"message,omitempty"`
	CallID  string `json:"call_id,omitempty"`

	Source string     `json:"source,omitempty"`
	Basis  string     `json:"basis,omitempty"`
	At     *time.Time `json:"at,omitempty"`

	Host       string   `json:"host,omitempty"`
	Nodes      []string `json:"nodes,omitempty"`
	Equal      int      `json:"equal,omitempty"`
	Compared   int      `json:"compared,omitempty"`
	DelayMS    *int64   `json:"delay_ms,omitempty"`
	InProgress bool     `json:"in_progress,omitempty"`

	Score    int      `json:"score,omitempty"`
	NextBest *int     `json:"next_best,omitempty"`
	Signals  []Signal `json:"signals,omitempty"`
	Version  int64    `json:"version,omitempty"`

	// Withdrawn is why the link was withdrawn: SharedValue, Ambiguous,
	// LowerScore or NotEnough.
	Withdrawn Reason `json:"withdrawn,omitempty"`
}

// same tells whether two pieces of evidence say the same.
func (e *Evidence) same(o *Evidence) bool {
	return e.Method == o.Method && e.Name == o.Name && e.Value == o.Value && e.Source == o.Source
}

// Signal is one part of a similarity.
type Signal struct {
	Name  string   `json:"name"`
	Value *float64 `json:"value,omitempty"` // 0 to 1; absent when it was not observed
}

// Link says that two legs belong to one call.
type Link struct {
	A, B       Ref // A started first
	Confidence int // percent; 0 when the method is deterministic
	Transfer   bool
	State      State
	Evidence   []Evidence // the most certain first
	FoundAt    time.Time
	Review     *Review // the last thing that a person said; nil when nobody did
}

// Review is who confirmed or rejected a link.
type Review struct {
	ByID, ByName, Note string
	At                 time.Time
}

// Method that is shown first.
func (l *Link) Method() Method {
	if len(l.Evidence) == 0 {
		return ""
	}
	return l.Evidence[0].Method
}

// Other end of a link.
func (l *Link) Other(id ID) Ref {
	if l.A.ID == id {
		return l.B
	}
	return l.A
}

// Side of a leg: 0 for A.
func (l *Link) side(id ID) int {
	if l.A.ID == id {
		return 0
	}
	return 1
}

// Add puts new evidence in the order of its certainty.
func (l *Link) Add(ev *Evidence, confidence int) bool {
	if slices.ContainsFunc(l.Evidence, func(e Evidence) bool { return e.same(ev) }) {
		return false
	}
	i := slices.IndexFunc(l.Evidence, func(e Evidence) bool { return e.Method.rank() > ev.Method.rank() })
	if i < 0 {
		i = len(l.Evidence)
	}
	l.Evidence = slices.Insert(slices.Clip(l.Evidence), i, *ev)
	if i == 0 {
		l.Confidence = confidence
	}
	return true
}

// EvidenceJSON is the evidence as it is stored: what is over the limit is
// left out, the least certain first.
func (l *Link) EvidenceJSON() json.RawMessage {
	for list := l.Evidence; ; list = list[:len(list)-1] {
		b, err := json.Marshal(list)
		if err != nil {
			panic(err) // only values that JSON has
		}
		if len(b) <= MaxEvidence || len(list) == 0 {
			return b
		}
	}
}
