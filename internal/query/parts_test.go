// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
)

// joined checks that the parts are the text, with only spaces between them,
// and returns them.
func joined(t *testing.T, s string) (out []string) {
	t.Helper()
	end := 0
	for _, p := range query.Parts(s) {
		if p.Position < end || p.Length < 1 || p.Position+p.Length > len(s) || strings.Trim(s[end:p.Position], " \t\r\n") != "" {
			t.Fatalf("%q: part %+v after %d", s, p, end)
		}
		end = p.Position + p.Length
		out = append(out, s[p.Position:end])
	}
	if strings.Trim(s[end:], " \t\r\n") != "" {
		t.Fatalf("%q: %q is in no part", s, s[end:])
	}
	return out
}

// conditions returns those of a tree.
func conditions(n *query.Node) (out []*query.Condition) {
	if n == nil {
		return nil
	}
	if n.Cond != nil {
		return append(out, n.Cond)
	}
	for _, k := range n.Nodes {
		out = append(out, conditions(k)...)
	}
	return out
}

// sameParts compares the parts with what the parser reads.
func sameParts(t *testing.T, s string, q *query.Query) {
	t.Helper()
	var got []query.Part
	for _, p := range query.Parts(s) {
		if p.Field != nil {
			got = append(got, p)
		}
	}
	want := conditions(q.Root)
	if len(got) != len(want) {
		t.Fatalf("%q: %d parts are conditions, want %d", s, len(got), len(want))
	}
	for i, c := range want {
		if p := got[i]; p.Position != c.Position || p.Length != c.Length || p.Field != c.Field {
			t.Fatalf("%q: part %+v, the parser reads %d+%d", s, p, c.Position, c.Length)
		}
	}
}

// Requirements: 005/FR-012
func TestParts(t *testing.T) {
	// The same table tests the scripts of the search screen.
	raw, err := os.ReadFile("testdata/parts.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []struct {
		Text  string
		Parts []string
	}
	if err := json.Unmarshal(raw, &examples); err != nil || len(examples) < 10 {
		t.Fatal(len(examples), err)
	}
	for _, x := range examples {
		if got := joined(t, x.Text); !slices.Equal(got, x.Parts) {
			t.Errorf("%q: %q, want %q", x.Text, got, x.Parts)
		}
	}
	for _, s := range querytest.Queries {
		q, err := query.Parse(s, query.Calls)
		if err != nil {
			t.Fatal(err)
		}
		joined(t, s)
		sameParts(t, s, q)
	}
}

// Requirements: 005/FR-012
func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"1155550142": "number:1155550142", " 1155550142\n": "number:1155550142", "+54 11 5555-0142": "number:541155550142", "(011) 5555.0142": "number:01155550142",
		"first@example.com": "callid:first@example.com", "a:b*c@192.0.2.1": `callid:"a:b*c@192.0.2.1"`,
		// These say more than one thing, or are a query already.
		"": "", "*0142": "*0142", "alice": "alice", "192.0.2.10": "192.0.2.10", "2001:db8::1": "2001:db8::1", "sip:alice@example.com": "sip:alice@example.com",
		"number:1155550142": "number:1155550142", "callid:first@example.com": "callid:first@example.com", "ua:a@b": "ua:a@b", "a@example.com code:486": "a@example.com code:486",
		strings.Repeat("1", 65): strings.Repeat("1", 65), `a"@b`: `a"@b`, "-1155550142": "-1155550142", "--": "--", "@": "@", "1155550142 1155550143": "1155550142 1155550143",
	} {
		got := query.Plain(in)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if again := query.Plain(got); again != got {
			t.Errorf("%q: %q the second time", got, again)
		}
		if got != in {
			if _, err := query.Parse(got, query.Calls); err != nil {
				t.Errorf("%q: %v", got, err)
			}
		}
	}
}

