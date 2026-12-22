// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"
)

// Requirements: 002/FR-020
func TestSameCallIDSameShard(t *testing.T) {
	r := NewRouter(LocalOwner{N: 4}, 4, 1024, 100)
	seen := map[int]bool{}
	for i := range 200 {
		id := []byte(fmt.Sprintf("call-%d@example.com", i))
		a, err1 := r.Shard(&Item{CallID: id})
		b, err2 := r.Shard(&Item{CallID: append([]byte(nil), id...)})
		if err1 != nil || err2 != nil || a != b {
			t.Fatalf("%s: %d %d %v %v", id, a, b, err1, err2)
		}
		seen[a] = true
	}
	if len(seen) != 4 {
		t.Errorf("200 calls used %d of 4 shards", len(seen))
	}
	if s, local := (LocalOwner{N: 4}).Owns([]byte("x")); !local || s < 0 || s > 3 {
		t.Errorf("owner: %d %v", s, local)
	}
}

// Requirements: 002/FR-006, 002/FR-020
func TestFlowIndexRouting(t *testing.T) {
	r := NewRouter(LocalOwner{N: 4}, 4, 16, 2)
	rtp := netip.MustParseAddrPort("192.0.2.10:10000")
	if !r.Flows().Add(rtp, 3) || !r.Flows().Add(netip.MustParseAddrPort("192.0.2.20:20000"), 1) {
		t.Fatal("add")
	}
	if r.Flows().Add(netip.MustParseAddrPort("192.0.2.30:30000"), 0) {
		t.Error("index above its capacity")
	}
	for name, k := range map[string]FlowKey{
		"to the endpoint":       {Src: netip.MustParseAddrPort("198.51.100.1:4000"), Dst: rtp},
		"from the endpoint":     {Src: rtp, Dst: netip.MustParseAddrPort("198.51.100.1:4000")},
		"RTCP on the next port": {Src: netip.MustParseAddrPort("198.51.100.1:4001"), Dst: netip.MustParseAddrPort("192.0.2.10:10001")},
	} {
		if s, err := r.Shard(&Item{Flow: k}); err != nil || s != 3 {
			t.Errorf("%s: shard %d, %v", name, s, err)
		}
	}
	if _, err := r.Shard(&Item{Flow: FlowKey{Dst: netip.MustParseAddrPort("203.0.113.9:9")}}); !errors.Is(err, ErrUnmatched) {
		t.Errorf("unknown flow: %v", err)
	}
	r.Flows().Remove(rtp, 2) // another shard: ignored
	r.Flows().Remove(netip.MustParseAddrPort("192.0.2.20:20000"), 1)
	if r.Flows().Len() != 1 {
		t.Errorf("len %d", r.Flows().Len())
	}
}

// Requirements: 002/FR-024
func TestRouteBlocksWhenInboxFull(t *testing.T) {
	r := NewRouter(LocalOwner{N: 1}, 1, 1, 1)
	if err := r.Route(context.Background(), Item{CallID: []byte("a")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := r.Route(ctx, Item{CallID: []byte("b")}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("full inbox: %v", err)
	}
	first := <-r.Inbox(0)
	if first.Arrival != 1 || r.InboxLen(0) != 0 {
		t.Errorf("arrival %d, len %d", first.Arrival, r.InboxLen(0))
	}
}

// Requirements: 002/FR-020
func BenchmarkRoute(b *testing.B) {
	r := NewRouter(LocalOwner{N: 4}, 4, 1<<16, 10)
	ctx := context.Background()
	it := Item{Kind: KindSIP, CallID: []byte("a84b4c76e66710@pc33.example.com")}
	done := make(chan struct{})
	for i := range 4 {
		go func() {
			for range r.Inbox(i) {
			}
			done <- struct{}{}
		}()
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := r.Route(ctx, it); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	r.Close()
	for range 4 {
		<-done
	}
}
