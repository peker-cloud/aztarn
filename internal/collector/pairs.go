// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const (
	// pairEvery is how often a pair is looked for in the storage.
	pairEvery = time.Second / 20
	// pairTimeout is that of each read, and pairRetry how long it waits for
	// the storage to work again.
	pairTimeout = 5 * time.Second
	pairRetry   = 5 * time.Second
	// maxPairFill is the part of the write queue over which pairs wait: the
	// calls that arrive come first.
	maxPairFill = 0.1
	// sameCallID bounds the calls with one Call-ID that are looked at.
	sameCallID = 10
)

// PairsRoom implements api.Collector.
func (rt *Runtime) PairsRoom() int { return rt.correlator.engine.GivenRoom(correlation.ByExternal) }

// SendPairs implements api.Collector: calls in memory are linked at once, and
// the others are looked for in the storage apart.
func (rt *Runtime) SendPairs(source string, pairs [][2]string) {
	c := rt.correlator
	now := rt.Clock.Now()
	if !rt.Config().Correlation.Enabled {
		rt.Metrics.Counter("collector_pairs_total", "disabled").Add(uint64(len(pairs)))
		return
	}
	for _, p := range pairs {
		w := c.engine.Give(&correlation.Given{Method: correlation.ByExternal, Source: source, At: now, CallIDs: p[:]}, now)
		if w == nil {
			continue
		}
		select {
		case c.pairs <- w:
		default:
			c.engine.Searched(w, now) // others came at the same time: it waits for its calls
		}
	}
}

// searchPairs looks in the storage for the pairs with a call that is not in
// memory, one after the other.
func (c *correlator) searchPairs(ctx context.Context) {
	t := c.rt.Clock.NewTicker(pairEvery)
	defer t.Stop()
	for {
		var w *correlation.Wait
		select {
		case <-ctx.Done():
			return
		case w = <-c.pairs:
		}
		for done := false; !done; {
			select {
			case <-ctx.Done():
				return
			case <-t.C():
			}
			if c.rt.store != nil && (c.rt.Queue.Failing() || c.rt.Queue.Fill() > maxPairFill) {
				continue
			}
			err := c.searchPair(ctx, w)
			if done = err == nil || errors.Is(err, storage.ErrInvalid); done {
				continue
			}
			c.rt.Log.Debug("a pair of calls not searched yet", "error", err)
			r := c.rt.Clock.NewTimer(pairRetry)
			select {
			case <-ctx.Done():
			case <-r.C():
			}
			r.Stop()
		}
	}
}

func (c *correlator) searchPair(ctx context.Context, w *correlation.Wait) error {
	known, missing, over := c.engine.Refs(w)
	if over {
		return nil
	}
	var found []correlation.Ref
	if c.rt.store != nil {
		for _, id := range missing {
			r, err := c.storedCall(ctx, id)
			if err != nil {
				return err
			}
			if r != nil {
				found = append(found, *r)
			}
		}
	}
	if len(known)+len(found) == len(w.CallIDs) && len(found) > 0 {
		other := found[len(found)-1]
		first := append(known, found...)[0]
		said, err := c.linkStored(ctx, w, other, first, len(known) > 0)
		if err != nil || said {
			return err
		}
	}
	now := c.rt.Clock.Now()
	c.engine.Searched(w, now)
	for _, r := range found {
		c.engine.Stored(r, now)
	}
	return nil
}

// storedCall returns the newest stored call with a Call-ID, nil when there
// is none of the last correlation.pairs_max_age.
func (c *correlator) storedCall(ctx context.Context, callID string) (*correlation.Ref, error) {
	q, err := query.CallID(callID)
	if err != nil {
		return nil, nil // no call has it
	}
	now := c.rt.Clock.Now()
	r, err := c.rt.store.Search(ctx, storage.SearchStep{
		Query: q, Scope: access.Everything(), From: now.Add(-c.rt.Config().Correlation.PairsMaxAge.D()), To: now.Add(time.Minute), Limit: sameCallID, Timeout: pairTimeout,
	})
	if err != nil {
		return nil, err
	}
	for i := range r.Rows { // the newest first
		if x := &r.Rows[i]; x.CallID == callID {
			return &correlation.Ref{ID: correlation.ID(x.UUID), CallID: x.CallID, Day: int32(x.Day), Start: x.FirstAt.UnixNano()}, nil
		}
	}
	return nil, nil
}

// linkStored links two calls of which a at least is only stored. When the
// other one is in memory and they have no link yet, it is for the engine.
func (c *correlator) linkStored(ctx context.Context, w *correlation.Wait, a, b correlation.Ref, inMemory bool) (said bool, err error) {
	at := w.At.UTC()
	ev := correlation.Evidence{Method: w.Method, Source: w.Source, At: &at}
	c.reviews.Lock()
	defer c.reviews.Unlock()
	links, err := c.rt.store.Links(ctx, []storage.CallRef{callRef(a)}, pairTimeout)
	if err != nil {
		return false, err
	}
	now := c.rt.Clock.Now()
	for _, l := range links[writeq.UUID(a.ID)] {
		if l.Other.UUID != writeq.UUID(b.ID) || l.State == string(correlation.Withdrawn) {
			continue
		}
		if changed := addEvidence(&l, ev); changed {
			c.push(l, now)
		}
		c.engine.Matched(w)
		return true, nil
	}
	if inMemory {
		return false, nil
	}
	if b.Before(a) {
		a, b = b, a
	}
	l := correlation.Link{A: a, B: b, State: correlation.Automatic, Evidence: []correlation.Evidence{ev}, FoundAt: now}
	c.rt.Metrics.Counter("collector_links_total", string(w.Method)).Inc()
	for side := range 2 {
		c.rt.Queue.Push(c.row(&l, side, now))
	}
	c.engine.Matched(w)
	return true, nil
}

// addEvidence adds to a stored link what another method saw. Its state, and
// who gave it, stay.
func addEvidence(l *storage.Link, ev correlation.Evidence) bool {
	x := correlation.Link{Confidence: l.Confidence}
	if json.Unmarshal(l.Evidence, &x.Evidence) != nil || !x.Add(&ev, 0) {
		return false
	}
	l.Method, l.Kind, l.Confidence, l.Evidence = string(x.Method()), x.Method().Kind(), x.Confidence, x.EvidenceJSON()
	return true
}

// push stores a new row of a link in both calls.
func (c *correlator) push(l storage.Link, now time.Time) {
	l.ID = c.nextID(now)
	if l.ByID == "" { // otherwise it is when it was reviewed
		l.At = now
	}
	other := l
	other.ID, other.Call, other.Other, other.First = c.nextID(now), l.Other, l.Call, !l.First
	c.rt.Queue.Push(&l)
	c.rt.Queue.Push(&other)
}
