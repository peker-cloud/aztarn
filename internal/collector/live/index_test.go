// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Requirements: 002/FR-019
func TestIndexFilters(t *testing.T) {
	ix := NewIndex(4)
	put := func(shard int, r *IndexRow) { ix.Part(shard).Put(r) }
	put(0, &IndexRow{CallUUID: "1", CallID: "abc@example.com", Caller: "5550001", Callee: "5550002", NodeIDs: []string{"node-a"}, Src: netip.MustParseAddrPort("192.0.2.10:5060"), State: Confirmed, FirstAt: t0})
	put(1, &IndexRow{CallUUID: "2", CallID: "def@example.com", Caller: "5550003", NodeIDs: []string{"node-b"}, Dst: netip.MustParseAddrPort("198.51.100.7:5060"), State: Early, Partial: true, FirstAt: t0.Add(time.Second)})
	put(3, &IndexRow{CallUUID: "3", CallID: "ghi@example.com", Caller: "5550009", Callee: "5550002", NodeIDs: []string{"node-a", "edge/7"}, State: Trying, FirstAt: t0.Add(2 * time.Second)})
	for text, want := range map[string][]string{
		"":                          {"3", "2", "1"},
		"number:555000*":            {"3", "2", "1"},
		"to:5550002":                {"3", "1"},
		"callid:def@*":              {"2"},
		"node:node-a":               {"3", "1"},
		"dst:198.51.100.0/24":       {"2"},
		"state:trying":              {"3"},
		"-state:early":              {"3", "1"},
		"partial:yes":               {"2"},
		"partial:no src:192.0.2.10": {"1"},
	} {
		rows, more := ix.Query(parse(t, text), access.Everything(), 0)
		var got []string
		for _, r := range rows {
			got = append(got, r.CallUUID)
		}
		if !slices.Equal(got, want) || more {
			t.Errorf("%q: %v more=%v, want %v", text, got, more, want)
		}
	}
	if rows, _ := ix.Query(nil, only(t, "node-a"), 0); len(rows) != 2 {
		t.Errorf("scope: %d rows", len(rows))
	}
	if rows, _ := ix.Query(nil, access.Scope{}, 0); len(rows) != 0 {
		t.Errorf("the empty scope: %d rows", len(rows))
	}
	last := ix.Part(1).Put(&IndexRow{CallUUID: "2", State: Confirmed})
	if last == nil || last.State != Early {
		t.Errorf("the row before: %+v", last)
	}
	ix.Part(1).Delete("2")
	if ix.Part(1).Len() != 0 {
		t.Error("delete")
	}
}

// Requirements: 002/FR-019
func TestIndexLimit(t *testing.T) {
	ix := NewIndex(4)
	for i := range 1500 {
		ix.Part(i % 4).Put(&IndexRow{CallUUID: fmt.Sprintf("%05d", i), FirstAt: t0.Add(time.Duration(i) * time.Millisecond)})
	}
	rows, more := ix.Query(nil, access.Everything(), 5000)
	if len(rows) != MaxRows || !more || rows[0].CallUUID != "01499" {
		t.Errorf("%d rows, more %v, first %s", len(rows), more, rows[0].CallUUID)
	}
	if rows, more := ix.Query(nil, access.Everything(), 10); len(rows) != 10 || !more {
		t.Errorf("limit 10: %d %v", len(rows), more)
	}
}

// Requirements: 005/FR-003
func TestSameTotals(t *testing.T) {
	row := func(packets, lost uint64) *IndexRow {
		return &IndexRow{Media: Media{FromCaller: &Totals{packets, lost}}}
	}
	if !row(5, 1).Same(row(5, 1)) || row(5, 1).Same(row(6, 1)) || row(5, 1).Same(row(5, 2)) || row(5, 1).Same(&IndexRow{}) {
		t.Error("a change of the totals is a change of the row, and nothing else is")
	}
}

// Requirements: 002/FR-019
func TestIndexRowFieldNames(t *testing.T) {
	b, _ := json.Marshal(&IndexRow{})
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	want := strings.Fields("call_uuid call_id state partial caller callee from_uri to_uri node_ids src dst first_at hops flows media trunk_in trunk_out tenant tenant_out provisional")
	if len(m) != len(want) {
		t.Errorf("%d fields: %s", len(m), b)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %s in %s", k, b)
		}
	}
}
