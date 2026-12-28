// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"context"
	"errors"
	"maps"
	"slices"
)

// maxCopies is the number of copies that wait for a shard, which makes one
// at a time (004 R-10).
const maxCopies = 4

// ErrCopies: too many copies are waiting for the shard; try again.
var ErrCopies = errors.New("assembly: too many copies of calls are waiting")

type copyRequest struct {
	callID string
	uuid   UUID
	reply  chan *Call // one place, so that the shard never waits
}

// CopyCall returns a copy of an active call, made by the shard between two
// messages, with its hops in causal order. It is nil when the shard does
// not have the call any more. Any goroutine may call it.
func (s *Shard) CopyCall(ctx context.Context, callID string, id UUID) (*Call, error) {
	r := copyRequest{callID: callID, uuid: id, reply: make(chan *Call, 1)}
	select {
	case s.copies <- r:
	default:
		return nil, ErrCopies
	}
	select {
	case c := <-r.reply:
		return c, nil
	case <-s.stopped: // every call was closed
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Shard) copyCall(r copyRequest) {
	c := s.calls[r.callID]
	if c == nil || c.UUID != r.uuid {
		r.reply <- nil
		return
	}
	s.order(c)
	s.name(c)
	n := c.clone()
	s.observed(n, s.d.Clock.Now())
	r.reply <- n
}

// clone copies what the shard changes in place. Messages, snapshots and
// reports are only ever replaced, so both share them.
func (c *Call) clone() *Call {
	n := *c
	n.Dialogs = make([]*Dialog, len(c.Dialogs))
	for i, d := range c.Dialogs {
		n.Dialogs[i] = new(*d)
	}
	n.Hops = make([]*Hop, len(c.Hops))
	for i, h := range c.Hops {
		n.Hops[i] = new(*h)
		n.Hops[i].Observations = slices.Clone(h.Observations)
	}
	n.Flows = make([]*Flow, len(c.Flows))
	for i, f := range c.Flows {
		n.Flows[i] = new(*f)
		n.Flows[i].Series = f.Series.clone()
	}
	n.Media, n.RTCP, n.Nodes = slices.Clone(c.Media), slices.Clone(c.RTCP), slices.Clone(c.Nodes)
	n.Closes, n.Fingerprints = slices.Clone(c.Closes), slices.Clone(c.Fingerprints)
	n.Overflow = maps.Clone(c.Overflow)
	n.announced, n.byKey = nil, nil
	n.timers, n.evictIdx, n.look = [timerKinds]timer{}, 0, looked{found: c.look.found}
	return &n
}
