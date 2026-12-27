// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package numbers

import (
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

func compile(t *testing.T, d *definitions.Document) *Rules {
	t.Helper()
	d.Format = definitions.Format
	if err := definitions.Validate(d); err != nil {
		t.Fatal(err)
	}
	return Compile(d)
}

func trunk(name string, rules ...definitions.NumberRule) definitions.Trunk {
	return definitions.Trunk{Name: name, Matches: []definitions.Match{{Network: "192.0.2.10"}}, Numbers: rules}
}

// Requirements: 006/FR-023
func TestNormalize(t *testing.T) {
	const both, caller, callee = definitions.SideBoth, definitions.SideCaller, definitions.SideCallee
	r := compile(t, &definitions.Document{
		Numbers: []definitions.NumberRule{
			{Side: both, Prefix: "00", Remove: 2},
			{Side: callee, Prefix: "0", Remove: 1, Add: "99"},
			{Side: both, MinLength: 10, MaxLength: 10, Add: "99"},
			{Side: both, MinLength: 10, MaxLength: 10, Add: "77"}, // the one before is first
			{Side: both, Prefix: "5", MaxLength: 2, Remove: 2},
			{Side: both, MinLength: 32, Add: strings.Repeat("9", 16)},
		},
		Trunks: []definitions.Trunk{
			trunk("a", definitions.NumberRule{Side: callee, Prefix: "1234", Remove: 4}),
			trunk("b", definitions.NumberRule{Side: callee, Prefix: "1234", Remove: 4, Add: "8"}, definitions.NumberRule{Side: caller, Prefix: "7", Remove: 1}),
		},
	})
	for _, c := range []struct{ side, digits, in, out, want string }{
		{callee, "0015550100", "", "", "15550100"},
		{caller, "0015550100", "", "", "15550100"},
		{callee, "05550100", "", "", "995550100"},
		{caller, "05550100", "", "", "05550100"}, // only of the callee
		{caller, "5550100123", "", "", "995550100123"},
		{caller, "555010012", "", "", "555010012"},     // too short
		{caller, "55501001234", "", "", "55501001234"}, // too long
		{callee, "1234005550", "a", "b", "005550"},     // that of the incoming trunk, and no other one after it
		{callee, "1234005550", "", "b", "8005550"},
		{callee, "1234005550", "c", "", "991234005550"},
		{caller, "7001", "a", "b", "001"},
		{callee, "50", "", "", "50"},                                       // nothing would be left
		{callee, strings.Repeat("1", 50), "", "", strings.Repeat("1", 50)}, // it would be too long
		{callee, "1000", "", "", "1000"},
	} {
		if got := r.Normalize(c.side, c.digits, c.in, c.out); got != c.want {
			t.Errorf("%s %s of %q and %q: %s, want %s", c.side, c.digits, c.in, c.out, got, c.want)
		}
	}
	if to, other := r.Written(callee, "05550100"); to != "995550100" || !other {
		t.Errorf("written as %s, %v", to, other)
	}
	if to, other := r.Written(callee, "1000"); to != "1000" || other {
		t.Errorf("written as %s, %v", to, other)
	}
}

// Requirements: 006/FR-030
func TestDestination(t *testing.T) {
	r := compile(t, &definitions.Document{Destinations: []definitions.Destination{
		{Name: "national", Prefixes: []string{"99"}}, {Name: "mobile", Prefixes: []string{"9915", "9916"}}, {Name: "short", Prefixes: []string{"1"}},
	}})
	for number, want := range map[string]string{"995550100": "national", "9915550100": "mobile", "9916": "mobile", "991": "national", "9": "", "1000": "short", "": "", "2000": ""} {
		if got := r.Destination(number); got != want {
			t.Errorf("%s: %q, want %q", number, got, want)
		}
	}
	if got := Compile(&definitions.Document{}).Destination("995550100"); got != "" {
		t.Errorf("without groups: %q", got)
	}
}
