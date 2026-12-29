// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Legs are the links between the calls in progress and those that closed a
// moment ago (correlation.Engine).
type Legs interface {
	Version() uint64
	Sizes(legs []correlation.ID, allow func(access.Places) bool) map[correlation.ID]correlation.Size
	Reached(from []correlation.ID) []correlation.ID
}

// SetLegs gives the hub the links. It is called before anybody subscribes.
func (h *Hub) SetLegs(l Legs) { h.legs = l }

// Linked changes when the size of some whole call can be another one.
func (h *Hub) Linked() uint64 {
	if h.legs == nil {
		return 0
	}
	return h.legs.Version()
}

// Sizes returns how many legs within a scope the whole call of each row has.
// A row without linked legs is absent.
func (h *Hub) Sizes(rows []*IndexRow, s access.Scope) map[string]correlation.Size {
	if h.legs == nil || len(rows) == 0 {
		return nil
	}
	ids := make([]correlation.ID, 0, len(rows))
	for _, r := range rows {
		if id, ok := correlation.ParseID(r.CallUUID); ok {
			ids = append(ids, id)
		}
	}
	found := h.legs.Sizes(ids, s.Allows)
	if len(found) == 0 {
		return nil
	}
	out := make(map[string]correlation.Size, len(found))
	for id, n := range found {
		out[id.String()] = n
	}
	return out
}

// reached is what a `group:` leads to now, and the calls that are not in both.
// Without a link that was taken back it only grows: the memory can have
// forgotten a leg between two others.
func (h *Hub) reached(l *query.Legs, back bool) (now, changed []string) {
	was := l.All()
	if h.legs == nil || len(was) == 0 {
		return was, nil
	}
	from := was
	if back {
		from = []string{l.Of}
	}
	ids := make([]correlation.ID, 0, len(from))
	for _, s := range from {
		if id, ok := correlation.ParseID(s); ok {
			ids = append(ids, id)
		}
	}
	for _, id := range h.legs.Reached(ids) {
		now = append(now, id.String())
	}
	for _, s := range now {
		if !slices.Contains(was, s) {
			changed = append(changed, s)
		}
	}
	for _, s := range was {
		if !slices.Contains(now, s) {
			changed = append(changed, s)
		}
	}
	return now, changed
}

// follow tells a subscriber with a `group:` of the calls that begin or cease
// to match with a link.
func (h *Hub) follow(s *Subscription, e *Event) {
	s.groupMu.Lock()
	defer s.groupMu.Unlock()
	for _, l := range s.groups {
		if !l.Has(e.CallUUID) && !l.Has(e.Linked.Other) {
			continue
		}
		now, changed := h.reached(l, !correlation.State(e.Linked.State).Joins())
		if len(changed) == 0 {
			continue
		}
		rows, was := make([]*IndexRow, len(changed)), make([]bool, len(changed))
		for i, id := range changed {
			rows[i], _, _ = h.index.Find(id)
			was[i] = rows[i].matches(s.query, &s.scope)
		}
		l.Set(now)
		for i, r := range rows {
			is := r.matches(s.query, &s.scope)
			if is == was[i] {
				continue
			}
			x := &Event{Type: CallStarted, CallUUID: r.CallUUID, NodeIDs: r.NodeIDs, Trunk: r.TrunkIn, Row: r, At: e.At, Seq: h.seq.Add(1)}
			if !is {
				x.Type = CountersUpdated
			}
			s.deliver(Delivery{Event: x, Left: !is})
		}
	}
}
