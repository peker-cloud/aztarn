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
	// QualityNames returns the different names that the rows have in a column,
	// ordered.
	QualityNames(ctx context.Context, q QualityRange, of QualityName) ([]string, error)
	// ListCalls returns rows ordered by start time and UUID.
	ListCalls(ctx context.Context, q CallRange) (*CallPage, error)
	Days(ctx context.Context) ([]Day, error)
}

// QualityRange selects statistics with From <= at < To.
type QualityRange struct {
	Quarters bool // by quarter of an hour; otherwise by minute
	From, To time.Time
	// Scope of writeq.QualityKey. When it is empty, all rows are read, also
	// those of the tenants; Access has to be everything then.
	Scope string
	// Any of these names; all when empty. Without Tenants the rows are those
	// that count the calls of everybody, or with ByTenant those of all tenants.
	Nodes, Trunks, Destinations, Tenants []string
	ByTenant                             bool
	// Access has to be fulfilled by the names: a row does not tell whose the
	// calls are that it counts, beyond the names that it has.
	Access  access.Scope
	Timeout time.Duration // 0: storage.read_timeout
}

// QualityName is a column with a name.
type QualityName string

// Columns with names.
const (
	NameNode        QualityName = "node_id"
	NameTrunk       QualityName = "trunk"
	NameDestination QualityName = "destination"
	NameTenant      QualityName = "tenant"
)

// Valid tells whether it is one of the columns.
func (n QualityName) Valid() bool {
	return n == NameNode || n == NameTrunk || n == NameDestination || n == NameTenant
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

func (q *QualityRange) hasTrunk() bool {
	return q.Scope == writeq.ScopeTrunk || q.Scope == writeq.ScopeNodeTrunk
}

// Validate returns ErrInvalid for a range that no backend accepts. Who is
// limited can only read rows whose names are inside every limit.
func (q *QualityRange) Validate() error {
	if !q.From.Before(q.To) || q.Timeout < 0 || q.Scope == "" && (len(q.Tenants) > 0 || q.ByTenant) {
		return ErrInvalid
	}
	if q.Access.All() {
		return nil
	}
	within := func(names, limit []string) bool {
		return len(names) > 0 && !slices.ContainsFunc(names, func(n string) bool { return n == "" || !slices.Contains(limit, n) })
	}
	limits := q.Access.Limits()
	if q.Scope == "" || len(limits) == 0 {
		return ErrInvalid
	}
	for _, l := range limits {
		if !within(q.Nodes, l.Nodes) && !within(q.Tenants, l.Tenants) && !(q.hasTrunk() && within(q.Trunks, l.Trunks)) {
			return ErrInvalid
		}
	}
	return nil
}

// Filters are the columns that must have one of some names.
func (q *QualityRange) Filters() (out []QualityFilter) {
	var scope []string
	tenants, trunks := q.Tenants, q.Trunks
	if q.Scope != "" {
		// The rows are in the order of the tenant, the scope and the trunk.
		scope = []string{q.Scope}
		if len(tenants) == 0 && !q.ByTenant {
			tenants = []string{""}
		}
		if !q.hasTrunk() {
			trunks = []string{""}
		}
	}
	for _, f := range []QualityFilter{{"tenant", tenants, false}, {"scope", scope, false}, {"node_id", q.Nodes, false}, {"trunk", trunks, false}, {"destination", q.Destinations, false}} {
		if len(f.Values) > 0 {
			out = append(out, f)
		}
	}
	if q.ByTenant && len(tenants) == 0 {
		out = append(out, QualityFilter{"tenant", nil, true})
	}
	return out
}

// QualityFilter is a column that must have one of some values or, with Any,
// one that is not empty.
type QualityFilter struct {
	Column string
	Values []string
	Any    bool
}

// Has tells whether a value of the column passes.
func (f *QualityFilter) Has(value string) bool {
	return f.Any && value != "" || slices.Contains(f.Values, value)
}
