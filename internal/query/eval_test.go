// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"math"
	"net/netip"
	"testing"
	"time"
)

// The table of research R-02.
//
// Requirements: 004/FR-016
func TestThreeValues(t *testing.T) {
	leaf := map[Truth]string{True: "code:486", False: "code:200", Unknown: "duration:1s"}
	v := &Values{Code: new(486)}
	eval := func(s string) Truth {
		q, err := Parse(s, Calls)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		return q.Root.Eval(v)
	}
	for a, sa := range leaf {
		if eval(sa) != a {
			t.Fatalf("%s is %d", sa, eval(sa))
		}
		not := map[Truth]Truth{True: False, False: True, Unknown: Unknown}[a]
		if got := eval("-" + sa); got != not {
			t.Errorf("not %d = %d", a, got)
		}
		for b, sb := range leaf {
			and, or := Unknown, Unknown
			switch {
			case a == False || b == False:
				and = False
			case a == True && b == True:
				and = True
			}
			switch {
			case a == True || b == True:
				or = True
			case a == False && b == False:
				or = False
			}
			if got := eval(sa + " " + sb); got != and {
				t.Errorf("%d and %d = %d", a, b, got)
			}
			if got := eval(sa + " OR " + sb); got != or {
				t.Errorf("%d or %d = %d", a, b, got)
			}
		}
	}
}

// Requirements: 004/FR-001, 004/FR-016, 004/FR-018
func TestMatch(t *testing.T) {
	src, dst := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("[2001:db8::20]:5080")
	full := &Values{
		From: NewParty("+54-11-4444.8888"), To: NewParty("Alice"), CallID: new("Abc@example.com"),
		Src: &src, Dst: &dst, Nodes: []string{"sbc-1", "sbc-2"}, UserAgents: []string{"Phone/1.0", "Gateway É"}, Codecs: []string{"PCMA", "opus"},
		Code: new(486), Duration: new(int64(3000)), SRD: new(int64(0)), Jitter: [2]*int64{new(int64(1500)), nil},
		Loss: [2]*float64{Loss(999, 1), Loss(0, 0)}, ReleasedBy: new("callee"), Q850Cause: new(16), Partial: new(false),
		Ended: new(time.Date(2026, 1, 5, 10, 0, 0, 123_456_789, time.UTC)),
	}
	live := &Values{From: NewParty("1000"), CallID: new("x"), Partial: new(true), State: new("early")}
	soFar := &Values{State: new("confirmed"), Findings: []string{"media.one-way"}, Severity: new(3)}
	tx := &Values{Method: new("OPTIONS"), Nodes: []string{"sbc-1"}}
	empty := &Values{}
	clean := &Values{Analyzed: true, Findings: []string{}}
	found := &Values{TrunkIn: new("carrier-a"), TrunkOut: new("carrier-b"), Destination: new("mobile"), Analyzed: true, Findings: []string{"media.loss", "session.srd"}, Severity: new(3), MOS: new(float64(341) / 100), Media: new("one_way"), FirstNode: new("sbc-1")}
	for _, c := range []struct {
		text string
		v    *Values
		want bool
	}{
		{"", empty, true},
		{"from:541144448888", full, true},
		{"ended:>=2026-01-05T10:00:00.123456Z ended:<=2026-01-05T10:00:00.123456Z", full, true},
		{"ended:2026-01-05T10:00:00.123456Z", full, true},
		{"ended:>2026-01-05T10:00:00.123456Z", full, false},
		{"ended:2026-01-05T07:00:00-03:00..2026-01-05T07:00:01-03:00", full, true},
		{"-ended:<2026-01-05T10:00", full, true},
		{"ended:none", full, false},
		{"ended:none", empty, true},
		{"-ended:<2026-01-05T10:00", empty, false},
		{`from:"54 11 4444-8888"`, full, true},
		{"from:1144448888", full, false},
		{"from:+54*", full, true},
		{"from:*8888", full, true},
		{"from:*444*", full, true},
		{"from:*5411", full, false},
		{"to:alice", full, true},
		{"to:ALI*", full, true},
		{"to:*444*", full, false},
		{"-to:444", full, true}, // it has a value, which is not this number
		{"number:alice", full, true},
		{"-number:alice", full, false},
		{"-number:123", live, true}, // absent only when neither side is known
		{"from.raw:+54-11*", full, true},
		{"to.raw:alice", full, false},
		{"callid:Abc@example.com", full, true},
		{"callid:abc@example.com", full, false},
		{"src:192.0.2.10", full, true},
		{"src:192.0.2.0/28", full, true},
		{"src:2001:db8::/32", full, false},
		{"ip:2001:db8::/32", full, true},
		{"ip:0.0.0.0/0 ip:::/0", full, true},
		{"port:5080", full, true},
		{"-port:5080", full, false},
		{"port:5061..5079", full, false},
		{"node:SBC-2", full, true},
		{"node:sbc", full, false},
		{"ua:phone", full, true},
		{"ua:*1.0", full, true},
		{"ua:É", full, true},
		{"ua:é", full, false}, // only A to Z are folded
		{"-ua:probe", full, true},
		{"-ua:probe", empty, false},
		{"ua:none", empty, true},
		{"-ua:none", empty, false},
		{"-ua:none", full, true},
		{"-(ua:x code:200)", &Values{Code: new(486)}, true},
		{"codec:OPUS", full, true},
		{"duration:3 duration:3000ms duration:>2999.999ms duration:<=3", full, true},
		{"duration:>3s", full, false},
		{"srd:0 -srd:none", full, true},
		{"duration:>1h", &Values{Duration: new(int64(math.MaxInt64))}, true},
		{"jitter:1.5ms", full, true},
		{"loss:0.1", full, true},
		{"-loss:>1", full, true}, // the other direction was not measured
		{"loss:none", empty, true},
		{"release:callee release:16", full, true},
		{"release:caller", full, false},
		{"release:none", empty, true},
		{"release:none", full, false},
		{"-release:17", &Values{ReleasedBy: new("caller")}, false},
		{"partial:no", full, true},
		{"partial:none", full, false},
		{"mos:none -trunk:none", full, false},
		{"mos:none media:none", full, true},
		{"finding:none", full, false}, // nobody looked
		{"-finding:none", full, false},
		{"severity:none", full, false},
		{"finding:none severity:none", clean, true},
		{"-finding:media.loss", clean, false},
		{"finding:media.loss finding:session.* -finding:media.mos", found, true},
		{"severity:info severity:warning", found, true},
		{"severity:critical", found, false},
		{"-severity:critical -severity:none", found, true},
		{"mos:3.41 mos:<3.5 media:one_way node.first:SBC-1", found, true},
		{"-node.first:sbc-2 -media:both", found, true},
		{"state:early partial:yes", live, true},
		{"method:options node:sbc-1", tx, true},
		{"trunk:carrier-a trunk:Carrier-B trunk.in:carrier-a trunk.out:carrier-b", found, true},
		{"trunk.in:carrier-b", found, false},
		{"trunk:carrier", found, false},
		{"trunk:carrier* destination:mobile", found, true},
		{"trunk:none destination:none", clean, true},
		{"trunk.in:none", found, false},
		{"state:confirmed finding:media.one-way severity:warning", soFar, true},
		{"state:confirmed finding:media.none", soFar, false},
		{"state:confirmed severity:critical", soFar, false},
		{"state:early finding:media.*", live, false},
		{"state:early -finding:media.one-way", live, false}, // not all the rules were evaluated
	} {
		q, err := Parse(c.text, place(c.text))
		if err != nil {
			t.Fatalf("%s: %v", c.text, err)
		}
		if got := q.Match(c.v); got != c.want {
			t.Errorf("%s = %t", c.text, got)
		}
	}
}

