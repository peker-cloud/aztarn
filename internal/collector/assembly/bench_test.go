// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"fmt"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// BenchmarkAssembleMessage measures one SIP message through the shard:
// lookup, deduplication, state, SDP and indexing. Every 8 messages start a
// new call, as in a steady load. Budget: 20 µs per message.
//
// Requirements: 002/FR-005
func BenchmarkAssembleMessage(b *testing.B) {
	e := newEnv(b)
	e.sh.cfg.Limits.ActiveCalls = 1 << 30
	flow := []msg{
		{req: "INVITE", cseq: 1, branch: "b1", fromTag: "f1", sdp: "192.0.2.10:4000"},
		{status: 100, cseq: 1, cseqMethod: "INVITE", branch: "b1", fromTag: "f1"},
		{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "b1", fromTag: "f1", toTag: "t1"},
		{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "b1", fromTag: "f1", toTag: "t1", sdp: "203.0.113.20:5000"},
		{req: "ACK", cseq: 1, branch: "b2", fromTag: "f1", toTag: "t1"},
		{req: "BYE", cseq: 2, branch: "b3", fromTag: "f1", toTag: "t1"},
		{status: 200, cseq: 2, cseqMethod: "BYE", branch: "b3", fromTag: "f1", toTag: "t1"},
		{status: 200, cseq: 2, cseqMethod: "BYE", branch: "b3", fromTag: "f1", toTag: "t1"}, // second node
	}
	const calls = 512
	items := make([]ingest.Item, 0, calls*len(flow))
	for c := range calls {
		for i, m := range flow {
			m.callID = fmt.Sprintf("bench-%d@example.com", c)
			node := "node-a"
			if i == len(flow)-1 {
				node = "node-b"
			}
			it, err := ingest.NewSIP(ingest.SourceAgent, node, t0.UnixNano()+int64(c*1000+i)*ms, alice, bob, agentv1.Transport_TRANSPORT_UDP, m.raw())
			if err != nil {
				b.Fatal(err)
			}
			items = append(items, it)
		}
	}
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		it := items[n%len(items)]
		if n%len(items) == 0 && n > 0 {
			for _, c := range e.sh.Calls() {
				e.sh.CloseCall(c, "bye", t0)
			}
		}
		e.sh.Handle(it)
		n++
	}
	if per := b.Elapsed() / time.Duration(b.N); per > 20*time.Microsecond {
		b.Errorf("%v per message (budget 20 µs)", per)
	}
}
