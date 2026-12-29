// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// LegLinks has the links in memory (correlation.Engine).
type LegLinks interface {
	Links(legs []correlation.Ref) ([]correlation.Link, error)
}

// LegStore has the links and calls that are stored.
type LegStore interface {
	CallReader
	Links(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (map[writeq.UUID][]storage.Link, error)
	ReadRows(ctx context.Context, calls []storage.CallRef, timeout time.Duration) ([]storage.CallRow, error)
	ListLinks(ctx context.Context, q storage.LinkRange, timeout time.Duration) ([]storage.Link, *storage.LinkCursor, error)
}

// Groups finds the legs of a whole call, in progress or stored. No group is
// stored: it is what the links lead to (007 R-08).
type Groups struct {
	Memory  LegLinks
	Said    func(correlation.ID) []correlation.Outcome // what each method did with a call in progress
	Index   *live.Index
	Queue   *writeq.Queue
	Storage LegStore // nil without a database
}

// LegLink is a link as it counts now.
type LegLink struct{ correlation.Link }

// Leg is a call of a group.
type Leg struct {
	correlation.Member
	Row   storage.CallRow // without what is only known at the end while it goes on
	Where string          // CallLive, CallClosing or CallStored
}

// CallGroup is a whole call as one person may see it.
type CallGroup struct {
	ID      correlation.ID
	Legs    []Leg // by their start
	Links   []LegLink
	Hidden  int
	Expired int
	More    bool

	// Others are the links that were rejected or withdrawn, between legs that
	// this person may see.
	Others []LegLink
}

// Leg returns a leg of the group, or nil.
func (g *CallGroup) Leg(id correlation.ID) *Leg {
	if i := slices.IndexFunc(g.Legs, func(l Leg) bool { return l.ID == id }); i >= 0 {
		return &g.Legs[i]
	}
	return nil
}

// RefOf is how a call is found among the links.
func RefOf(r *storage.CallRow) correlation.Ref {
	return correlation.Ref{ID: correlation.ID(r.UUID), Day: int32(r.Day), Start: r.FirstAt.UnixNano(), CallID: r.CallID}
}

func callRef(r correlation.Ref) storage.CallRef {
	return storage.CallRef{UUID: writeq.UUID(r.ID), Day: storage.Date(r.Day)}
}

type pair [2]correlation.ID

func pairOf(l *correlation.Link) pair {
	if string(l.A.ID[:]) < string(l.B.ID[:]) {
		return pair{l.A.ID, l.B.ID}
	}
	return pair{l.B.ID, l.A.ID}
}

// links returns the links of some legs, each pair once.
func (g *Groups) links(ctx context.Context, legs []correlation.Ref) ([]LegLink, error) {
	at := map[pair]int{}
	var out []LegLink
	if g.Memory != nil {
		found, err := g.Memory.Links(legs)
		if err != nil {
			return nil, err
		}
		for _, l := range found {
			at[pairOf(&l)] = len(out)
			out = append(out, LegLink{l})
		}
	}
	if g.Storage == nil {
		return out, nil
	}
	for part := range slices.Chunk(legs, storage.MaxList) {
		refs := make([]storage.CallRef, len(part))
		for i, r := range part {
			refs[i] = callRef(r)
		}
		found, err := g.Storage.Links(ctx, refs, 0)
		if err != nil {
			return nil, err
		}
		for _, list := range found {
			for i := range list {
				l := storedLink(&list[i])
				k := pairOf(&l.Link)
				have, ok := at[k]
				switch {
				case !ok:
					at[k] = len(out)
					out = append(out, l)
				case l.Review != nil: // the memory has newer evidence, and could have begun after
					out[have].State, out[have].Review = l.State, l.Review
				}
			}
		}
	}
	return out, nil
}

// storedLink reads a row of either side.
func storedLink(r *storage.Link) LegLink {
	ref := func(c storage.CallRef) correlation.Ref {
		return correlation.Ref{ID: correlation.ID(c.UUID), Day: int32(c.Day)}
	}
	l := LegLink{correlation.Link{A: ref(r.Call), B: ref(r.Other), Confidence: r.Confidence, Transfer: r.Transfer, State: correlation.State(r.State), FoundAt: r.FoundAt}}
	if !r.First {
		l.A, l.B = l.B, l.A
	}
	if json.Unmarshal(r.Evidence, &l.Evidence) != nil || len(l.Evidence) == 0 {
		l.Evidence = []correlation.Evidence{{Method: correlation.Method(r.Method)}} // of a later version
	}
	if r.ByID != "" {
		l.Review = &correlation.Review{ByID: r.ByID, ByName: r.ByName, Note: r.Note, At: r.At}
	}
	return l
}

func (g *Groups) reach(ctx context.Context, from []correlation.Ref, levels int) (links []LegLink, open bool, err error) {
	links, open, err = correlation.Reach(from, levels, func(legs []correlation.Ref) ([]LegLink, error) { return g.links(ctx, legs) },
		func(l LegLink) (a, b correlation.Ref, joins bool) { return l.A, l.B, l.State.Joins() })
	// A link is found from both of its ends.
	seen := map[pair]bool{}
	return slices.DeleteFunc(links, func(l LegLink) bool {
		k := pairOf(&l.Link)
		again := seen[k]
		seen[k] = true
		return again
	}), open, err
}

// rows finds calls wherever they are, in the order in which they move. Those
// that nobody has any more are absent.
func (g *Groups) rows(ctx context.Context, legs map[correlation.ID]correlation.Ref) (map[correlation.ID]*Leg, error) {
	out := make(map[correlation.ID]*Leg, len(legs))
	var stored []storage.CallRef
	for id, ref := range legs {
		if r, _, ok := g.Index.Find(id.String()); ok {
			out[id] = &Leg{Row: liveRow(r, writeq.UUID(id), ref), Where: CallLive}
		} else if r, _ := g.Queue.Find(writeq.UUID(id)); r != nil {
			out[id] = &Leg{Row: inMicroseconds(r), Where: CallClosing}
		} else {
			stored = append(stored, callRef(ref))
		}
	}
	if g.Storage == nil {
		return out, nil
	}
	for part := range slices.Chunk(stored, storage.MaxList) {
		found, err := g.Storage.ReadRows(ctx, part, 0)
		if err != nil {
			return nil, err
		}
		for i := range found {
			out[correlation.ID(found[i].UUID)] = &Leg{Row: found[i], Where: CallStored}
		}
	}
	return out, nil
}

func liveRow(r *live.IndexRow, id writeq.UUID, ref correlation.Ref) storage.CallRow {
	text := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	out := storage.CallRow{
		UUID: id, Day: storage.Date(ref.Day), CallID: r.CallID, Partial: r.Partial, FirstAt: r.FirstAt, Nodes: r.NodeIDs, Hops: r.Hops, Flows: r.Flows,
		Caller: text(r.Caller), Callee: text(r.Callee), FromURI: text(r.FromURI), ToURI: text(r.ToURI), Trunk: text(r.TrunkIn), TrunkOut: text(r.TrunkOut),
		Tenant: text(r.Tenant), TenantOut: text(r.TenantOut),
	}
	if r.Src.IsValid() {
		out.Src = &r.Src
	}
	if r.Dst.IsValid() {
		out.Dst = &r.Dst
	}
	return out
}

func refsOf(from []correlation.Ref, links []LegLink) map[correlation.ID]correlation.Ref {
	out := map[correlation.ID]correlation.Ref{}
	for i := range links {
		if l := &links[i]; l.State.Joins() {
			out[l.A.ID], out[l.B.ID] = l.A, l.B
		}
	}
	for _, r := range from {
		out[r.ID] = r
	}
	return out
}

// Of returns the group of a call, which this person may see. It is nil when
// no link joins the call with another one and none was rejected or
// withdrawn; without legs, only the latter exist.
func (g *Groups) Of(ctx context.Context, open correlation.Ref, s access.Scope) (*CallGroup, error) {
	links, _, err := g.reach(ctx, []correlation.Ref{open}, 0)
	if err != nil || len(links) == 0 {
		return nil, err
	}
	legs := refsOf([]correlation.Ref{open}, links)
	for i := range links { // those of the links that join nothing
		for _, r := range []correlation.Ref{links[i].A, links[i].B} {
			if _, ok := legs[r.ID]; !ok {
				legs[r.ID] = r
			}
		}
	}
	rows, err := g.rows(ctx, legs)
	if err != nil {
		return nil, err
	}
	edges := make([]correlation.Edge, len(links))
	for i := range links {
		edges[i] = links[i].Edge()
	}
	built, _ := correlation.Build(open.ID, edges, func(id correlation.ID) correlation.Place { return place(rows[id], s) })
	out := &CallGroup{ID: built.ID, Hidden: built.Hidden, Expired: built.Expired, More: built.More}
	for _, m := range built.Legs {
		l := *rows[m.ID]
		l.Member = m
		out.Legs = append(out.Legs, l)
	}
	for _, l := range links {
		switch {
		case l.State.Joins():
			if out.Leg(l.A.ID) != nil && out.Leg(l.B.ID) != nil {
				out.Links = append(out.Links, l)
			}
		case visible(rows[l.A.ID], s) && visible(rows[l.B.ID], s):
			out.Others = append(out.Others, l)
		}
	}
	if len(out.Legs) == 0 && len(out.Others) == 0 {
		return nil, nil
	}
	for _, list := range [][]LegLink{out.Links, out.Others} {
		slices.SortFunc(list, func(a, b LegLink) int {
			return cmp.Or(cmp.Compare(start(rows[a.A.ID]), start(rows[b.A.ID])), cmp.Compare(start(rows[a.B.ID]), start(rows[b.B.ID])), cmp.Compare(a.B.ID.String(), b.B.ID.String()))
		})
	}
	return out, nil
}

func start(l *Leg) int64 {
	if l == nil {
		return 0
	}
	return l.Row.FirstAt.UnixNano()
}

func visible(l *Leg, s access.Scope) bool { return l != nil && s.Allows(l.Row.Places()) }

func place(l *Leg, s access.Scope) correlation.Place {
	switch {
	case l == nil:
		return correlation.Place{Expired: true}
	case !s.Allows(l.Row.Places()):
		return correlation.Place{Hidden: true}
	}
	return correlation.Place{Start: start(l)}
}

// Legs returns the calls that `group:` finds with the identifier of any of
// them, within a scope. Only the call itself is there without links, and
// nothing when it is unknown or out of reach.
func (g *Groups) Legs(ctx context.Context, call string, s access.Scope) ([]string, error) {
	id, err := writeq.ParseUUID(call)
	if err != nil {
		return nil, nil
	}
	ref := correlation.Ref{ID: correlation.ID(id)}
	if r, _, ok := g.Index.Find(call); ok {
		if !s.Allows(r.Places()) {
			return nil, nil
		}
		ref.CallID, ref.Start, ref.Day = r.CallID, r.FirstAt.UnixNano(), int32(storage.DateOf(r.FirstAt.UTC()))
	} else if r, _ := g.Queue.Find(id); r != nil {
		if !s.Allows(r.Places()) {
			return nil, nil
		}
		ref = RefOf(r)
	} else if g.Storage != nil {
		c, err := g.Storage.ReadCall(ctx, storage.CallRef{UUID: id}, s)
		if err != nil || c.State == storage.StateNotFound {
			return nil, err
		}
		ref = RefOf(&c.Row)
	} else {
		return nil, nil
	}
	found, err := g.Of(ctx, ref, s)
	if err != nil {
		return nil, err
	}
	if found == nil || len(found.Legs) == 0 {
		return []string{call}, nil
	}
	out := make([]string, len(found.Legs))
	for i := range found.Legs {
		out[i] = found.Legs[i].ID.String()
	}
	return out, nil
}

// Size is how many legs the group of a call has.
type Size = correlation.Size

// Sizes returns the size of the group of each call of a page. A call without
// links is absent. Its cost does not depend on the range of a search.
func (g *Groups) Sizes(ctx context.Context, calls []correlation.Ref, s access.Scope) (map[correlation.ID]Size, error) {
	links, _, err := g.reach(ctx, calls, correlation.Levels)
	if err != nil || len(links) == 0 {
		return nil, err
	}
	var rows map[correlation.ID]*Leg
	if !s.All() {
		if rows, err = g.rows(ctx, refsOf(calls, links)); err != nil {
			return nil, err
		}
	}
	next := map[correlation.ID][]correlation.ID{}
	for i := range links {
		if l := &links[i]; l.State.Joins() {
			next[l.A.ID], next[l.B.ID] = append(next[l.A.ID], l.B.ID), append(next[l.B.ID], l.A.ID)
		}
	}
	// The links of the legs of the last level were not read.
	level := map[correlation.ID]int{}
	queue := make([]correlation.ID, 0, len(next))
	for _, c := range calls {
		if _, ok := level[c.ID]; !ok {
			level[c.ID], queue = 0, append(queue, c.ID)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, to := range next[queue[i]] {
			if _, ok := level[to]; !ok {
				level[to], queue = level[queue[i]]+1, append(queue, to)
			}
		}
	}
	out := map[correlation.ID]Size{}
	seen := map[correlation.ID]bool{}
	for _, c := range calls {
		if seen[c.ID] || len(next[c.ID]) == 0 {
			continue
		}
		seen[c.ID] = true
		legs := []correlation.ID{c.ID}
		for i := 0; i < len(legs); i++ {
			for _, to := range next[legs[i]] {
				if !seen[to] {
					seen[to] = true
					legs = append(legs, to)
				}
			}
		}
		n := len(legs)
		if rows != nil {
			n = 0
			for _, id := range legs {
				if visible(rows[id], s) {
					n++
				}
			}
		}
		size := Size{Legs: min(n, correlation.MaxGroup), More: len(legs) >= correlation.MaxGroup || slices.ContainsFunc(legs, func(id correlation.ID) bool { return level[id] >= correlation.Levels })}
		for _, id := range legs {
			out[id] = size
		}
	}
	return out, nil
}