// A live call is tested for every subscriber.
func BenchmarkMatch(b *testing.B) {
	q, _ := Parse(`from:*8888 (ua:"gateway" OR node:sbc-9) code:>=400`, Calls)
	v := &Values{From: NewParty("541144448888"), UserAgents: []string{"Example Phone 1.0", "Example PBX 22"}, Nodes: []string{"sbc-9"}, Code: new(486)}
	b.ReportAllocs()
	for b.Loop() {
		q.Match(v)
	}
}

// Requirements: 006/FR-023
func TestNumbersInBothForms(t *testing.T) {
	form := func(side, digits string) (string, bool) {
		if side == "callee" && len(digits) == 7 {
			return "99" + digits, true
		}
		return digits, false
	}
	before, after := &Values{To: NewParty("5550002")}, &Values{To: NewParty("5550002")}
	after.To.Digits = new("995550002")
	for _, c := range []struct {
		text          string
		before, after bool
		want          string
	}{
		{"to:5550002", true, true, "to:5550002 OR to:995550002"},
		{"number:5550002", true, true, "number:5550002 OR to:995550002"},
		{"number:5550002 OR node:a", true, true, "number:5550002 OR to:995550002 OR node:a"},
		{"-to:5550002", false, false, "-(to:5550002 OR to:995550002)"},
		{"from:5550002", false, false, "from:5550002"},
		{"to:5550*", true, false, "to:5550*"},
		{"to:995550002", false, true, "to:995550002"},
		{"", true, true, ""},
	} {
		q, err := Parse(c.text, Calls)
		if err != nil {
			t.Fatal(err)
		}
		x := q.WithForms(form)
		if x.String() != c.want || x.Match(before) != c.before || x.Match(after) != c.after {
			t.Errorf("%s: %s, %v and %v", c.text, x, x.Match(before), x.Match(after))
		}
		if q.WithForms(nil) != q || q.Exact() != x.Exact() || q.Indexed() != x.Indexed() {
			t.Errorf("%s: another kind of search", c.text)
		}
	}
}
