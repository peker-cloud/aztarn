// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var proxy = netip.MustParseAddrPort("203.0.113.10:5060")

// sipMsg builds one message; a request has a method in what, a response a
// status and phrase. The tags are f (caller) and t (callee).
type sipMsg struct {
	what     string // "INVITE" or "180 Ringing"
	cseq     string // "1 INVITE"
	branch   string
	from, to string // name-addr with tag; the caller's From and To when empty
	headers  []string
	sdp      string
}

func (m sipMsg) bytes() []byte {
	var b strings.Builder
	if m.what[0] >= '0' && m.what[0] <= '9' {
		b.WriteString("SIP/2.0 " + m.what + "\r\n")
	} else {
		b.WriteString(m.what + " sip:5550002@example.org SIP/2.0\r\n")
	}
	if m.from == "" {
		m.from = "<sip:+1-555-0001@example.com>;tag=f"
	}
	if m.to == "" {
		m.to = "<sip:5550002@example.org>;tag=t"
	}
	fmt.Fprintf(&b, "Via: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK%s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: s1@example.com\r\nCSeq: %s\r\n", m.branch, m.from, m.to, m.cseq)
	for _, h := range m.headers {
		b.WriteString(h + "\r\n")
	}
	if m.sdp != "" {
		b.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(m.sdp), m.sdp)
	return []byte(b.String())
}

const noTag = "<sip:5550002@example.org>"

func body(ip string, port int, formats string, maps ...string) string {
	s := fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 %s\r\ns=-\r\nc=IN IP4 %s\r\nt=0 0\r\nm=audio %d RTP/AVP %s\r\n", ip, ip, port, formats)
	for _, m := range maps {
		s += "a=rtpmap:" + m + "\r\n"
	}
	return s
}

func (e *env) sip(ms int64, src, dst netip.AddrPort, m sipMsg) {
	e.t.Helper()
	it, err := ingest.NewSIP(ingest.SourceAgent, "edge-a", t0.Add(time.Duration(ms)*time.Millisecond).UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, m.bytes())
	if err != nil {
		e.t.Fatal(err)
	}
	e.sh.Handle(it)
}

// record closes the calls and returns the only record.
func (e *env) record() *writeq.CallRecord {
	e.t.Helper()
	e.sh.CloseAll(assembly.CloseBye, e.clk.Now())
	recs := e.records()
	if len(recs) != 1 {
		e.t.Fatalf("%d records", len(recs))
	}
	return recs[0].(*writeq.CallRecord)
}

func show[T any](p *T) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

func want[T any](t *testing.T, name string, got *T, want string) {
	t.Helper()
	if show(got) != want {
		t.Errorf("%s = %s, want %s", name, show(got), want)
	}
}

