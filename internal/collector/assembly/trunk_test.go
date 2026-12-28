// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly_test

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/query"
)

const (
	caller = "192.0.2.10:5060"
	server = "203.0.113.1:5060"
	first  = "198.51.100.20:5060"
	second = "198.51.100.40:5060"
)

func defined() *definitions.Set {
	net := func(name, network string, rules ...definitions.NumberRule) definitions.Trunk {
		return definitions.Trunk{Name: name, Matches: []definitions.Match{{Network: network}}, Numbers: rules}
	}
	return definitions.Compile(&definitions.Document{
		Format: definitions.Format,
		Trunks: []definitions.Trunk{
			net("customer", "192.0.2.0/24"),
			net("carrier-1", "198.51.100.20"),
			net("carrier-2", "198.51.100.40", definitions.NumberRule{Side: definitions.SideCallee, Prefix: "0", Remove: 1, Add: "99"}),
		},
		Destinations: []definitions.Destination{{Name: "national", Prefixes: []string{"99"}}},
	})
}

// step gives a message of the call to the shard. The branch is that of the
// hop.
func (f *floor) step(line, method, branch, src, dst string) {
	f.t.Helper()
	to := ""
	if line != "INVITE sip:05550002@example.com SIP/2.0" {
		to = ";tag=b"
	}
	f.n++
	when := f.clk.Now().UnixNano() + int64(f.n)*1e6
	raw := fmt.Sprintf("%s\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK%s\r\nFrom: <sip:5550001@example.com>;tag=a\r\nTo: <sip:05550002@example.com>%s\r\nCall-ID: trunks@example.com\r\nCSeq: 1 %s\r\nContent-Length: 0\r\n\r\n",
		line, branch, to, method)
	it, err := ingest.NewSIP(ingest.SourceAgent, "edge", when, netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst), agentv1.Transport_TRANSPORT_UDP, []byte(raw))
	if err != nil {
		f.t.Fatal(err)
	}
	f.handle(it)
	f.sh.Flush(f.clk.Now())
}

// Requirements: 006/FR-022, 006/FR-023, 006/FR-030, 006/FR-036
func TestTrunksOfACallInProgress(t *testing.T) {
	f := newFloor(t, noon, "")
	f.set = defined()
	row := func() *live.IndexRow {
		t.Helper()
		rows, _ := f.index.Query(nil, access.Everything(), 10)
		if len(rows) != 1 {
			t.Fatalf("%d calls", len(rows))
		}
		return rows[0]
	}
	is := func(when, in, out, callee string) {
		t.Helper()
		if r := row(); r.TrunkIn != in || r.TrunkOut != out || r.CalleeDigits != callee || r.CallerDigits != "5550001" || r.Callee != "05550002" {
			t.Errorf("%s: from %q to %q, called %q, calling %q", when, r.TrunkIn, r.TrunkOut, r.CalleeDigits, r.CallerDigits)
		}
	}
	const invite = "INVITE sip:05550002@example.com SIP/2.0"
	f.step(invite, "INVITE", "1", caller, server)
	is("at the start", "customer", "", "05550002")
	f.step(invite, "INVITE", "2", server, first)
	is("the first carrier", "customer", "carrier-1", "05550002")
	f.step("SIP/2.0 503 Service Unavailable", "INVITE", "2", first, server)
	f.step(invite, "INVITE", "3", server, second)
	is("the second carrier", "customer", "carrier-2", "995550002")
	f.step("SIP/2.0 200 OK", "INVITE", "3", second, server)
	f.step("SIP/2.0 200 OK", "INVITE", "1", server, caller)
	is("answered", "customer", "carrier-2", "995550002")
	for text, want := range map[string]int{"trunk:customer trunk.out:carrier-2": 1, "trunk:carrier-1": 0, "to:995550002": 1, "to:05550002": 0} {
		q, err := query.Parse(text, query.Live)
		if err != nil {
			t.Fatal(err)
		}
		if rows, _ := f.index.Query(q, access.Everything(), 10); len(rows) != want {
			t.Errorf("%s finds %d", text, len(rows))
		}
	}

	// Other definitions apply from the next change on.
	f.set = definitions.Compile(&definitions.Document{Format: definitions.Format})
	f.step("SIP/2.0 200 OK", "INVITE", "4", second, server)
	is("without trunks", "", "", "05550002")
	f.set = defined()
	f.sh.CloseAll("timeout", f.clk.Now())
	r := f.stored["trunks@example.com"]
	if r == nil || *r.Trunk != "customer" || *r.TrunkOut != "carrier-2" || *r.Destination != "national" || *r.CalleeDigits != "995550002" || *r.CalleeRev != "200055599" || *r.Callee != "05550002" {
		t.Errorf("stored %+v", r)
	}
}

// Requirements: 006/FR-009
func TestRulesByTrunkInProgress(t *testing.T) {
	f := newFloor(t, noon, "")
	d := defined().Document().Clone()
	off := false
	d.Overrides = []definitions.Override{{Scope: definitions.Scope{Trunk: "customer"}, Rules: map[string]definitions.RuleChange{"media.one-way": {Enabled: &off}}}}
	f.set = definitions.Compile(d)
	f.answered()
	there, back := media{from: 1, to: 1e6}, media{back: true, from: 1, to: 1e6, pause: [2]float64{10, 1e5}}
	f.media(40, there, back)
	if got := f.now(); len(got) != 0 {
		t.Errorf("the rule is off for the trunk: %+v", got)
	}
	d = d.Clone()
	d.Overrides = nil
	f.set = definitions.Compile(d)
	f.media(80, there, back)
	one(t, f.now(), "media.one-way", writeq.FromCallee)
}
