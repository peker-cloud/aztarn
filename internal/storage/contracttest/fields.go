// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// sevenCalls are the calls a to g. Every field has known and absent values
// among them; e has nothing that a call can lack.
func (s *suite) sevenCalls() []*writeq.CallRecord {
	type call struct {
		id, from, to, src, dst string
		nodes, uas, codecs     []string
		code                   int
		duration, srd          int64 // -1 is absent, as is a code of 0
		by                     string
		cause                  int
		fwd, rev               *writeq.RTPTotals
		partial                bool
		mos                    int      // 0 is absent
		media, first           string   // of the media and the node that counts it
		found                  []string // nil: not analyzed
		severity               int      // 0: no finding, or all are suppressed
		in, out, group         string   // trunks and destination group
		tenant, tenantOut      string
	}
	jitter := func(packets, lost uint64, us int64) *writeq.RTPTotals {
		return &writeq.RTPTotals{Packets: packets, Lost: lost, JitterUS: &us}
	}
	calls := []call{
		{
			id: "a-1@example.com", from: "+1-555-0001", to: "5550002", src: "192.0.2.10:5060", dst: "198.51.100.20:5060", nodes: []string{"edge-a"},
			uas: []string{"Phone/1.0"}, codecs: []string{"PCMA"}, code: 200, duration: 60_000, srd: 1500, by: "caller", cause: 16, fwd: jitter(1000, 0, 1000),
			mos: 410, media: "both", first: "edge-a", found: []string{}, in: "carrier-a", out: "carrier-b", group: "mobile", tenant: "a", tenantOut: "customer-b",
		},
		{
			id: "b-1@example.com", from: "5551234", to: "15551234", src: "192.0.2.77:5080", dst: "203.0.113.7:5060", nodes: []string{"edge-a", "edge-b"},
			uas: []string{"Phone/2.0", "Example PBX"}, code: 486, duration: -1, srd: 250, by: "callee", cause: 17,
			first: "edge-b", found: []string{}, in: "carrier-b", tenant: "customer-b",
		},
		{
			id: "C-1@example.net", from: "alice", to: "5550002", src: "198.51.100.20:5060", dst: "192.0.2.10:5061", nodes: []string{"edge-b"},
			uas: []string{"Example PBX"}, code: 503, duration: -1, srd: -1, by: "network", cause: 34, out: "carrier-b",
		},
		{
			id: "d-2@example.com", from: "Alice", to: "bob", src: "[2001:db8::20]:5060", dst: "[2001:db8:1::1]:5060", nodes: []string{"core"},
			uas: []string{"phone"}, codecs: []string{"PCMU", "opus"}, code: 200, duration: 2500, srd: 0, by: "callee",
			fwd: &writeq.RTPTotals{Packets: 995, Lost: 5}, rev: jitter(990, 10, 20_000),
			mos: 300, media: "both", first: "core", found: []string{"media.loss", "media.mos"}, severity: 3, in: "carrier-a", out: "carrier-a", group: "national", tenant: "a",
		},
		{id: "e@example.org", duration: -1, srd: -1, partial: true},
		{id: "f-2@example.net", to: "5550002", dst: "192.0.2.200:5060", nodes: []string{"edge-a"}, code: 500, duration: -1, srd: -1, cause: 16, partial: true, first: "edge-a", found: []string{"session.srd"}},
		{
			id: "g-1@example.com", from: "(1) 555.0001", to: "15551234", src: "203.0.113.7:65535", dst: "192.0.2.10:5060", nodes: []string{"edge-b", "core"},
			uas: []string{`Phone "x" (y)`}, codecs: []string{"pcma"}, code: 487, duration: 0, srd: 4000, by: "caller", fwd: jitter(0, 0, 1250), rev: &writeq.RTPTotals{Packets: 1, Lost: 2},
			mos: 441, media: "one_way", first: "edge-b", found: []string{"media.one-way"}, severity: 2,
		},
	}
	set := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	count := func(v int64) *int64 {
		if v < 0 {
			return nil
		}
		return &v
	}
	number := func(v int) *int {
		if v == 0 {
			return nil
		}
		return &v
	}
	addr := func(v string) *netip.AddrPort {
		if v == "" {
			return nil
		}
		return ptr(netip.MustParseAddrPort(v))
	}
	var out []*writeq.CallRecord
	for i, c := range calls {
		r := s.call(i, day1, day1.Time().Add(time.Duration(len(calls)-i)*time.Hour))
		r.CallID, r.Nodes, r.UserAgents, r.Codecs, r.Partial = c.id, c.nodes, c.uas, c.codecs, c.partial
		r.Caller, r.CallerDigits, r.CallerRev = party(c.from)
		r.Callee, r.CalleeDigits, r.CalleeRev = party(c.to)
		r.Src, r.Dst, r.FinalStatus, r.Q850Cause, r.ReleasedBy = addr(c.src), addr(c.dst), number(c.code), number(c.cause), set(c.by)
		r.DurationMS, r.SetupMS, r.RTPFwd, r.RTPRev = count(c.duration), count(c.srd), c.fwd, c.rev
		r.MOSx100, r.MediaClass, r.CountNode, r.FindingRules, r.FindingSeverity = number(c.mos), set(c.media), set(c.first), c.found, (*writeq.Severity)(number(c.severity))
		r.Trunk, r.TrunkOut, r.Destination = set(c.in), set(c.out), set(c.group)
		r.Tenant, r.TenantOut = set(c.tenant), set(c.tenantOut)
		if c.found != nil {
			r.AnalysisRef = ptr("conservative@0")
		}
		out = append(out, r)
	}
	return out
}

