// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	id1 = "ab30317f1a784dc48ff824d0d3715d86"
	id2 = "47755a9de7794ba387653f2099600ef2"
)

// Requirements: 007/FR-002, 007/FR-012
func TestHeaderValues(t *testing.T) {
	long := strings.Repeat("v", MaxValue)
	for _, c := range []struct {
		name string
		a, b []string
		want bool
	}{
		{"equal", []string{"X-CID: abc"}, []string{"X-CID: abc"}, true},
		{"spaces around it", []string{"X-CID:  abc\t"}, []string{"x-cid:abc"}, true},
		{"another case", []string{"X-CID: abc"}, []string{"X-CID: Abc"}, false},
		{"another value", []string{"X-CID: abc"}, []string{"X-CID: abcd"}, false},
		{"empty", []string{"X-CID: "}, []string{"X-CID:"}, false},
		{"none", nil, nil, false},
		{"another header", []string{"X-CID: abc"}, []string{"X-Other: abc"}, false},
		{"the longest", []string{"X-CID: " + long}, []string{"X-CID: " + long}, true},
		{"too long", []string{"X-CID: " + long + "v"}, []string{"X-CID: " + long + "v"}, false},
		{"one of several", []string{"X-CID: 1", "X-CID: 2"}, []string{"X-CID: 2"}, true},
		{"identifiers the other way round", []string{"Session-ID: " + id1 + ";remote=" + id2}, []string{"Session-ID: " + id2 + ";remote=" + id1}, true},
		{"one identifier", []string{"Session-ID: " + id1 + ";remote=" + strings.Repeat("0", 32)}, []string{"Session-ID: " + strings.ToUpper(id1) + " ; Remote = " + id2 + ";x=1"}, true},
		{"only nil ones", []string{"Session-ID: " + strings.Repeat("0", 32)}, []string{"Session-ID: " + strings.Repeat("0", 32)}, false},
		{"not an identifier", []string{"Session-ID: 1"}, []string{"Session-ID: 1"}, false},
		{"the header says which one", []string{"Session-ID: " + id1}, []string{"X-CID: " + id1}, false},
	} {
		r := newRig(t)
		r.tell(call(1, 0, c.a...))
		r.tell(call(2, 0.2, c.b...))
		if got := len(r.joined(1)) == 1; got != c.want {
			t.Errorf("%s: linked %v", c.name, got)
		}
	}
}

// A server can put the Call-ID of the call that it received in the call that it
// makes, and nothing in the first one.
//
// Requirements: 007/FR-002, 007/FR-012, 007/FR-014
func TestHeaderWithTheCallID(t *testing.T) {
	r := newRig(t)
	a := call(1, 0)
	r.tell(a)
	r.tell(call(2, 1, "X-CID: call-1"))
	r.want("linked", r.joined(1), "1-2 header")
	links, _ := r.Links([]Ref{{ID: leg(2)}})
	if e := links[0].Evidence[0]; e.Name != "X-CID" || e.Value != "call-1" || e.CallID != "call-1" || !slices.Equal(e.Messages, []uint32{1, 1}) {
		t.Errorf("%+v", e)
	}
	// A second carrier, long after the first one failed: the call goes on, so
	// the value does not come back.
	r.finish(call(2, 1, "X-CID: call-1"), 3)
	r.tell(call(3, 30, "X-CID: call-1"))
	r.want("a second carrier", r.joined(1), "1-2 header", "1-3 header")
	if n := len(r.SetAside()); n != 0 {
		t.Errorf("%d values set aside", n)
	}

	r = newRig(t)
	r.tell(call(2, 1, "X-CID: call-1"))
	r.tell(call(1, 0))
	r.want("the summary of the first one arrives late", r.joined(1), "1-2 header")

	r = newRig(t)
	r.tell(call(1, 0, "X-CID: call-1"))
	r.tell(call(2, 1, "X-CID: call-1"))
	r.want("the first one has it too", r.joined(1), "1-2 header")

	r = newRig(t)
	r.tell(call(1, 0))
	r.tell(call(2, 1, "X-Other: call-1"))
	r.want("another header", r.joined(1))
}

// Every leg goes to the first one, also when it is not in memory any more.
//
// Requirements: 007/FR-002, 007/FR-009
func TestHeaderLinksToTheFirstLeg(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0, "X-CID: q"), call(2, 1, "X-CID: q")
	r.tell(a)
	r.tell(b)
	r.tell(call(3, 2, "X-CID: q"))
	r.want("three legs", r.joined(1, 2, 3), "1-2 header", "1-3 header")
	links, _ := r.Links([]Ref{{ID: leg(3)}})
	if e := links[0].Evidence[0]; e.Name != "X-CID" || e.Value != "q" || !slices.Equal(e.Messages, []uint32{1, 1}) {
		t.Errorf("%+v", e)
	}
	r.finish(a, 5)
	r.clk.Advance(6 * time.Minute)
	r.Tick(r.clk.Now())
	r.news(Found, Row)
	r.tell(call(4, 400, "X-CID: q"))
	r.want("after a queue of six minutes", r.joined(4), "1-4 header")
	r.want("the row of the first leg is stored at once", r.news(Row), "automatic of A, days 100 100")

	// One whose summary arrives late started before.
	r = newRig(t)
	r.tell(call(5, 3, "X-CID: q"))
	r.tell(call(6, 1, "X-CID: q"))
	r.want("order by start", r.joined(5), "6-5 header")
}

// After a challenge the new INVITE can have what the first one did not.
//
// Requirements: 007/FR-002
func TestHeaderOfALaterInvite(t *testing.T) {
	r := newRig(t)
	a := call(1, 0)
	r.tell(a)
	r.tell(call(2, 1, "X-CID: one"))
	a.Invites = []Message{{Seq: 4, Raw: invite("call-1", "X-CID: one")}}
	r.tell(a)
	r.want("linked", r.joined(1), "1-2 header")
	links, _ := r.Links([]Ref{{ID: leg(1)}})
	if e := links[0].Evidence[0]; !slices.Equal(e.Messages, []uint32{4, 1}) {
		t.Errorf("messages %v", e.Messages)
	}
}

// Requirements: 007/FR-012
func TestHeaderOfAnIgnoredTrunk(t *testing.T) {
	r := newRig(t)
	s := Defaults()
	s.Headers[0].IgnoreTrunks = []string{"carrier-a"}
	r.Set(s, time.Minute, 64<<20)
	for i, trunk := range []string{"", "carrier-a", "carrier-b"} {
		l := call(i+1, float64(i), "X-CID: 0")
		l.Trunk = trunk
		r.tell(l)
	}
	r.want("without the one that is ignored", r.joined(1, 2, 3), "1-3 header")
}

func FuzzSessionID(f *testing.F) {
	for _, s := range []string{id1, id1 + ";remote=" + id2, ";;=", "remote=" + id1, id1 + ";REMOTE= " + id1} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, id := range SessionIDs(b) {
			if len(id) != sessionIDLength || strings.Trim(id, "0123456789abcdef") != "" || strings.Trim(id, "0") == "" {
				t.Errorf("%q", id)
			}
		}
	})
}
