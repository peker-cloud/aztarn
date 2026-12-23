// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"cmp"
	"slices"
	"sync"
)

// MaxRows is the largest live query answer (data-model.md Bounds).
const MaxRows = 1000

// Part is one shard's slice of the live index. The shard writes it; queries
// read every part.
type Part struct {
	mu   sync.RWMutex
	rows map[string]IndexRow
	peak int // most rows since the map was last rebuilt
}

// compactMin is the peak below which a map is never rebuilt.
const compactMin = 1024

// Put stores or replaces a call's row.
func (p *Part) Put(r IndexRow) {
	r.NodeIDs = slices.Clone(r.NodeIDs)
	p.mu.Lock()
	p.rows[r.CallUUID] = r
	p.peak = max(p.peak, len(p.rows))
	p.mu.Unlock()
}

// Delete removes a call.
func (p *Part) Delete(uuid string) {
	p.mu.Lock()
	delete(p.rows, uuid)
	// A map keeps its peak size: rebuild it once it holds less than a
	// quarter of that, so memory returns after a burst of calls.
	if p.peak >= compactMin && len(p.rows) < p.peak/4 {
		rows := make(map[string]IndexRow, len(p.rows))
		for k, v := range p.rows {
			rows[k] = v
		}
		p.rows, p.peak = rows, len(rows)
	}
	p.mu.Unlock()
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
		ix.parts[i] = &Part{rows: map[string]IndexRow{}}
	}
	return ix
}

// Part returns shard i's part.
func (ix *Index) Part(i int) *Part { return ix.parts[i] }

// Find returns the row of an active call and the shard that owns it.
func (ix *Index) Find(uuid string) (r IndexRow, shard int, ok bool) {
	for i, p := range ix.parts {
		p.mu.RLock()
		r, ok = p.rows[uuid]
		p.mu.RUnlock()
		if ok {
			return r, i, true
		}
	}
	return IndexRow{}, 0, false
}

// Query fans out to every part and returns the matching rows, newest first,
// at most limit (capped at MaxRows); more is true when rows were left out.
func (ix *Index) Query(f Filter, s Scope, limit int) ([]IndexRow, bool) {
	if limit <= 0 || limit > MaxRows {
		limit = MaxRows
	}
	var out []IndexRow
	for _, p := range ix.parts {
		p.mu.RLock()
		for _, r := range p.rows {
			if !f.Match(&r) {
				continue
			}
			if s != nil {
				e := Event{CallUUID: r.CallUUID, NodeIDs: r.NodeIDs, Row: &r}
				if !s(&e) {
					continue
				}
			}
			out = append(out, r)
		}
		p.mu.RUnlock()
	}
	slices.SortFunc(out, func(a, b IndexRow) int {
		return cmp.Or(b.FirstAt.Compare(a.FirstAt), cmp.Compare(a.CallUUID, b.CallUUID))
	})
	if len(out) > limit {
		return out[:limit], true
	}
	return out, false
}