// party is a user part with its digits, forward and reversed, as the
// collector stores them.
func party(user string) (text, digits, rev *string) {
	if user == "" {
		return nil, nil, nil
	}
	d, ok := query.Digits(user)
	if !ok {
		return &user, nil, nil
	}
	var b strings.Builder
	for i := range d {
		b.WriteByte(d[len(d)-1-i])
	}
	return &user, &d, ptr(b.String())
}

// expectations are the calls that each query finds, worked out by hand from
// the reference page: they check the reference of the tests too.
const expectations = `
from:15550001 = a g
from:"+1 (555) 0001" = a g
from:555* = b
from:*0001 = a g
from:*55* = a b g
from:alice = c d
from:AL* = c d
from:*ice = c d
from:*LIC* = c d
from:none = e f
-from:15550001 = b c d
-from:none = a b c d g
to:5550002 = a c f
to:555* = a c f
to:*1234 = b g
to:*555* = a b c f g
to:none = e
-to:*1234 = a c d f
number:5551234 = b
number:555* = a b c f
number:*1234 = b g
number:*00* = a c f g
number:none = e
-number:5550002 = b d g
from.raw:+1-555-0001 = a
from.raw:15550001 =
from.raw:Al* = d
from.raw:*ice = c d
from.raw:*555* = a b g
from.raw:none = e f
to.raw:bob = d
to.raw:B* =
to.raw:*2 = a c f
to.raw:*55* = a b c f g
to.raw:none = e
callid:a-1@example.com = a
callid:A-1@example.com =
callid:C-* = c
callid:*@example.net = c f
callid:*-1@* = a b c g
callid:none =
-callid:none = a b c d e f g
src:192.0.2.10 = a
src:192.0.2.0/24 = a b
src:192.0.2.64/26 = b
src:192.0.0.0/5 = a b c
src:2001:db8::/32 = d
src:none = e f
-src:192.0.2.0/24 = c d g
dst:192.0.2.10 = c g
dst:192.0.2.0/25 = c g
dst:192.0.2.0/24 = c f g
dst:2001:db8:1::/48 = d
dst:none = e
ip:192.0.2.10 = a c g
ip:198.51.100.0/24 = a c
ip:2001:db8::/32 = d
ip:none = e
-ip:192.0.2.0/24 = d
port:5061 = c
port:>5080 = g
port:>=5080 = b g
port:<5061 = a b c d f g
port:<=5059 =
port:5061..5080 = b c
port:none = e
-port:5060 =
-port:>5060 = a d f
node:edge-a = a b f
node:EDGE* = a b c f g
node:*b = b c g
node:*or* = d g
node:none = e
-node:edge-a = c d g
code:486 = b
code:>486 = c f g
code:>=500 = c f
code:<486 = a d
code:<=486 = a b d
code:486..500 = b f g
code:none = e
-code:200 = b c f g
ua:phone = a b d g
ua:"example pbx" = b c
ua:"\"x\" (Y)" = g
ua:Phone/* = a b
ua:*pbx = b c
ua:none = e f
-ua:phone = c
codec:pcma = a g
codec:PCM* = a d g
codec:*US = d
codec:*c* = a d g
codec:none = b c e f
-codec:pcma = d
duration:1m = a
duration:0 = g
duration:2500.5ms =
duration:>2500ms = a
duration:>=2.5s = a d
duration:<2500ms = g
duration:<=2500ms = d g
duration:0..3s = d g
duration:none = b c e f
-duration:>3s = d g
srd:1.5s = a
srd:>1.5s = g
srd:>=1500ms = a g
srd:<250ms = d
srd:<=250ms = b d
pdd:1ms..2s = a b
srd:none = c e f
release:caller = a g
release:callee = b d
release:network = c
release:16 = a f
release:none = e
-release:16 = b c
-release:caller = b c d
loss:0 = a
loss:0.5 = d
loss:>0.5 = d g
loss:>=1 = d g
loss:<0.5 = a
loss:<=0.5 = a d
loss:0.6..50 = d
loss:none = b c e f
-loss:>0.5 = a
jitter:1.25ms = g
jitter:>1.25ms = d
jitter:>=1.25ms = d g
jitter:<1.25ms = a
jitter:<=1.25ms = a g
jitter:1ms..2ms = a g
jitter:none = b c e f
-jitter:>10ms = a g
partial:yes = e f
partial:no = a b c d g
partial:none =
-partial:yes = a b c d g
trunk:carrier-a = a d
trunk:Carrier-B = a b c
trunk:carrier* = a b c d
trunk:*b = a b c
trunk:*rrier* = a b c d
trunk:a =
trunk:none = e f g
-trunk:carrier-a = b c
trunk.in:carrier-a = a d
trunk.in:carrier* = a b d
trunk.in:*b = b
trunk.in:*ier-a* = a d
trunk.in:none = c e f g
trunk.out:carrier-a = d
trunk.out:carrier* = a c d
trunk.out:*b = a c
trunk.out:*ier-a* = d
trunk.out:none = b e f g
destination:mobile = a
destination:nat* = d
destination:*al = d
destination:*o* = a d
destination:none = b c e f g
-destination:mobile = d
mos:3 = d
mos:>3 = a g
mos:>=3 = a d g
mos:<3 =
mos:<=3 = d
mos:4.05..4.1 = a
mos:none = b c e f
ended:>@dayT05:00:00Z = a b
ended:>=@dayT05:00:00Z = a b c
ended:<@dayT02:00:00Z = g
ended:<=@dayT02:00:00Z = f g
ended:@dayT07:00:00Z = a
ended:@dayT06:00:00.000001Z =
ended:@dayT02:00:00Z..@dayT04:00:00Z = d e f
-ended:>@dayT05:00:00Z = c d e f g
ended:none =
-mos:>4 = d
media:both = a d
media:one_way = g
media:none = b c e f
-media:both = g
finding:media.loss = d
finding:media.* = d g
finding:*srd = f
finding:*MO* = d
finding:none = a b
-finding:none = d f g
-finding:media.loss = f g
severity:info = d g
severity:warning = d
severity:critical =
severity:none = a b f
-severity:none = d g
-severity:warning = g
node.first:edge-a = a f
node.first:EDGE* = a b f g
node.first:*b = b g
node.first:*dg* = a b f g
node.first:none = c e
-node.first:edge-a = b d g
group:@a = a c g
group:@c code:>=487 = c g
-group:@g partial:no = b d
group:@b = b
group:@none =
group:@none OR group:@d = d
tenant:a = a d
tenant:customer* = a b
tenant:*-B = a b
tenant:*ustom* = a b
tenant:c =
tenant:none = c e f g
-tenant:none = a b d
-tenant:a = b
to:*0002 code:>=500 = c f
from:1555* code:>=400 = g
node:edge-b code:>=487 duration:<3s -ua:"pbx" = g
(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:network = c
srd:>1s -codec:PCMU = a g
number:none partial:yes = e
code:200 OR from:none = a d e f
code:200 from:al* OR number:*1234 = b d g
-code:none -(node:core) = a b c f
-(ua:phone code:200) = b c f g
-(ua:phone OR codec:pcma) =
-(-(code:486 OR duration:>10s) partial:no) = a b e f
from:*0001 ip:203.0.113.7 = g
`

