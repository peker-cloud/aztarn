// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// linkReads bounds how many pages of the storage one page of links reads:
// a person who sees few nodes may get a shorter one.
const linkReads = 20

// LinkedLegs is a link with both of its legs, the first one first.
type LinkedLegs struct {
	Link LegLink
	Legs [2]Leg
}

// Between returns the link of two calls, whatever its state, when this
// person may see both. It is nil without one.
func (g *Groups) Between(ctx context.Context, a correlation.Ref, b correlation.ID, s access.Scope) (*LinkedLegs, error) {
	links, err := g.links(ctx, []correlation.Ref{a})
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(links, func(l LegLink) bool { return l.Other(a.ID).ID == b })
	if i < 0 {
		return nil, nil
	}
	found, err := g.withLegs(ctx, links[i:i+1], s)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// Links returns a page of what needs or had a review, the newest first,
// without the links with a leg out of reach. next is nil at the end.
func (g *Groups) Links(ctx context.Context, q storage.LinkRange, s access.Scope) (out []LinkedLegs, next *storage.LinkCursor, err error) {
	want := q.Limit
	for n := 0; ; n++ {
		q.Limit = want - len(out)
		rows, after, err := g.Storage.ListLinks(ctx, q, 0)
		if err != nil {
			return nil, nil, err
		}
		links := make([]LegLink, len(rows))
		for i := range rows {
			links[i] = storedLink(&rows[i])
		}
		found, err := g.withLegs(ctx, links, s)
		if err != nil {
			return nil, nil, err
		}
		out, next, q.After = append(out, found...), after, after
		if after == nil || len(out) == want || n+1 == linkReads {
			return out, next, nil
		}
	}
}

// maxReviewed bounds the reviewed links that are read of each state.
const maxReviewed = 5000

// Reviewed returns the last links of similarity that somebody confirmed or
// rejected, found before a moment, whatever their legs: it is for whoever may
// see every node.
func (g *Groups) Reviewed(ctx context.Context, before time.Time) (out []LegLink, err error) {
	for _, state := range []correlation.State{correlation.Confirmed, correlation.Rejected} {
		q := storage.LinkRange{From: time.Unix(0, 0).UTC(), To: before, State: string(state), Method: string(correlation.BySimilarity), Limit: storage.MaxList}
		for n := 0; n < maxReviewed; n += q.Limit {
			rows, after, err := g.Storage.ListLinks(ctx, q, 0)
			if err != nil {
				return nil, err
			}
			for i := range rows {
				out = append(out, storedLink(&rows[i]))
			}
			if q.After = after; after == nil {
				break
			}
		}
	}
	return out, nil
}

func (g *Groups) withLegs(ctx context.Context, links []LegLink, s access.Scope) ([]LinkedLegs, error) {
	legs := map[correlation.ID]correlation.Ref{}
	for i := range links {
		legs[links[i].A.ID], legs[links[i].B.ID] = links[i].A, links[i].B
	}
	rows, err := g.rows(ctx, legs)
	if err != nil {
		return nil, err
	}
	var out []LinkedLegs
	for _, l := range links {
		a, b := rows[l.A.ID], rows[l.B.ID]
		if !visible(a, s) || !visible(b, s) {
			continue
		}
		x := LinkedLegs{Link: l, Legs: [2]Leg{*a, *b}}
		for i := range x.Legs {
			leg := &x.Legs[i]
			leg.Member = correlation.Member{ID: correlation.ID(leg.Row.UUID), Start: leg.Row.FirstAt.UnixNano(), Kind: l.Method().Kind(), Confidence: l.Confidence, Transfer: l.Transfer && i == 1}
		}
		out = append(out, x)
	}
	return out, nil
}
