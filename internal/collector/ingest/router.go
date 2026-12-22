// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ingest

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
)

// Owner decides which collector and shard own a call (FR-020). In this
// feature one collector owns every call; a multi-collector deployment
// replaces the implementation, not the assembly.
type Owner interface {
	// Owns returns the shard of callID and whether this collector owns it.
	Owns(callID []byte) (shard int, local bool)
}

// LocalOwner owns every call and spreads them over n shards by a hash of
// the Call-ID.
type LocalOwner struct{ N int }

// Owns implements Owner.
func (o LocalOwner) Owns(callID []byte) (int, bool) { return int(hash(callID) % uint64(o.N)), true }

// hash is FNV-1a 64; inlined so routing does not allocate.
func hash(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

// Errors of Route.
var (
	// ErrUnmatched: an item without a Call-ID whose flow no call announced.
	ErrUnmatched = errors.New("no call announced this flow")
	// ErrNotOwned: another collector owns the call (never in this feature).
	ErrNotOwned = errors.New("call owned by another collector")
)

// ReasonUnmatchedFlow is the drop reason of ErrUnmatched.
const ReasonUnmatchedFlow = "unmatched_flow"

// Router routes items to the bounded inboxes of the shards.
type Router struct {
	owner   Owner
	inboxes []chan Item
	flows   *FlowIndex
	arrival atomic.Uint64
}

// NewRouter returns a router for shards inboxes of inbox items each, with
// a flow index of at most flowCap media endpoints.
func NewRouter(owner Owner, shards, inbox, flowCap int) *Router {
	r := &Router{owner: owner, inboxes: make([]chan Item, shards), flows: NewFlowIndex(flowCap)}
	for i := range r.inboxes {
		r.inboxes[i] = make(chan Item, inbox)
	}
	return r
}

// Shards returns the number of shards.
func (r *Router) Shards() int { return len(r.inboxes) }

// Inbox returns the inbox of shard i, read by the shard's goroutine.
func (r *Router) Inbox(i int) <-chan Item { return r.inboxes[i] }

// InboxLen returns the number of items waiting in shard i's inbox.
func (r *Router) InboxLen(i int) int { return len(r.inboxes[i]) }

// Flows returns the flow index the shards keep up to date.
func (r *Router) Flows() *FlowIndex { return r.flows }

// Shard returns the shard of it, or an error when it cannot be routed.
func (r *Router) Shard(it *Item) (int, error) {
	if len(it.CallID) > 0 {
		s, local := r.owner.Owns(it.CallID)
		if !local {
			return 0, ErrNotOwned
		}
		return s, nil
	}
	if s, ok := r.flows.Lookup(it.Flow); ok {
		return s, nil
	}
	return 0, ErrUnmatched
}

// Route places it in its shard's inbox, waiting while the inbox is full
// until ctx ends (research R-02: waiting pushes back on the sender).
func (r *Router) Route(ctx context.Context, it Item) error {
	s, err := r.Shard(&it)
	if err != nil {
		return err
	}
	it.Arrival = r.arrival.Add(1)
	select {
	case r.inboxes[s] <- it:
		return nil
	default:
	}
	select {
	case r.inboxes[s] <- it:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close closes every inbox; no Route may run after it.
func (r *Router) Close() {
	for _, c := range r.inboxes {
		close(c)
	}
}

// FlowIndex maps media endpoints announced in SDP to the shard of their
// call, so RTCP reports and fingerprints without a Call-ID reach it.
// Shards register and remove their calls' endpoints.
type FlowIndex struct {
	mu  sync.RWMutex
	m   map[netip.AddrPort]int
	cap int
}

// NewFlowIndex returns an index of at most capacity endpoints.
func NewFlowIndex(capacity int) *FlowIndex {
	return &FlowIndex{m: make(map[netip.AddrPort]int), cap: capacity}
}

// Add maps a receiving endpoint to shard. It returns false when the index
// is full.
func (f *FlowIndex) Add(ep netip.AddrPort, shard int) bool {
	if !ep.IsValid() {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.m[ep]; !ok && len(f.m) >= f.cap {
		return false
	}
	f.m[ep] = shard
	return true
}

// SetCap changes the capacity (reload). Endpoints beyond a lowered one
// stay until their calls close.
func (f *FlowIndex) SetCap(capacity int) {
	f.mu.Lock()
	f.cap = capacity
	f.mu.Unlock()
}

// Remove drops an endpoint when it still belongs to shard.
func (f *FlowIndex) Remove(ep netip.AddrPort, shard int) {
	f.mu.Lock()
	if s, ok := f.m[ep]; ok && s == shard {
		delete(f.m, ep)
	}
	f.mu.Unlock()
}

// Len returns the number of endpoints.
func (f *FlowIndex) Len() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.m)
}

// Lookup finds the shard of a flow: by its destination, its source, or,
// for RTCP on the next port, the RTP port below either.
func (f *FlowIndex) Lookup(k FlowKey) (int, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, ep := range [...]netip.AddrPort{k.Dst, k.Src, below(k.Dst), below(k.Src)} {
		if !ep.IsValid() {
			continue
		}
		if s, ok := f.m[ep]; ok {
			return s, true
		}
	}
	return 0, false
}

func below(ep netip.AddrPort) netip.AddrPort {
	if !ep.IsValid() || ep.Port() == 0 {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ep.Addr(), ep.Port()-1)
}
