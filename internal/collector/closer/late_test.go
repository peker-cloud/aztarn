// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"bytes"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Requirements: 002/FR-012
func TestLateAddition(t *testing.T) {
	e := newEnv(t, 100)
	e.answeredCall("")
	e.sh.CloseAll(assembly.CloseBye, e.clk.Now())
	stored := e.records()[0].(*writeq.CallRecord)
	detail := bytes.Clone(stored.Detail)

	e.clk.Advance(4 * time.Minute)
	bye := e.send(9200, alice, bob, msg{req: "BYE", cseq: 2, branch: "3", toTag: "t"})
	recs := e.records()
	if e.sh.Len() != 0 || len(recs) != 2 {
		t.Fatalf("%d calls, %d records", e.sh.Len(), len(recs))
	}
	la := recs[1].(*writeq.LateAddition)
	if la.CallUUID != stored.UUID || la.UUID == (writeq.UUID{}) {
		t.Errorf("late addition %+v", la)
	}
	d, err := calldetail.DecodeLate(calldetail.Block{DictID: la.DetailDictID, Data: la.Detail})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(d.GetCallUuid(), stored.UUID[:]) || len(d.GetHops()) != 1 || !bytes.Equal(d.GetHops()[0].GetObservations()[0].GetRaw(), bye) {
		t.Errorf("decoded %v", d)
	}
	if !bytes.Equal(stored.Detail, detail) {
		t.Error("stored call changed")
	}

	// After the window: counted, never a new call.
	e.clk.Advance(time.Minute + time.Second)
	e.send(9300, alice, bob, msg{req: "BYE", cseq: 2, branch: "3", toTag: "t"})
	if e.sh.Len() != 0 || len(e.records()) != 2 {
		t.Fatalf("%d calls, %d records", e.sh.Len(), len(e.records()))
	}
	if n := e.reg.Counter("collector_drops_total", ReasonLateDropped).Value(); n != 1 {
		t.Errorf("late_dropped %d", n)
	}
	// Beyond twice the window the entry is forgotten.
	e.clk.Advance(5 * time.Minute)
	e.late.expire(e.clk.Now().UnixNano())
	if e.late.Len() != 0 {
		t.Errorf("%d entries left", e.late.Len())
	}
}

// Requirements: 002/FR-012
func TestLateIndexCap(t *testing.T) {
	e := newEnv(t, 2)
	for _, id := range []string{"c1@example.com", "c2@example.com", "c3@example.com"} {
		e.answeredCall(id)
		e.sh.CloseAll(assembly.CloseBye, e.clk.Now())
		e.clk.Advance(time.Second)
	}
	if e.late.Len() != 2 {
		t.Fatalf("%d entries", e.late.Len())
	}
	if n := e.reg.Counter("collector_drops_total", ReasonLateDropped).Value(); n != 1 {
		t.Errorf("eviction counted %d", n)
	}
	// The evicted call is no longer late; the indexed ones are.
	e.send(9200, alice, bob, msg{req: "BYE", cseq: 2, branch: "3", toTag: "t", callID: "c3@example.com"})
	if len(e.records()) != 4 {
		t.Errorf("%d records", len(e.records()))
	}
	// A call closing again under the same Call-ID replaces its entry.
	e.late.Closed(&assembly.Call{CallID: "c3@example.com"}, e.clk.Now())
	if e.late.Len() != 2 {
		t.Errorf("%d entries after replace", e.late.Len())
	}
}
