// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/query"
)

// Provisional is a finding of a call in progress (006 data-model.md). The
// evaluation at the close replaces it.
type Provisional struct {
	Rule      string     `json:"rule"`
	Severity  string     `json:"severity"`
	Direction string     `json:"direction,omitempty"` // of the media that is missing; empty: both
	Since     time.Time  `json:"since"`
	Until     *time.Time `json:"until,omitempty"` // nil while it lasts
	Threshold Threshold  `json:"threshold"`
	// SuppressedBy is the ID of the suppression that it falls under.
	SuppressedBy string `json:"suppressed_by,omitempty"`
}

// Threshold that applied to a finding.
type Threshold struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	Set   bool    `json:"set"` // an administrator set or confirmed it
}

// Open tells whether it still lasts.
func (p Provisional) Open() bool { return p.Until == nil }

// Active tells whether it still lasts and is not suppressed.
func (p Provisional) Active() bool { return p.Open() && p.SuppressedBy == "" }

// Same tells whether both say the same.
func (p Provisional) Same(o Provisional) bool {
	return p.Rule == o.Rule && p.Severity == o.Severity && p.Direction == o.Direction && p.Since.Equal(o.Since) && p.Threshold == o.Threshold && p.SuppressedBy == o.SuppressedBy &&
		(p.Until == nil) == (o.Until == nil) && (p.Until == nil || p.Until.Equal(*o.Until))
}

// Highest returns the one with the highest severity that is not suppressed, or
// nil without any.
// Of two alike it is the one that still lasts.
func (r *IndexRow) Highest() *Provisional {
	var out *Provisional
	for i := range r.Provisional {
		p := &r.Provisional[i]
		if p.SuppressedBy == "" && (out == nil || rank(p) > rank(out)) {
			out = p
		}
	}
	return out
}

func rank(p *Provisional) int {
	n := 2 * slices.Index(query.Severities, p.Severity)
	if p.Open() {
		n++
	}
	return n
}