// Requirements: 003/FR-002
func TestSummaryAnsweredCall(t *testing.T) {
	e := newEnv(t, 100)
	offer := body("192.0.2.10", 10000, "8 0 101", "101 telephone-event/8000")
	answer := body("198.51.100.20", 30000, "8 101", "101 telephone-event/8000")
	e.sip(0, alice, proxy, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag, headers: []string{"User-Agent: Phone/1.0"}, sdp: offer})
	e.sip(5, proxy, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "b", to: noTag, headers: []string{"User-Agent: Phone/1.0"}, sdp: offer})
	e.sip(10, proxy, alice, sipMsg{what: "100 Trying", cseq: "1 INVITE", branch: "a", to: noTag})
	e.sip(1200, bob, proxy, sipMsg{what: "183 Session Progress", cseq: "1 INVITE", branch: "b", headers: []string{"User-Agent: Gateway/2"}, sdp: answer})
	e.sip(1210, proxy, alice, sipMsg{what: "183 Session Progress", cseq: "1 INVITE", branch: "a", sdp: answer})
	e.sip(3000, bob, proxy, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "b", sdp: answer})
	e.sip(3010, proxy, alice, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "a", sdp: answer})
	e.sip(3100, alice, bob, sipMsg{what: "ACK", cseq: "1 ACK", branch: "c"})
	e.sip(63000, bob, alice, sipMsg{what: "BYE", cseq: "1 BYE", branch: "d", from: "<sip:5550002@example.org>;tag=t", to: "<sip:+1-555-0001@example.com>;tag=f"})
	e.sip(63500, alice, bob, sipMsg{what: "200 OK", cseq: "1 BYE", branch: "d", from: "<sip:5550002@example.org>;tag=t", to: "<sip:+1-555-0001@example.com>;tag=f"})
	r := e.record()
	want(t, "setup", r.SetupMS, "1200")
	want(t, "duration", r.DurationMS, "60500")
	want(t, "final status", r.FinalStatus, "200")
	want(t, "released by", r.ReleasedBy, "callee")
	want(t, "caller", r.Caller, "+1-555-0001")
	want(t, "caller digits", r.CallerDigits, "15550001")
	want(t, "caller reversed", r.CallerRev, "10005551")
	want(t, "callee digits", r.CalleeDigits, "5550002")
	want(t, "callee reversed", r.CalleeRev, "2000555")
	want(t, "source", r.Src, alice.String())
	want(t, "destination", r.Dst, bob.String())
	if r.AnswerAt == nil || !r.AnswerAt.Equal(t0.Add(3*time.Second)) {
		t.Errorf("answered at %v", r.AnswerAt)
	}
	if !slices.Equal(r.UserAgents, []string{"Phone/1.0", "Gateway/2"}) || !slices.Equal(r.Codecs, []string{"PCMA"}) {
		t.Errorf("user agents %q, codecs %q", r.UserAgents, r.Codecs)
	}
	if r.RTPFwd != nil || r.RTPRev != nil {
		t.Error("RTP totals without media")
	}
	if r.Day.String() != "2026-12-22" {
		t.Errorf("day %s", r.Day)
	}
}

// A value that the messages do not give stays absent.
//
// Requirements: 003/FR-002
func TestSummaryUnknownValues(t *testing.T) {
	e := newEnv(t, 100)
	bye := sipMsg{what: "BYE", cseq: "7 BYE", branch: "z", from: "<sip:alice@example.com>;tag=f"}
	e.sip(0, alice, bob, bye)
	r := e.record()
	if !r.Partial || r.AnswerAt != nil || r.SetupMS != nil || r.DurationMS != nil || r.FinalStatus != nil || r.CallerDigits != nil ||
		r.CallerRev != nil || r.Src != nil || r.Dst != nil || r.UserAgents != nil || r.Codecs != nil || r.RTPFwd != nil || r.RTPRev != nil {
		t.Errorf("a value was invented: %+v", r)
	}
	want(t, "released by", r.ReleasedBy, "caller") // the caller of the row sent it
}

// Requirements: 003/FR-002
func TestSetupTime(t *testing.T) {
	for _, c := range []struct {
		name     string
		statuses []string
		want     string
	}{
		{"180", []string{"100 Trying", "180 Ringing", "200 OK"}, "2000"},
		{"183", []string{"183 Session Progress", "200 OK"}, "1000"},
		{"200 only", []string{"100 Trying", "181 Forwarded", "200 OK"}, "3000"},
		{"none", []string{"100 Trying", "486 Busy Here"}, "nil"},
	} {
		e := newEnv(t, 100)
		e.sip(0, alice, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag})
		for i, s := range c.statuses {
			e.sip(int64(i+1)*1000, bob, alice, sipMsg{what: s, cseq: "1 INVITE", branch: "a"})
		}
		want(t, c.name, e.record().SetupMS, c.want)
	}
}

// After a challenge the setup time runs from the INVITE that was answered.
//
// Requirements: 003/FR-002
func TestSetupTimeAfterChallenge(t *testing.T) {
	e := newEnv(t, 100)
	e.sip(0, alice, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag})
	e.sip(100, bob, alice, sipMsg{what: "407 Proxy Authentication Required", cseq: "1 INVITE", branch: "a", to: noTag + ";tag=x"})
	e.sip(110, alice, bob, sipMsg{what: "ACK", cseq: "1 ACK", branch: "a", to: noTag + ";tag=x"})
	e.sip(200, alice, bob, sipMsg{what: "INVITE", cseq: "2 INVITE", branch: "b", to: noTag})
	e.sip(1200, bob, alice, sipMsg{what: "180 Ringing", cseq: "2 INVITE", branch: "b"})
	e.sip(2200, bob, alice, sipMsg{what: "200 OK", cseq: "2 INVITE", branch: "b"})
	r := e.record()
	want(t, "setup", r.SetupMS, "1000")
	want(t, "final status", r.FinalStatus, "200")
	if r.AnswerAt == nil || !r.AnswerAt.Equal(t0.Add(2200*time.Millisecond)) {
		t.Errorf("answered at %v", r.AnswerAt)
	}
}

