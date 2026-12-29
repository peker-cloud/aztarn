// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// place is the first place that accepts every field of a test query.
func place(s string) Place {
	switch {
	case strings.Contains(s, "header:"):
		return DeepSearch
	case strings.Contains(s, "method:"):
		return Transactions
	case strings.Contains(s, "state:"):
		return Live
	}
	return Calls
}

// The canonical text shows the tree: the grammar, the values and the
// examples of contracts/query-language.md.
//
// Requirements: 004/FR-001, 004/FR-016
func TestParse(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"", ""},
		{"  \t\n", ""},
		{"to:*8888", "to:*8888"},
		{"from:541144* code:>=500", "from:541144* code:>=500"},
		{`node:sbc-1 code:>=500 duration:<3s -ua:"probe"`, "node:sbc-1 code:>=500 duration:<3s -ua:probe"},
		{"(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:network", "(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:network"},
		{"srd:>3s -codec:PCMU", "srd:>3s -codec:PCMU"},
		{"number:none partial:yes", "number:none partial:yes"},

		// Precedence: side by side binds more than OR.
		{"code:1 code:2 OR code:3 code:4", "code:1 code:2 OR code:3 code:4"},
		{"code:1 (code:2 OR code:3) code:4", "code:1 (code:2 OR code:3) code:4"},
		{"((code:1))((code:2)code:3)", "code:1 code:2 code:3"},
		{"(code:1 OR code:2) OR code:3", "code:1 OR code:2 OR code:3"},
		{"-(code:1 code:2)", "-(code:1 code:2)"},
		{"-(-code:1)", "-(-code:1)"},
		{"-(code:1)", "-code:1"},

		// Names, aliases, and words.
		{"FROM:1 Pdd:1", "from:1 srd:1s"},
		{`callid:a:b@example.com`, "callid:a:b@example.com"},
		{`callid:a..b`, `callid:"a..b"`},
		{`callid:-x`, "callid:-x"},
		{`callid:"a \"b\" \\ (c)"`, `callid:"a \"b\" \\ (c)"`},
		{`callid:a\b callid:"a\\b"`, `callid:a\b callid:a\b`},
		{`callid:OR`, `callid:OR`},
		{`ua:"a*b"`, `ua:"a*b"`},
		{`ua:"none" ua:none ua:None`, `ua:"none" ua:none ua:none`},
		{`ua:Example*`, `ua:Example*`},
		{`ua:*Example*`, `ua:Example`},
		{`codec:*cm*`, `codec:*cm*`},
		{`node:">x"`, `node:">x"`},

		// Numbers by digits, or as text.
		{`from:"+54 11-4444.8888"`, "from:541144448888"},
		{"from:+54*", "from:54*"},
		{"number:*444*", "number:*444*"},
		{"from:alice", "from:alice"},
		{"from:Alice*", "from:Alice*"},
		{"from.raw:+54*", "from.raw:+54*"},
		{"from:" + strings.Repeat("1", 65), "from:" + strings.Repeat("1", 65)},

		// Measures.
		{"code:400..499 code:0486", "code:400..499 code:486"},
		{`code:"486" code:>="500" code:"400".."499"`, "code:486 code:>=500 code:400..499"},
		{"duration:250ms duration:5m duration:1h duration:7", "duration:250ms duration:300s duration:3600s duration:7s"},
		{"duration:1.5s duration:0.5ms jitter:<=2000.001ms", "duration:1500ms duration:0.5ms jitter:<=2000.001ms"},
		{"duration:1s..1.5s", "duration:1s..1500ms"},
		{"ended:>=2026-01-05T10:00:00Z", "ended:>=2026-01-05T10:00:00Z"},
		{`ended:>"2026-01-05 10:00" ended:<=2026-01-05`, "ended:>2026-01-05T10:00:00Z ended:<=2026-01-05T00:00:00Z"},
		{`ended:2026-01-05T10:00:00.1234567-03:00.."2026-01-05T15:00:00+01:00"`, "ended:2026-01-05T13:00:00.123456Z..2026-01-05T14:00:00Z"},
		{"ended:none", "ended:none"},
		{"loss:>1.50 mos:3..3.5", "loss:>1.5 mos:3..3.5"},

		// Addresses.
		{"ip:192.0.2.77/24 ip:192.0.2.1/32", "ip:192.0.2.0/24 ip:192.0.2.1"},
		{"src:2001:DB8::1 src:2001:db8::/32", "src:2001:db8::1 src:2001:db8::/32"},

		// Closed sets.
		{"release:CALLER release:16 severity:Warning", "release:caller release:16 severity:warning"},
		{"method:options", "method:OPTIONS"},
		{"state:early", "state:early"},
		{`header:X-Campaign header:"X-Campaign=77 31" code:200`, `header:X-Campaign header:"X-Campaign=77 31" code:200`},
	} {
		q, err := parse(c.text, place(c.text))
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		if got := q.String(); got != c.want {
			t.Errorf("%s\n gives %s\n want  %s", c.text, got, c.want)
		}
		again, err := parse(c.want, place(c.text))
		if err != nil || again.String() != c.want {
			t.Errorf("%s parsed again: %v %v", c.want, again, err)
		}
	}
}