// The backend, the evaluator and the reference give what was worked out by
// hand, for every field with every operator that it has.
func searchExpected(t *testing.T, s *suite) {
	recs := s.sevenCalls()
	names := map[writeq.UUID]string{}
	for i, r := range recs {
		names[r.UUID] = string(rune('a' + i))
		s.write(r)
	}
	whole := []string{recs[0].UUID.String(), recs[2].UUID.String(), recs[6].UUID.String()}
	s.legs = map[string][]string{whole[0]: whole, whole[1]: whole, whole[2]: whole, "00000000-0000-4000-8000-000000000001": {}}
	type use struct {
		field string
		op    query.Operator
	}
	used := map[use]bool{}
	for line := range strings.Lines(strings.TrimSpace(expectations)) {
		i := strings.LastIndex(line, "=")
		text, want := strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
		text = strings.ReplaceAll(text, "@day", day1.String())
		for u, name := range names {
			text = strings.ReplaceAll(text, "@"+name+" ", u.String()+" ")
			if rest, ok := strings.CutSuffix(text, "@"+name); ok {
				text = rest + u.String()
			}
		}
		q := s.step(strings.ReplaceAll(text, "@none", "00000000-0000-4000-8000-000000000001"))
		q.Query.Conditions(func(c *query.Condition) { used[use{c.Field.Name, c.Op}] = true })
		join := func(l []storage.CallRow) string { // newest first is a first
			var out []string
			for _, r := range l {
				out = append(out, names[r.UUID])
			}
			return strings.Join(out, " ")
		}
		if got := join(s.search(q).Rows); got != want {
			t.Errorf("%s: the storage finds %q, want %q", text, got, want)
		}
		var ref, eval []storage.CallRow
		found, _ := Expected(recs, q)
		for _, r := range found {
			ref = append(ref, *r)
		}
		for _, r := range recs {
			if q.Query.Match(storage.QueryValues(r)) {
				eval = append(eval, *r)
			}
		}
		if got := join(ref); got != want {
			t.Errorf("%s: the reference finds %q, want %q", text, got, want)
		}
		if got := join(eval); got != want {
			t.Errorf("%s: the evaluator finds %q, want %q", text, got, want)
		}
	}
	for _, f := range query.Fields() {
		for _, op := range f.Operators {
			if f.In(query.Calls) && !used[use{f.Name, op}] {
				t.Errorf("no expectation for %s with %s", f.Name, op)
			}
		}
	}
}
