// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import "github.com/peker-cloud/aztarn/internal/access/places"

// Levels is how far the group of a row in a list is followed (007 R-14).
const Levels = 4

// Size is how many legs the whole call of a leg has.
type Size struct {
	Legs int
	More bool // there may be others
}

// Version changes whenever a link begins or ceases to join two legs.
func (e *Engine) Version() uint64 { return e.version.Load() }

// Sizes returns the size of the group of each leg, with the legs that
// allow accepts. A leg that is linked with no other one is absent.
func (e *Engine) Sizes(legs []ID, allow func(places.Places) bool) map[ID]Size {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out map[ID]Size
	for _, id := range legs {
		x := e.legs[id]
		if x == nil || len(x.links) == 0 {
			continue
		}
		var s Size
		s.More = e.around(x, Levels, func(_ ID, y *member) {
			switch {
			case y == nil: // it closed long ago: nobody knows here who may see it
				s.More = true
			case allow(y.Places()):
				s.Legs++
			}
		}) || s.More
		if s.Legs > 1 {
			if out == nil {
				out = map[ID]Size{}
			}
			out[id] = s
		}
	}
	return out
}

// Reached returns some legs and those that their links lead to, at most
// MaxGroup, as far as the memory has them.
func (e *Engine) Reached(from []ID) []ID {
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := map[ID]bool{}
	var out []ID
	add := func(id ID, _ *member) {
		if !seen[id] && len(out) < MaxGroup {
			seen[id], out = true, append(out, id)
		}
	}
	for _, id := range from {
		add(id, nil)
	}
	for _, id := range from {
		if x := e.legs[id]; x != nil {
			e.around(x, 0, add)
		}
	}
	return out
}

// around calls fn once for a leg and for each one that it is linked with,
// nil when the memory does not have it any more. It ends after some levels,
// 0 for none, or MaxGroup legs, and tells whether there can be more.
func (e *Engine) around(x *member, levels int, fn func(ID, *member)) (more bool) {
	type step struct {
		id    ID
		of    *member
		level int
	}
	list := []step{{x.ID, x, 0}}
	seen := map[ID]bool{x.ID: true}
	for i := 0; i < len(list); i++ {
		at := list[i]
		fn(at.id, at.of)
		if at.of == nil {
			more = true
			continue
		}
		for _, k := range at.of.links {
			o := k.Other(at.id).ID
			switch {
			case !k.State.Joins() || seen[o]:
			case len(list) == MaxGroup || levels > 0 && at.level == levels:
				more = true
			default:
				seen[o] = true
				list = append(list, step{o, e.legs[o], at.level + 1})
			}
		}
	}
	return more
}