// Requirements: 003/FR-002
func TestReleasedBy(t *testing.T) {
	invite := func(e *env) {
		e.sip(0, alice, proxy, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag})
		e.sip(5, proxy, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "b", to: noTag})
	}
	for _, c := range []struct {
		name string
		rest func(e *env)
		want string
	}{
		{"caller hangs up", func(e *env) {
			e.sip(1000, bob, proxy, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "b"})
			e.sip(2000, alice, bob, sipMsg{what: "BYE", cseq: "2 BYE", branch: "c"})
		}, "caller"},
		{"caller cancels", func(e *env) {
			e.sip(1000, alice, proxy, sipMsg{what: "CANCEL", cseq: "1 CANCEL", branch: "a", to: noTag})
			e.sip(1100, proxy, alice, sipMsg{what: "487 Request Terminated", cseq: "1 INVITE", branch: "a"})
		}, "caller"},
		{"callee refuses", func(e *env) {
			e.sip(1000, bob, proxy, sipMsg{what: "486 Busy Here", cseq: "1 INVITE", branch: "b"})
			e.sip(1005, proxy, alice, sipMsg{what: "486 Busy Here", cseq: "1 INVITE", branch: "a"})
		}, "callee"},
		{"the proxy refuses", func(e *env) {
			e.sip(1000, proxy, alice, sipMsg{what: "408 Request Timeout", cseq: "1 INVITE", branch: "a"})
		}, "network"},
		{"answered, no BYE seen", func(e *env) {
			e.sip(1000, bob, proxy, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "b"})
		}, "nil"},
		{"nothing seen", func(*env) {}, "nil"},
	} {
		e := newEnv(t, 100)
		invite(e)
		c.rest(e)
		want(t, c.name, e.record().ReleasedBy, c.want)
	}
}

