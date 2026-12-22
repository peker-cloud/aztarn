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
)

// Requirements: 002/FR-019
func TestIndexFilters(t *testing.T) {
	ix := NewIndex(4)
	yes, no := true, false
	put := func(shard int, r IndexRow) { ix.Part(shard).Put(r) }
	put(0, IndexRow{CallUUID: "1", CallID: "abc@example.com", Caller: "5550001", Callee: "5550002", NodeIDs: []string{"node-a"}, Src: netip.MustParseAddrPort("192.0.2.10:5060"), State: Confirmed, FirstAt: t0})
	put(1, IndexRow{CallUUID: "2", CallID: "def@example.com", Caller: "5550003", NodeIDs: []string{"node-b"}, Dst: netip.MustParseAddrPort("198.51.100.7:5060"), State: Early, Partial: true, FirstAt: t0.Add(time.Second)})
	put(3, IndexRow{CallUUID: "3", CallID: "ghi@example.com", ToURI: "sip:5550002@example.org", NodeIDs: []string{"node-a", "edge/7"}, State: Trying, FirstAt: t0.Add(2 * time.Second)})
	for name, tc := range map[string]struct {
		f    Filter
		want []string
	}{
		"all":         {Filter{}, []string{"3", "2", "1"}},
		"text":        {Filter{Text: "555000"}, []string{"3", "2", "1"}},
		"text callee": {Filter{Text: "5550002"}, []string{"3", "1"}},
		"call-id":     {Filter{Text: "DEF@"}, []string{"2"}},
		"node":        {Filter{NodeIDs: []string{"node-a"}}, []string{"3", "1"}},
		"address":     {Filter{Addr: netip.MustParsePrefix("198.51.100.0/24")}, []string{"2"}},
		"state":       {Filter{States: []State{Trying, Confirmed}}, []string{"3", "1"}},
		"partial":     {Filter{Partial: &yes}, []string{"2"}},
		"not partial": {Filter{Partial: &no}, []string{"3", "1"}},
	} {
		rows, more := ix.Query(tc.f, nil, 0)
		var got []string
		for _, r := range rows {
			got = append(got, r.CallUUID)
		}
		if !slices.Equal(got, tc.want) || more {
			t.Errorf("%s: %v more=%v, want %v", name, got, more, tc.want)
		}
	}
	rows, _ := ix.Query(Filter{}, func(e *Event) bool { return e.CallUUID != "2" }, 0)
	if len(rows) != 2 {
		t.Errorf("scope: %d rows", len(rows))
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
		ix.Part(i % 4).Put(IndexRow{CallUUID: fmt.Sprintf("%05d", i), FirstAt: t0.Add(time.Duration(i) * time.Millisecond)})
	}
	rows, more := ix.Query(Filter{}, nil, 5000)
	if len(rows) != MaxRows || !more || rows[0].CallUUID != "01499" {
		t.Errorf("%d rows, more %v, first %s", len(rows), more, rows[0].CallUUID)
	}
	if rows, more := ix.Query(Filter{}, nil, 10); len(rows) != 10 || !more {
		t.Errorf("limit 10: %d %v", len(rows), more)
	}
}

// Requirements: 002/FR-019
func TestIndexRowFieldNames(t *testing.T) {
	b, _ := json.Marshal(IndexRow{})
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	want := strings.Fields("call_uuid call_id state partial caller callee from_uri to_uri node_ids src dst first_at hops flows")
	if len(m) != len(want) {
		t.Errorf("%d fields: %s", len(m), b)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %s in %s", k, b)
		}
	}
}
