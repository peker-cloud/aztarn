// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Requirements: 002/FR-021
func TestCorrelatorSummaries(t *testing.T) {
	e := newEnv(t)
	c := answered(e)
	if len(e.sums.got) != 1 || e.sums.got[0].Phase != PhaseStart {
		t.Fatalf("start: %+v", e.sums.got)
	}
	s := e.sums.got[0]
	if s.CallID != callID || s.From != "sip:5550001@example.com" || s.To != "sip:5550002@example.org" || len(s.Nodes) != 1 || s.StartedAt.IsZero() || len(s.Media) != 1 {
		t.Errorf("start summary %+v", s)
	}
	// Several changes within a second give one change summary.
	e.flow("node-a", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 1)
	e.sh.Handle(ingest.FromFingerprint("node-a", &agentv1.Fingerprint{Key: key("192.0.2.10:4000", "203.0.113.20:5000"), Hashes: []uint64{1, 2}}))
	e.flow("node-b", callID, key("192.0.2.10:4000", "203.0.113.20:5000"), 1)
	e.clk.Advance(TickEvery)
	e.sh.Tick(e.clk.Now())
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	e.clk.Advance(EmitEvery)
	e.sh.Tick(e.clk.Now())
	if len(e.sums.got) != 2 || e.sums.got[1].Phase != PhaseChange || len(e.sums.got[1].Media) != 2 || len(e.sums.got[1].Fingerprints) != 1 || len(e.sums.got[1].Nodes) != 2 {
		t.Fatalf("change: %+v", e.sums.got)
	}
	e.sh.CloseCall(c, "bye", e.clk.Now())
	if len(e.sums.got) != 3 || e.sums.got[2].Phase != PhaseClose {
		t.Errorf("close: %+v", e.sums.got)
	}
	NopCorrelator{}.Summary(s) // the default does nothing
}