func (e *env) flow(node string, src, dst netip.AddrPort, dir agentv1.Direction, media uint32, st *agentv1.RtpStats) {
	e.t.Helper()
	ep := func(a netip.AddrPort) *agentv1.Endpoint {
		return &agentv1.Endpoint{Ip: a.Addr().AsSlice(), Port: uint32(a.Port())}
	}
	it, err := ingest.FromFlowSnapshot(node, &agentv1.FlowSnapshot{
		Key: &agentv1.FlowKey{Src: ep(src), Dst: ep(dst)}, CallId: []byte("s1@example.com"), Direction: dir, MediaIndex: media, Stats: st,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.sh.Handle(it)
}

// Requirements: 003/FR-002
func TestRTPTotals(t *testing.T) {
	const fwd, rev = agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER, agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	ms := func(v float64) *float64 { return &v }
	port := func(a netip.AddrPort, p uint16) netip.AddrPort { return netip.AddrPortFrom(a.Addr(), p) }
	a, b, p := port(alice, 10000), port(bob, 30000), port(proxy, 20000)

	call := func(delayedOffer bool) *env {
		e := newEnv(t, 100)
		inv, ok := sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag}, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "a"}
		ack := sipMsg{what: "ACK", cseq: "1 ACK", branch: "b"}
		if delayedOffer {
			ok.sdp, ack.sdp = body("198.51.100.20", 30000, "0 8"), body("192.0.2.10", 10000, "0")
		} else {
			inv.sdp, ok.sdp = body("192.0.2.10", 10000, "0 8"), body("198.51.100.20", 30000, "8")
		}
		e.sip(0, alice, bob, inv)
		e.sip(1000, bob, alice, ok)
		e.sip(1100, alice, bob, ack)
		return e
	}

	t.Run("one node per direction, never the sum", func(t *testing.T) {
		e := call(false)
		e.flow("edge-a", a, b, fwd, 0, &agentv1.RtpStats{Packets: 900, Bytes: 9000, Lost: 100, FirstAtNs: 10, LastAtNs: 90, JitterMs: ms(1.5)})
		e.flow("edge-b", a, b, fwd, 0, &agentv1.RtpStats{Packets: 1000, Bytes: 10000, Lost: 0, FirstAtNs: 10, LastAtNs: 90, JitterMs: ms(2.0625)})
		e.flow("edge-a", b, a, rev, 0, &agentv1.RtpStats{Packets: 500, Bytes: 5000, Lost: 3, FirstAtNs: 10, LastAtNs: 90})
		r := e.record()
		if r.RTPFwd == nil || r.RTPFwd.Packets != 1000 || r.RTPFwd.Bytes != 10000 || r.RTPFwd.Lost != 0 {
			t.Fatalf("forward %+v", r.RTPFwd)
		}
		want(t, "jitter", r.RTPFwd.JitterUS, "2063")
		if r.RTPRev == nil || r.RTPRev.Packets != 500 || r.RTPRev.Lost != 3 || r.RTPRev.JitterUS != nil {
			t.Errorf("reverse %+v", r.RTPRev)
		}
	})
	t.Run("relayed streams once, moved media added", func(t *testing.T) {
		e := call(false)
		e.flow("edge-a", a, p, fwd, 0, &agentv1.RtpStats{Packets: 100, FirstAtNs: 10, LastAtNs: 100, Lost: 1})
		e.flow("edge-a", port(proxy, 20002), b, fwd, 0, &agentv1.RtpStats{Packets: 99, FirstAtNs: 11, LastAtNs: 101, Lost: 2})
		e.flow("edge-a", port(alice, 10002), b, fwd, 0, &agentv1.RtpStats{Packets: 50, FirstAtNs: 200, LastAtNs: 300, Lost: 4})
		e.flow("edge-a", port(alice, 10004), port(bob, 30004), fwd, 1, &agentv1.RtpStats{Packets: 7, FirstAtNs: 10, LastAtNs: 300})
		r := e.record()
		if r.RTPFwd == nil || r.RTPFwd.Packets != 157 || r.RTPFwd.Lost != 5 || r.RTPRev != nil {
			t.Errorf("forward %+v, reverse %+v", r.RTPFwd, r.RTPRev)
		}
	})
	t.Run("the callee makes the offer", func(t *testing.T) {
		e := call(true)
		e.flow("edge-a", b, a, fwd, 0, &agentv1.RtpStats{Packets: 10, FirstAtNs: 1, LastAtNs: 2})
		r := e.record()
		if r.RTPFwd != nil || r.RTPRev == nil || r.RTPRev.Packets != 10 {
			t.Errorf("forward %+v, reverse %+v", r.RTPFwd, r.RTPRev)
		}
		if !slices.Equal(r.Codecs, []string{"PCMU"}) {
			t.Errorf("codecs %q", r.Codecs)
		}
	})
	t.Run("a flow without packets", func(t *testing.T) {
		e := call(false)
		e.flow("edge-a", a, b, fwd, 0, &agentv1.RtpStats{})
		if r := e.record(); r.RTPFwd != nil || r.Flows != 1 {
			t.Errorf("forward %+v", r.RTPFwd)
		}
	})
}

// Requirements: 003/FR-002
func TestCodecsOfEveryExchange(t *testing.T) {
	e := newEnv(t, 100)
	e.sip(0, alice, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag, sdp: body("192.0.2.10", 10000, "96 9 0", "96 opus/48000/2")})
	e.sip(1000, bob, alice, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "a", sdp: body("198.51.100.20", 30000, "96", "96 opus/48000/2")})
	// The callee moves the call to another codec; its offer is not an answer.
	reinvite := sipMsg{what: "INVITE", cseq: "5 INVITE", branch: "e", from: "<sip:5550002@example.org>;tag=t", to: "<sip:5550001@example.com>;tag=f", sdp: body("198.51.100.20", 30000, "18 3")}
	e.sip(5000, bob, alice, reinvite)
	reinvite.what, reinvite.sdp = "200 OK", body("192.0.2.10", 10000, "18 13")
	e.sip(5100, alice, bob, reinvite)
	if r := e.record(); !slices.Equal(r.Codecs, []string{"OPUS", "G729"}) {
		t.Errorf("codecs %q", r.Codecs)
	}
}

