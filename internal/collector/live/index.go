// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"sync"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
)

// MaxRows is the largest live query answer (data-model.md Bounds).
const MaxRows = 1000

// Part is one shard's slice of the live index. The shard writes it; queries
// read every part.
type Part struct {
	mu   sync.RWMutex
	rows map[string]*IndexRow
	rev  uint64
	peak int // most rows since the map was last rebuilt
}

// compactMin is the peak below which a map is never rebuilt.
const compactMin = 1024

// Put stores or replaces a call's row, which must not change afterwards. It
// returns the row before.
func (p *Part) Put(r *IndexRow) (prev *IndexRow) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rev++
	r.Rev, prev = p.rev, p.rows[r.CallUUID]
	p.rows[r.CallUUID] = r
	p.peak = max(p.peak, len(p.rows))
	return prev
}

// Delete removes a call and returns its last row.
func (p *Part) Delete(uuid string) (last *IndexRow) {
	p.mu.Lock()
	defer p.mu.Unlock()
	last = p.rows[uuid]
	delete(p.rows, uuid)
	// A map keeps its peak size: rebuild it once it holds less than a
	// quarter of that, so memory returns after a burst of calls.
	if p.peak >= compactMin && len(p.rows) < p.peak/4 {
		rows := make(map[string]*IndexRow, len(p.rows))
		for k, v := range p.rows {
			rows[k] = v
		}
		p.rows, p.peak = rows, len(rows)
	}
	return last
}

// Len returns the number of rows.
func (p *Part) Len() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.rows)
}

// Index is the live index of active calls, one part per shard (R-12).
type Index struct{ parts []*Part }

// NewIndex returns an index with one part per shard.
func NewIndex(shards int) *Index {
	ix := &Index{parts: make([]*Part, shards)}
	for i := range ix.parts {
		ix.parts[i] = &Part{rows: map[string]*IndexRow{}}
	}
	return ix
}

// Part returns shard i's part.
func (ix *Index) Part(i int) *Part { return ix.parts[i] }

// Find returns the row of an active call and the shard that has it.
func (ix *Index) Find(uuid string) (r *IndexRow, shard int, ok bool) {
	for i, p := range ix.parts {
		p.mu.RLock()
		r = p.rows[uuid]
		p.mu.RUnlock()
		if r != nil {
			return r, i, true
		}
	}
	return nil, 0, false
}

// Query returns the rows that match, the newest calls first. more tells that
// limit left some out; at most MaxRows are returned.
func (ix *Index) Query(q *query.Query, s access.Scope, limit int) (rows []*IndexRow, more bool) {
	if limit <= 0 || limit > MaxRows {
		limit = MaxRows
	}
	rows = ix.current(q, s)
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}

// Rows returns every row that a scope allows, in no order.
func (ix *Index) Rows(s access.Scope) iter.Seq[*IndexRow] {
	return func(yield func(*IndexRow) bool) {
		var rows []*IndexRow
		for _, p := range ix.parts {
			p.mu.RLock()
			rows = slices.AppendSeq(rows[:0], maps.Values(p.rows))
			p.mu.RUnlock()
			for _, r := range rows {
				if s.Allows(r.Places()) && !yield(r) {
					return
				}
			}
		}
	}
}

// current looks at the rows after it let the shards go on.
func (ix *Index) current(q *query.Query, s access.Scope) []*IndexRow {
	var rows []*IndexRow
	for _, p := range ix.parts {
		p.mu.RLock()
		rows = slices.Grow(rows, len(p.rows))
		for _, r := range p.rows {
			rows = append(rows, r)
		}
		p.mu.RUnlock()
	}
	rows = slices.DeleteFunc(rows, func(r *IndexRow) bool { return !r.matches(q, &s) })
	slices.SortFunc(rows, func(a, b *IndexRow) int {
		return cmp.Or(b.FirstAt.Compare(a.FirstAt), cmp.Compare(a.CallUUID, b.CallUUID))
	})
	return rows
}
