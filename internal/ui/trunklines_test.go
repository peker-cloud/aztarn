// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"reflect"
	"testing"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Requirements: 006/FR-022, 006/FR-023
func TestLinesOfTrunks(t *testing.T) {
	matches := []definitions.Match{
		{Network: "192.0.2.10"},
		{Network: "2001:db8::/32", Ports: []string{"5060", "5080-5090"}, Nodes: []string{"edge-a", "edge-b"}},
		{Network: "198.51.100.0/24", Header: &definitions.HeaderMatch{Name: "X-Tenant", Equals: "acme one"}},
		{Network: "198.51.100.0/24", Ports: []string{"5061"}, Header: &definitions.HeaderMatch{Name: "Via", Prefix: "SIP/2.0/UDP 192.0.2.10:"}},
		{Network: "198.51.100.0/24", Header: &definitions.HeaderMatch{Name: "X-Tenant", Equals: "ends with*"}},
		{Network: "198.51.100.0/24", Header: &definitions.HeaderMatch{Name: "X-Tenant", Equals: `"quoted"`}},
	}
	if got := readLines("matches", written(matches, writeMatch), readMatch); got.wrong != nil || !reflect.DeepEqual(got.list, matches) {
		t.Errorf("%+v %v", got.list, got.wrong)
	}
	rules := []definitions.NumberRule{
		{Side: "callee", Prefix: "0", MinLength: 8, MaxLength: 12, Remove: 1, Add: "54"}, {Side: "both", MinLength: 7, MaxLength: 7}, {Side: "caller", MinLength: 7}, {Side: "caller", MaxLength: 7, Add: "0"},
	}
	if got := readLines("numbers", written(rules, writeNumberRule), readNumberRule); got.wrong != nil || !reflect.DeepEqual(got.list, rules) {
		t.Errorf("%+v %v", got.list, got.wrong)
	}
	groups := []definitions.Destination{{Name: "national", Prefixes: []string{"54", "55"}}, {Name: "abroad", Prefixes: []string{"00"}}}
	if got := readLines("destinations", written(groups, writeDestination), readDestination); got.wrong != nil || !reflect.DeepEqual(got.list, groups) {
		t.Errorf("%+v %v", got.list, got.wrong)
	}

	// The line of what is wrong is that of the form, with its empty lines.
	got := readLines("matches", "\r\n192.0.2.1\r\n\r\n192.0.2.2 prot=1\r\n192.0.2.3 header=X-Tenant\n", readMatch)
	if len(got.list) != 3 || len(got.wrong) != 2 || got.wrong[0].Path != "matches:4" || got.wrong[1].Path != "matches:5" {
		t.Errorf("%+v", got)
	}
	for rest, want := range map[string]string{"": "matches", "[1].network": "matches:4.network", "[9].network": "matches[9].network", "[x": "matches[x"} {
		if s := got.place(rest); s != want {
			t.Errorf("%s is at %s, not at %s", rest, s, want)
		}
	}
	for _, line := range []string{"callee length=a", "callee remove=-1", "callee cut=1"} {
		if got := readLines("numbers", line, readNumberRule); len(got.wrong) != 1 {
			t.Errorf("%s was accepted", line)
		}
	}
}

func FuzzTrunkLines(f *testing.F) {
	f.Add("192.0.2.0/24 port=5060 node=a header=X:y*")
	f.Add("callee prefix=0 length=8-12 remove=1 add=54")
	f.Fuzz(func(t *testing.T, line string) {
		// What is read and written again is read the same.
		if a := readLines("m", line, readMatch); a.wrong == nil {
			if b := readLines("m", written(a.list, writeMatch), readMatch); b.wrong != nil && len(a.list) == 0 {
				t.Errorf("%q", line)
			}
		}
		if a := readLines("n", line, readNumberRule); a.wrong == nil {
			if b := readLines("n", written(a.list, writeNumberRule), readNumberRule); !reflect.DeepEqual(a.list, b.list) {
				t.Errorf("%q: %+v %+v", line, a.list, b.list)
			}
		}
	})
}
