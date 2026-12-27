// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

func (e *env) measured(node, src, dst string, d agentv1.Direction, packets, lost uint64) {
	e.t.Helper()
	it, err := ingest.FromFlowSnapshot(node, &agentv1.FlowSnapshot{
		Key: key(src, dst), CallId: []byte(callID), Direction: d, Stats: &agentv1.RtpStats{Packets: packets, Lost: lost, FirstAtNs: 1, LastAtNs: 2},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.sh.Handle(it)
}

func (e *env) row() *live.IndexRow {
	e.t.Helper()
	rows, _ := e.hub.Query(nil, access.Everything(), 0)
	if len(rows) != 1 {
		e.t.Fatalf("%d rows", len(rows))
	}
	return rows[0]
}

func media(r *live.IndexRow, caller, callee *live.Totals) bool {
	return r.Media.Same(live.Media{FromCaller: caller, FromCallee: callee})
}

// Requirements: 005/FR-003
func TestLiveTotals(t *testing.T) {
	const there, back = agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER, agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	const a, b = "192.0.2.10:4000", "203.0.113.20:5000"
	e := newEnv(t)
	answered(e)
	e.sh.Flush(e.clk.Now())
	before := e.row()
	if !media(before, nil, nil) {
		t.Errorf("without media: %+v", before.Media)
	}
	e.measured("node-a", a, b, there, 900, 100)
	e.measured("node-b", a, b, there, 1000, 1)
	e.measured("node-a", "192.0.2.10:4002", "203.0.113.20:5002", agentv1.Direction_DIRECTION_UNSPECIFIED, 5000, 9)
	e.sh.Flush(e.clk.Now())
	first := e.row()
	if !media(first, &live.Totals{Packets: 1000, Lost: 1}, nil) {
		t.Errorf("of two nodes the larger, and nothing of a flow without direction: %+v, %+v", first.Media.FromCaller, first.Media.FromCallee)
	}
	if !media(before, nil, nil) {
		t.Error("a row that was read changed")
	}
	e.measured("node-a", b, a, back, 500, 3)
	e.sh.Flush(e.clk.Now())
	if !media(e.row(), &live.Totals{Packets: 1000, Lost: 1}, &live.Totals{Packets: 500, Lost: 3}) {
		t.Error("the other direction")
	}
	// The media stops; the call goes on with what was counted.
	e.clk.Advance(30 * time.Second)
	e.send("node-a", 30_000, alice, bob, msg{req: "INFO", cseq: 3, branch: "i", fromTag: "f1", toTag: "t1"})
	e.sh.Flush(e.clk.Now())
	if !media(e.row(), &live.Totals{Packets: 1000, Lost: 1}, &live.Totals{Packets: 500, Lost: 3}) {
		t.Error("after the media stopped")
	}
}

// Requirements: 005/FR-003
func TestLiveTotalsWhenTheCalleeOffers(t *testing.T) {
	e := newEnv(t)
	e.send("node-a", 0, alice, bob, invite)
	ok := resp(200, "t1")
	ok.sdp = "203.0.113.20:5000"
	e.send("node-a", 900, bob, alice, ok)
	e.measured("node-a", "203.0.113.20:5000", "192.0.2.10:4000", agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER, 10, 0)
	e.sh.Flush(e.clk.Now())
	if !media(e.row(), nil, &live.Totals{Packets: 10}) {
		t.Errorf("%+v", e.row().Media)
	}
}