// Requirements: 005/FR-012
func TestMeant(t *testing.T) {
	for in, want := range map[string][]string{
		"code:486": nil, "": nil, "code:x": nil, "(code:486": nil,
		"*0142":                {"number:*0142", "from:*0142", "to:*0142"},
		"alice":                {"number:alice", "node:alice", "ua:alice", "codec:alice", "callid:alice"},
		"John Smith":           {`number:"John Smith"`, `node:"John Smith"`, `ua:"John Smith"`, `codec:"John Smith"`, `callid:"John Smith"`},
		"192.0.2.10":           {"ip:192.0.2.10", "src:192.0.2.10", "dst:192.0.2.10"},
		"192.0.2.0/24":         {"ip:192.0.2.0/24", "src:192.0.2.0/24", "dst:192.0.2.0/24"},
		"2001:db8::1":          {"ip:2001:db8::1", "src:2001:db8::1", "dst:2001:db8::1"},
		"sip:alice@192.0.2.1":  {"number:alice", "from:alice", "to:alice"},
		"code:486 1155550142":  {"code:486 number:1155550142", "code:486 from:1155550142", "code:486 to:1155550142"},
		"-a@example.com node:": {"-callid:a@example.com node:"},
		"to:*0142 cod:486":     {"to:*0142 code:486", "to:*0142 codec:486", "to:*0142 node:486"},
		"zzzzzzzzz:1":          nil,
		"too:*0142":            {"to:*0142"}, // mos takes only numbers
	} {
		if got := query.Meant(in, query.Calls); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Requirements: 005/FR-012
func TestCompose(t *testing.T) {
	for _, x := range []struct {
		field string
		op    query.Operator
		value string
		want  string
	}{
		{"to", query.OpSuffix, "0142", "to:*0142"},
		{"to", query.OpEqual, "+54 11 5555-0142", "to:541155550142"},
		{"to", query.OpEqual, "*0142", "to:*0142"},
		{"number", query.OpContains, "5550", "number:*5550*"},
		{"from", query.OpPrefix, "+54 11", "from:5411*"},
		{"node", query.OpPrefix, "a b", "node:a b*"}, // a mistake, which the search explains
		{"ua", query.OpContains, `Example "PBX"`, `ua:"Example \"PBX\""`},
		{"code", query.OpGreaterEqual, "500", "code:>=500"},
		{"code", query.OpEqual, "400..499", "code:400..499"},
		{"duration", query.OpLess, "5s", "duration:<5s"},
		{"src", query.OpEqual, "192.0.2.0/24", "src:192.0.2.0/24"},
		{"codec", query.OpNone, "ignored", "codec:none"},
		{"node", query.OpEqual, "none", `node:"none"`},
		{"PDD", query.OpGreater, " 3s ", "srd:>3s"},
		{"to", query.OpEqual, "  ", ""},
		{"other", query.OpEqual, "1", ""},
	} {
		if got := query.Compose(x.field, x.op, x.value); got != x.want {
			t.Errorf("%s %s %q: %s, want %s", x.field, x.op, x.value, got, x.want)
		}
	}
}

// Requirements: 005/FR-012
func TestInside(t *testing.T) {
	for s, want := range map[string][2]string{
		"header:X-Campaign":              {"header:X-Campaign", ""},
		`to:1* header:"X-Campaign=7731"`: {`to:1* header:"X-Campaign=7731"`, ""},
		"John Smith":                     {"", "John Smith"},
		`"John Smith"`:                   {"", "John Smith"},
		"to:*0142 alice code:486":        {"to:*0142 code:486", "alice"},
		"alice OR code:486":              {"", "alice OR code:486"},
		"-alice":                         {"", "-alice"},
		"alice header:X-Campaign":        {"header:X-Campaign", "alice"},
		"code:486":                       {},
		"too:1":                          {},
		"method:OPTIONS":                 {},
		"to:":                            {},
		"":                               {},
		strings.Repeat("a ", 3000):       {},
	} {
		q, text, ok := query.Inside(s)
		if ok != (want != [2]string{}) || q != want[0] || text != want[1] {
			t.Errorf("%.40q: %q, %q, %v", s, q, text, ok)
		}
	}
}
