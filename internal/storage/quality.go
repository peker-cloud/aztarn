// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// QualityReader reads the statistics of calls, and what they are made of.
type QualityReader interface {
	// ReadQuality calls fn with each stored row, in no order. A time and
	// combination can have several ones, whose sum is its value. fn must not
	// keep the row.
	ReadQuality(ctx context.Context, q QualityRange, fn func(*writeq.QualityRow) error) error
	// QualityNames returns the different names that the rows have in the
	// column of their scope, ordered: the trunk of ScopeTrunk and
	// ScopeNodeTrunk, for example.
	QualityNames(ctx context.Context, q QualityRange) ([]string, error)
	// ListCalls returns rows ordered by start time and UUID.
	ListCalls(ctx context.Context, q CallRange) (*CallPage, error)
	Days(ctx context.Context) ([]Day, error)
}

// QualityRange selects statistics with From <= at < To.
type QualityRange struct {
	Quarters bool // by quarter of an hour; otherwise by minute
	From, To time.Time
	Scope    string // of writeq.QualityKey; all when empty
	// Any of these names; all when empty.
	Nodes, Trunks, Destinations []string
	Access                      access.Scope
	Timeout                     time.Duration // 0: storage.read_timeout
}

// Type is the data type that has the rows.
func (q *QualityRange) Type() DayType {
	if q.Quarters {
		return TypeMinute
	}
	return TypeQualityMinute
}

// Table is the name of the table that has the rows.
func (q *QualityRange) Table() string {
	if q.Quarters {
		return "quality_quarter"
	}
	return "quality_minute"
}

// Column is the one that tells the rows of the scope apart.
func (q *QualityRange) Column() string {
	switch q.Scope {
	case writeq.ScopeNode:
		return "node_id"
	case writeq.ScopeTrunk, writeq.ScopeNodeTrunk:
		return "trunk"
	case writeq.ScopeDestination, writeq.ScopeNodeDestination:
		return "destination"
	}
	return ""
}

// Validate returns ErrInvalid for a range that no backend accepts. Who is
// limited to nodes can only read rows that have one.
func (q *QualityRange) Validate() error {
	byNode := slices.Contains([]string{writeq.ScopeNode, writeq.ScopeNodeTrunk, writeq.ScopeNodeDestination}, q.Scope)
	if !q.From.Before(q.To) || q.Timeout < 0 || !q.Access.All() && !byNode {
		return ErrInvalid
	}
	return nil
}

// Filters are the columns that must have one of some names. ok is false when
// no row can be read.
func (q *QualityRange) Filters() (out []QualityFilter, ok bool) {
	nodes := q.Nodes
	if !q.Access.All() {
		if nodes = q.Access.List(); len(q.Nodes) > 0 {
			nodes = slices.DeleteFunc(nodes, func(n string) bool { return !slices.Contains(q.Nodes, n) })
		}
		if len(nodes) == 0 {
			return nil, false
		}
	}
	var scope []string
	if q.Scope != "" {
		scope = []string{q.Scope}
	}
	trunks := q.Trunks
	if q.Scope != "" && q.Scope != writeq.ScopeTrunk && q.Scope != writeq.ScopeNodeTrunk {
		trunks = []string{""} // the index begins with the scope and the trunk
	}
	for _, f := range []QualityFilter{{"scope", scope}, {"node_id", nodes}, {"trunk", trunks}, {"destination", q.Destinations}} {
		if len(f.Values) > 0 {
			out = append(out, f)
		}
	}
	return out, true
}

// QualityFilter is a column that must have one of some values.
type QualityFilter struct {
	Column string
	Values []string
}
