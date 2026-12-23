// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
)

// A copy has the messages in causal order and does not change with the
// call.
//
// Requirements: 004/FR-020
func TestCopyCall(t *testing.T) {
	e := newEnv(t)
	inbox := make(chan ingest.Item)
	e.send("node-a", 0, alice, proxy, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "a", sdp: "192.0.2.10:4000"})
	c := e.call()
	e.send("node-b", 5, alice, proxy, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "a", sdp: "192.0.2.10:4000"})
	e.send("node-a", 100, proxy, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "a", toTag: "b"})

	// Nothing runs yet: a few copies wait and the others are refused.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range maxCopies {
		if _, err := e.sh.CopyCall(ctx, c.CallID, c.UUID); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if _, err := e.sh.CopyCall(t.Context(), c.CallID, c.UUID); !errors.Is(err, ErrCopies) {
		t.Fatalf("%v, want ErrCopies", err)
	}
	done := make(chan struct{})
	go func() { defer close(done); e.sh.Run(t.Context(), inbox) }()
	copyOf := func() *Call {
		t.Helper()
		for { // the abandoned copies are made first
			got, err := e.sh.CopyCall(t.Context(), c.CallID, c.UUID)
			if errors.Is(err, ErrCopies) {
				continue
			}
			if err != nil || got == nil {
				t.Fatalf("%v %v", got, err)
			}
			return got
		}
	}
	first := copyOf()
	if len(first.Hops) != 2 || first.Hops[0].Seq != 1 || first.Hops[1].Seq != 2 || len(first.Hops[0].Observations) != 2 {
		t.Fatalf("hops %+v", first.Hops)
	}
	want := copyOf()
	if !reflect.DeepEqual(first, want) {
		t.Fatal("two copies of the same state are different")
	}
	next := func(tms int64, m msg) {
		it, err := ingest.NewSIP(ingest.SourceAgent, "node-c", t0.UnixNano()+tms*ms, proxy, alice, 1, m.raw())
		if err != nil {
			t.Fatal(err)
		}
		inbox <- it
	}
	next(101, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "a", toTag: "b"})
	next(200, msg{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "a", toTag: "b", sdp: "203.0.113.20:5000"})
	if later := copyOf(); len(later.Hops) != 3 || len(later.Nodes) != 3 || later.State != Confirmed {
		t.Errorf("%d hops, nodes %v, %s", len(later.Hops), later.Nodes, later.State)
	}
	if !reflect.DeepEqual(first, want) {
		t.Error("the copy changed with the call")
	}
	if got, err := e.sh.CopyCall(t.Context(), c.CallID, NewUUID()); got != nil || err != nil {
		t.Errorf("another call with the same Call-ID: %v %v", got, err)
	}
	close(inbox)
	<-done
	if got, err := e.sh.CopyCall(t.Context(), c.CallID, c.UUID); got != nil || err != nil {
		t.Errorf("after the end: %v %v", got, err)
	}
}

// The live index has a call until it was handed over.
//
// Requirements: 004/FR-020
func TestIndexKeepsCallUntilHandedOver(t *testing.T) {
	e := newEnv(t)
	closed := 0
	e.sh.d.Closed = func(c *Call) {
		closed++
		if _, shard, ok := e.index.Find(c.UUID.String()); !ok || shard != 0 {
			t.Error("the live index gave the call up before the queue had it")
		}
	}
	e.send("node-a", 0, alice, proxy, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "a"})
	c := e.call()
	e.sh.CloseCall(c, CloseMaxDuration, t0.Add(time.Second))
	if _, _, ok := e.index.Find(c.UUID.String()); ok || closed != 1 {
		t.Errorf("still in the index: %t; handed over %d times", ok, closed)
	}
}
