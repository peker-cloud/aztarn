// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// inboxServer runs the server over a real router with one small inbox
// that nobody reads until the test does.
func inboxServer(t *testing.T, inbox int, wait time.Duration) (*fixture, *ingest.Router) {
	t.Helper()
	r := ingest.NewRouter(ingest.LocalOwner{N: 1}, 1, inbox, 10)
	f := start(t, 10, func(s *Server) { s.d.Router, s.RouteTimeout = r, wait })
	return f, r
}

// bigBatch holds n SIP messages of n calls and one drop record.
func bigBatch(node, boot string, seq uint64, n int) *agentv1.Batch {
	b := sipBatch(node, boot, seq)
	one := b.SipMessages[0]
	b.SipMessages = nil
	for i := range n {
		b.SipMessages = append(b.SipMessages, &agentv1.SipMessage{
			TsNs: one.TsNs + int64(i), Src: one.Src, Dst: one.Dst, Transport: one.Transport,
			Raw: []byte(strings.Replace(invite, "call-1@", fmt.Sprintf("call-%d-%d@", seq, i), 1)),
		})
	}
	b.Drops = []*agentv1.DropRecord{{Reason: "queue_full", Count: 7}}
	return b
}

func take(r *ingest.Router, n int) []string {
	var ids []string
	for range n {
		select {
		case it := <-r.Inbox(0):
			ids = append(ids, string(it.CallID))
		case <-time.After(5 * time.Second):
			return ids
		}
	}
	return ids
}

// The contract value: a session waits 5 s for a full inbox.
//
// Requirements: 002/FR-024
func TestRouteTimeoutDefault(t *testing.T) {
	d, _, _, _ := newDeps(t)
	if s := New(d, 1); s.RouteTimeout != 5*time.Second {
		t.Errorf("route timeout %v", s.RouteTimeout)
	}
}

// A full inbox makes the session wait; the batch is acknowledged once the
// shard took every item, and nothing is dropped.
//
// Requirements: 002/FR-004, 002/FR-024
func TestFullInboxWaits(t *testing.T) {
	f, r := inboxServer(t, 2, 5*time.Second)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	a.send(envelope(bigBatch(cr.NodeID, "boot-1", 1, 6)))
	if waitFor(func() bool { return r.InboxLen(0) == 2 }) != nil {
		t.Fatal("inbox not filled")
	}
	if fr, err := a.recvErr(200 * time.Millisecond); err == nil {
		t.Fatalf("answered while the inbox was full: %v", fr)
	}
	if ids := take(r, 6); len(ids) != 6 {
		t.Fatalf("%d items", len(ids))
	}
	if waitFor(func() bool { return f.deps.Store.LastApplied(cr.NodeID, "boot-1") == 1 }) != nil {
		t.Error("batch not applied after the inbox drained")
	}
}

// After the wait limit the session closes with AZ-1020 without an Ack.
// The agent keeps the batch and sends it again; the items the shard took
// before the overload are not applied twice, nor are its drop records.
//
// Requirements: 002/FR-004, 002/FR-024
func TestOverloadedBatchAppliedOnce(t *testing.T) {
	f, r := inboxServer(t, 4, 150*time.Millisecond)
	cr := f.enrolled(t, "edge")
	first := bigBatch(cr.NodeID, "boot-1", 1, 10)
	a, _ := f.connect(t, cr, "boot-1")
	a.send(envelope(first))
	wantReject(t, a.recv(), errcode.AgentCollectorOverloaded)
	if !strings.Contains(f.logs.String(), `"code":"AZ-1020"`) {
		t.Error("overload not logged")
	}

	// A second overload continues from the first.
	got := take(r, 2)
	b, ack := f.connect(t, cr, "boot-1")
	if ack.GetResumeFromSeq() > 1 {
		t.Fatalf("resume from %d: the batch counts as applied", ack.GetResumeFromSeq())
	}
	b.send(envelope(first))
	wantReject(t, b.recv(), errcode.AgentCollectorOverloaded)

	c, _ := f.connect(t, cr, "boot-1")
	c.send(envelope(first))
	got = append(got, take(r, 8)...)
	if seq := ackOf(t, c.recv()); seq != 1 {
		t.Errorf("acknowledged %d", seq)
	}
	if len(got) != 10 || r.InboxLen(0) != 0 {
		t.Fatalf("%d items, %d more waiting", len(got), r.InboxLen(0))
	}
	for i, id := range got {
		if want := fmt.Sprintf("call-1-%d@example.com", i); id != want {
			t.Errorf("item %d is %s, want %s", i, id, want)
		}
	}
	if n := f.deps.Metrics.Counter("collector_agent_drops_total", "queue_full").Value(); n != 7 {
		t.Errorf("%d agent drops counted, want 7", n)
	}
}

// Progress belongs to one batch of one boot.
//
// Requirements: 002/FR-004
func TestProgressOfOtherBatch(t *testing.T) {
	d, _, _, _ := newDeps(t)
	s := New(d, 1)
	for _, tc := range []struct {
		boot string
		seq  uint64
		ok   bool
	}{{"boot-1", 3, true}, {"boot-1", 4, false}, {"boot-2", 3, false}} {
		s.keepProgress("n", progress{boot: "boot-1", seq: 3, items: 5})
		if n, ok := s.takeProgress("n", tc.boot, tc.seq); ok != tc.ok || (ok && n != 5) {
			t.Errorf("%s/%d: %d %v", tc.boot, tc.seq, n, ok)
		}
		if _, ok := s.takeProgress("n", "boot-1", 3); ok {
			t.Error("progress kept after use")
		}
	}
}