// Requirements: 004/FR-001, 004/FR-016
func TestConditionPosition(t *testing.T) {
	const s = `from:1  -(code:400..499 OR ua:"a b")`
	q, err := parse(s, Calls)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	q.Conditions(func(c *Condition) { got = append(got, s[c.Position:c.Position+c.Length]) })
	if want := []string{"from:1", "code:400..499", `ua:"a b"`}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// Every mistake names its code, its place and what is accepted there.
//
// Requirements: 004/FR-016, 004/FR-017
func TestMistakes(t *testing.T) {
	const invalid, unknown, notHere = "AZ-1300", "AZ-1301", "AZ-1302"
	for _, c := range []struct {
		text     string
		place    Place
		code     string
		pos, len int
		accepted string // one of them
	}{
		{"8888", Calls, invalid, 0, 4, "number:"},
		{`code:200 "some text"`, Calls, invalid, 9, 5, "callid:"},
		{":x", Calls, invalid, 0, 2, "number:"},
		{"form:1", Calls, unknown, 0, 4, "from"},
		{"code:200 calid:x", Calls, unknown, 9, 5, "callid"},
		{"zzzzzz:1", Calls, unknown, 0, 6, "release"},
		{"method:INVITE", Calls, notHere, 0, 6, "transactions"},
		{"header:X", Calls, notHere, 0, 6, "deep_search"},
		{"-code:200", Live, notHere, 1, 4, "calls"},
		{"state:early", Calls, notHere, 0, 5, "live"},
		{"codec:PCMU", Transactions, notHere, 0, 5, "calls"},
		{"(code:1", Calls, invalid, 0, 1, ""},
		{"code:1)", Calls, invalid, 6, 1, ""},
		{"()", Calls, invalid, 1, 1, ""},
		{"OR code:1", Calls, invalid, 0, 1, ""},
		{"code:1 OR", Calls, invalid, 9, 0, ""},
		{"code:1 OR OR code:2", Calls, invalid, 10, 1, ""},
		{"code:1 or code:2", Calls, invalid, 7, 2, "number:"},
		{"- code:1", Calls, invalid, 0, 1, ""},
		{"--code:1", Calls, invalid, 0, 1, ""},
		{"code:1 -", Calls, invalid, 7, 1, ""},
		{"code:", Calls, invalid, 5, 0, ""},
		{"code: 200", Calls, invalid, 5, 0, ""},
		{"code:(200)", Calls, invalid, 5, 0, ""},
		{"code:abc", Calls, invalid, 5, 3, ">=500"},
		{"code:4xx", Calls, invalid, 5, 3, "486"},
		{"code:-1", Calls, invalid, 5, 2, "486"},
		{"code:99999999999", Calls, invalid, 5, 11, ""},
		{"code:499..400", Calls, invalid, 5, 8, ""},
		{"code:>400..499", Calls, invalid, 5, 6, ""},
		{"code:400..", Calls, invalid, 10, 0, ""},
		{"code:>none", Calls, invalid, 6, 4, ""},
		{"code:none..5", Calls, invalid, 5, 4, ""},
		{"duration:3x", Calls, invalid, 9, 2, "3s"},
		{"duration:0.0001ms", Calls, invalid, 9, 8, ""},
		{"loss:1.", Calls, invalid, 5, 2, "1.5"},
		{"loss:1e3", Calls, invalid, 5, 3, "1.5"},
		{"src:192.0.2", Calls, invalid, 4, 7, "192.0.2.0/24"},
		{"src:fe80::1%eth0", Calls, invalid, 4, 12, ""},
		{"src:192.0.2.0/33", Calls, invalid, 4, 12, ""},
		{"partial:maybe", Calls, invalid, 8, 5, "yes"},
		{"release:128", Calls, invalid, 8, 3, "network"},
		{"ua:>5", Calls, invalid, 3, 1, "contains"},
		{"from:100..200", Calls, invalid, 5, 8, "prefix"},
		{"from:*", Calls, invalid, 5, 1, ""},
		{"from:1*2", Calls, invalid, 5, 3, ""},
		{`from:""`, Calls, invalid, 5, 2, ""},
		{`ua:"abc`, Calls, invalid, 3, 4, ""},
		{`ua:a"bc"`, Calls, invalid, 4, 1, ""},
		{`ua:"a"b`, Calls, invalid, 6, 1, ""},
		{`ua:"a\n"`, Calls, invalid, 5, 1, `\\`},
		{"ua:a\x00b", Calls, invalid, 4, 1, ""},
		{"ua:\xff", Calls, invalid, 3, 1, ""},
		{"header:none", DeepSearch, invalid, 7, 4, "contains"},
		{"header:a@b", DeepSearch, invalid, 7, 3, "header:X-Campaign"},
		{"header:X=", DeepSearch, invalid, 7, 2, ""},
		{"-header:X", DeepSearch, invalid, 1, 8, ""},
		{"code:1 OR header:X", DeepSearch, invalid, 10, 8, ""},
	} {
		_, err := parse(c.text, c.place)
		if err == nil {
			t.Errorf("%q is accepted", c.text)
			continue
		}
		if err.Code.ID() != c.code || err.Position != c.pos || err.Length != c.len {
			t.Errorf("%q: %s at %d, %d long; want %s at %d, %d long: %v", c.text, err.Code.ID(), err.Position, err.Length, c.code, c.pos, c.len, err)
		}
		if c.accepted != "" && !slices.Contains(err.Accepted, c.accepted) {
			t.Errorf("%q: accepted %q, without %q", c.text, err.Accepted, c.accepted)
		}
		for _, lang := range i18n.Languages {
			if m := err.Localized(i18n.For(lang)); strings.Contains(m, "%!") || strings.Contains(m, "query.") {
				t.Errorf("%q in %s: %s", c.text, lang, m)
			}
		}
	}
}

// Requirements: 004/FR-017
func TestLimits(t *testing.T) {
	conditions := func(n int) string { return strings.TrimSpace(strings.Repeat("code:1 ", n)) }
	levels := func(n int) string { return strings.Repeat("(", n) + "code:1" + strings.Repeat(")", n) }
	long := func(n int) string { return "ua:" + strings.Repeat("a", n-3) }
	for name, c := range map[string]struct{ ok, over string }{
		"conditions": {conditions(MaxConditions), conditions(MaxConditions + 1)},
		"levels":     {levels(MaxLevels), levels(MaxLevels + 1)},
		"length":     {long(MaxText), long(MaxText + 1)},
	} {
		if _, err := parse(c.ok, Calls); err != nil {
			t.Errorf("%s at the limit: %v", name, err)
		}
		if _, err := parse(c.over, Calls); err == nil || err.Code != errcode.QueryLimit {
			t.Errorf("%s over the limit: %v", name, err)
		}
	}
}

// Requirements: 004/FR-005, 004/FR-016
func TestExactAndIndexed(t *testing.T) {
	for _, c := range []struct {
		text           string
		exact, indexed bool
	}{
		{"", false, false},
		{"from:1144448888", true, true},
		{"number:1144448888 code:500", true, true},
		{"callid:a@example.com", true, true},
		{"from:1144*", false, true},
		{"from:*1144*", false, false},
		{"from:alice", true, false},
		{"-from:1144448888", false, false},
		{"from:none", false, false},
		{"from:1 OR to:2", true, true},
		{"from:1 OR code:500", false, true},
		{"from:1 OR node:a", false, false},
		{"(from:1 OR node:a) to:2", true, true},
		{"(from:1 node:a) OR callid:x", true, true},
		{"callid:a*", false, false},
		{"code:>=500", false, true},
		{"src:192.0.2.0/24", false, true},
		{"node:a duration:>3s", false, false},
		{"trunk:a", false, true},
		{"group:018f3c2e-7d10-7a4b-9c55-1f2e3d4c5b6a code:200", false, true},
		{"trunk.out:a", false, true},
		{"trunk:a*", false, false},
		{"destination:a", false, false},
	} {
		q, err := parse(c.text, Calls)
		if err != nil {
			t.Fatalf("%s: %v", c.text, err)
		}
		if q.Exact() != c.exact || q.Indexed() != c.indexed {
			t.Errorf("%s: exact %t, indexed %t", c.text, q.Exact(), q.Indexed())
		}
	}
	q, _ := parse("tenant:a tenant:none code:200", Calls)
	if got := fmt.Sprint(q.NotMeasured()); got != "[]" { // every field is measured since 008
		t.Errorf("not measured: %s", got)
	}
}

// The catalog is complete: contracts/query-language.md lists the fields.
//
// Requirements: 004/FR-001, 004/FR-016
func TestCatalog(t *testing.T) {
	want := strings.Fields("from to number from.raw to.raw callid src dst ip port node node.first code method ua codec duration ended srd release loss jitter partial state trunk trunk.in trunk.out destination media mos finding severity group tenant header")
	var got []string
	for i := range Fields() {
		f := &Fields()[i]
		got = append(got, f.Name)
		if len(f.Operators) == 0 || len(f.Where) == 0 || (f.Type == TypeEnum) != (len(f.Values) > 0) {
			t.Errorf("%s: %+v", f.Name, f)
		}
		for _, lang := range i18n.Languages {
			if d := i18n.For(lang).T(f.Description); d == "" || d == f.Description {
				t.Errorf("%s has no description in %s", f.Name, lang)
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("fields %v\nwant %v", got, want)
	}
	if Lookup("PDD") != Lookup("srd") || Lookup("nothing") != nil {
		t.Error("an alias is not found, or an unknown field is")
	}
}