// Requirements: 003/FR-002
func TestDigits(t *testing.T) {
	for in, want := range map[string][2]string{
		"+1 (555) 000-1.2":      {"155500012", "210005551"},
		"5550001":               {"5550001", "1000555"},
		"alice":                 {"nil", "nil"},
		"*67":                   {"nil", "nil"},
		"55+5":                  {"nil", "nil"},
		"+":                     {"nil", "nil"},
		"":                      {"nil", "nil"},
		strings.Repeat("5", 65): {"nil", "nil"},
	} {
		form, rev := digits(in, "")
		if show(form) != want[0] || show(rev) != want[1] {
			t.Errorf("%q: %s %s", in, show(form), show(rev))
		}
	}
	if form, rev := digits("5550001", "15550001"); show(form) != "15550001" || show(rev) != "10005551" {
		t.Errorf("in the form of the definitions: %s %s", show(form), show(rev))
	}
}

// Requirements: 003/FR-002
func TestTextLimits(t *testing.T) {
	for _, c := range []struct {
		in    string
		limit int
		want  string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
		{"aéé", 4, "aé"}, // the limit falls inside the second é
		{"a\xffb", 10, "a\uFFFDb"},
		{"a\x00b", 10, "a\uFFFDb"},
		{"\xf0\x9f\x93\x9e", 3, ""},
	} {
		if got := clean(c.in, c.limit); got != c.want || !utf8.ValidString(got) {
			t.Errorf("%q within %d: %q", c.in, c.limit, got)
		}
	}
	e := newEnv(t, 100)
	long := strings.Repeat("é", 700) // 1,400 bytes
	e.sip(0, alice, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag, from: "<sip:" + long + "@example.com>;tag=f", headers: []string{"User-Agent: x" + long}})
	r := e.record()
	if len(*r.Caller) != 256 || len(*r.FromURI) != 1024 || len(r.UserAgents) != 1 || len(r.UserAgents[0]) != 255 || !utf8.ValidString(r.UserAgents[0]) {
		t.Errorf("caller %d, URI %d, user agents %q", len(*r.Caller), len(*r.FromURI), r.UserAgents)
	}
	over := map[string]uint64{strings.Repeat("M", 40): 2, "NOTIFY": 1}
	for i := range 100 {
		over[fmt.Sprintf("X%02d", i)] = 1
	}
	got, sum := bounded(over), uint64(0)
	for _, n := range got {
		sum += n
	}
	if len(got) > maxOverflow+1 || sum != 103 || got["NOTIFY"] != 1 {
		t.Errorf("%d names, %d messages", len(got), sum)
	}
}

// A call and its late additions share the day; redirected calls are
// counted once and keep their times.
//
// Requirements: 003/FR-010, 003/FR-025
func TestDayOfRecords(t *testing.T) {
	e := newEnv(t, 100)
	e.cl.SetDayRule(storage.DayRule{MaxDuration: 24 * time.Hour})
	e.sip(-3*24*3600*1000, alice, bob, sipMsg{what: "INVITE", cseq: "1 INVITE", branch: "a", to: noTag}) // a node three days behind
	r := e.record()
	if r.Day.String() != "2026-12-22" || !r.FirstAt.Equal(t0.Add(-72*time.Hour)) {
		t.Errorf("day %s, start %s", r.Day, r.FirstAt)
	}
	n := func(reason string) uint64 {
		return e.reg.Counter("collector_storage_redirected_total", reason).Value()
	}
	if n(storage.RedirectComplete) != 1 || n(storage.RedirectImplausible) != 0 {
		t.Errorf("redirected: %d complete, %d implausible", n(storage.RedirectComplete), n(storage.RedirectImplausible))
	}
	e.clk.Advance(time.Minute)
	e.sip(0, bob, alice, sipMsg{what: "200 OK", cseq: "1 INVITE", branch: "a"})
	late, ok := e.records()[1].(*writeq.LateAddition)
	if !ok || late.Day != r.Day || late.DetailDictID == 0 {
		t.Errorf("late addition %+v", late)
	}
}
