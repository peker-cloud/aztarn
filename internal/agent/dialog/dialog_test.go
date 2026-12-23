// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dialog

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/sdp"
	"github.com/peker-cloud/aztarn/internal/sip"
)

var start = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// call drives one dialog through SIP messages with a fake clock.
type call struct {
	t      *testing.T
	tb     *Table
	clk    *clock.Fake
	d      *Dialog
	callID string
	closed []*Dialog
}

func newCall(t *testing.T, tb *Table, clk *clock.Fake, callID string) *call {
	c := &call{t: t, tb: tb, clk: clk, callID: callID}
	m := c.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", "", "")
	d, err := tb.Create(c.now(), m, c.onClose)
	if err != nil {
		t.Fatal(err)
	}
	c.d = d
	return c
}

func (c *call) now() int64        { return c.clk.Now().UnixNano() }
func (c *call) onClose(d *Dialog) { c.closed = append(c.closed, d) }
func (c *call) advance(d time.Duration) {
	c.clk.Advance(d)
	c.tb.Tick(c.now(), c.onClose)
}

// msg builds a parsed message. Requests from the callee swap the tags.
func (c *call) msg(start, cseqMethod, toTag, body string) *sip.Message {
	from, to := "a1", toTag
	if strings.HasPrefix(start, "BYE") && toTag == "callee" {
		from, to = "b2", "a1"
	}
	raw := fmt.Sprintf("%s\r\nCall-ID: %s\r\nFrom: <sip:alice@example.org>;tag=%s\r\nTo: <sip:bob@example.com>%s\r\nCSeq: 1 %s\r\nContent-Length: %d\r\n\r\n%s",
		start, c.callID, from, tagParam(to), cseqMethod, len(body), body)
	var m sip.Message
	if _, err := sip.Parse([]byte(raw), &m, sip.Limits{}, false); err != nil {
		c.t.Fatalf("%q: %v", raw, err)
	}
	return &m
}

func tagParam(t string) string {
	if t == "" {
		return ""
	}
	return ";tag=" + t
}

func (c *call) send(start, cseqMethod, toTag string) bool {
	return c.tb.OnMessage(c.d, c.now(), c.msg(start, cseqMethod, toTag, ""), c.onClose)
}

func newTable(max int) (*Table, *clock.Fake) {
	clk := clock.NewFake(start)
	tb := NewTable(max, DefaultTimeouts)
	tb.Tick(clk.Now().UnixNano(), nil)
	return tb, clk
}

// Requirements: 001/FR-010
func TestStateMachine(t *testing.T) {
	type step struct {
		start, method, toTag string
		after                time.Duration
	}
	cases := []struct {
		name   string
		steps  []step
		state  State
		reason CloseReason
	}{
		{"answered and hung up", []step{
			{"SIP/2.0 180 Ringing", "INVITE", "b2", 0},
			{"SIP/2.0 200 OK", "INVITE", "b2", time.Second},
			{"BYE sip:alice@example.org SIP/2.0", "BYE", "b2", 10 * time.Second},
			{"SIP/2.0 200 OK", "BYE", "b2", 0},
		}, Closed, ReasonBye},
		{"callee hangs up", []step{
			{"SIP/2.0 200 OK", "INVITE", "b2", 0},
			{"BYE sip:alice@example.org SIP/2.0", "BYE", "callee", 0},
			{"SIP/2.0 200 OK", "BYE", "b2", 0},
		}, Closed, ReasonBye},
		{"cancelled", []step{
			{"SIP/2.0 180 Ringing", "INVITE", "b2", 0},
			{"CANCEL sip:bob@example.com SIP/2.0", "CANCEL", "", time.Second},
			{"SIP/2.0 200 OK", "CANCEL", "", 0},
		}, Closed, ReasonCancel},
		{"cancelled, 487 first", []step{
			{"CANCEL sip:bob@example.com SIP/2.0", "CANCEL", "", time.Second},
			{"SIP/2.0 487 Request Terminated", "INVITE", "b2", 0},
		}, Closed, ReasonCancel},
		{"2xx crosses the cancel", []step{
			{"SIP/2.0 180 Ringing", "INVITE", "b2", 0},
			{"CANCEL sip:bob@example.com SIP/2.0", "CANCEL", "", time.Second},
			{"SIP/2.0 200 OK", "INVITE", "b2", 0},
			{"SIP/2.0 200 OK", "CANCEL", "", 0},
			{"SIP/2.0 487 Request Terminated", "INVITE", "b2", 0},
		}, Confirmed, ReasonNone},
		{"busy", []step{{"SIP/2.0 486 Busy Here", "INVITE", "b2", time.Second}}, Closed, ReasonRejected},
		{"bye without answer stays terminating", []step{
			{"SIP/2.0 200 OK", "INVITE", "b2", 0},
			{"BYE sip:alice@example.org SIP/2.0", "BYE", "b2", 0},
		}, Terminating, ReasonNone},
		{"failed re-invite keeps the call", []step{
			{"SIP/2.0 200 OK", "INVITE", "b2", 0},
			{"SIP/2.0 491 Request Pending", "INVITE", "b2", 0},
		}, Confirmed, ReasonNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tb, clk := newTable(10)
			c := newCall(t, tb, clk, "call-"+tc.name)
			for _, s := range tc.steps {
				c.clk.Advance(s.after)
				c.send(s.start, s.method, s.toTag)
			}
			if c.d.State != tc.state || c.d.CloseReason != tc.reason {
				t.Errorf("state %v reason %v", c.d.State, c.d.CloseReason)
			}
			if tc.state == Closed && (len(c.closed) != 1 || tb.Len() != 0 || tb.Lingering() != 1 || tb.Lookup([]byte(c.callID)) != c.d) {
				t.Errorf("closed %d len %d lingering %d", len(c.closed), tb.Len(), tb.Lingering())
			}
		})
	}
}

// Requirements: 001/FR-010
func TestTimeouts(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(c *call)
		wait   time.Duration
		before time.Duration // still open this long before wait
		reason CloseReason
	}{
		{"unanswered", func(c *call) { c.send("SIP/2.0 180 Ringing", "INVITE", "b2") }, 3 * time.Minute, 2 * time.Second, ReasonTimeoutUnanswered},
		{"no media", func(c *call) { c.send("SIP/2.0 200 OK", "INVITE", "b2") }, 5 * time.Minute, 2 * time.Second, ReasonTimeoutNoMedia},
		{"session timer", func(c *call) {
			m := c.msg("SIP/2.0 200 OK", "INVITE", "b2", "")
			m.SessionExpires = 90
			c.tb.OnMessage(c.d, c.now(), m, c.onClose)
		}, 90*time.Second + 32*time.Second, 2 * time.Second, ReasonTimeoutSessionTimer},
		{"bye without response", func(c *call) {
			c.send("SIP/2.0 200 OK", "INVITE", "b2")
			c.send("BYE sip:alice@example.org SIP/2.0", "BYE", "b2")
		}, 32 * time.Second, 2 * time.Second, ReasonBye},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tb, clk := newTable(10)
			c := newCall(t, tb, clk, "t-"+tc.name)
			tc.setup(c)
			for elapsed := time.Duration(0); elapsed < tc.wait-tc.before; elapsed += time.Second {
				c.advance(time.Second)
			}
			if len(c.closed) != 0 {
				t.Fatalf("closed early with %v", c.closed[0].CloseReason)
			}
			for range tc.before + 2*time.Second {
				c.advance(time.Second)
				if len(c.closed) > 0 {
					break
				}
			}
			if len(c.closed) != 1 || c.closed[0].CloseReason != tc.reason {
				t.Fatalf("closed %v", c.closed)
			}
		})
	}

	// Media keeps an answered call open; the maximum duration still ends it.
	tb, clk := newTable(10)
	tb.Timeouts.MaxDuration = 20 * time.Minute
	c := newCall(t, tb, clk, "long")
	c.send("SIP/2.0 200 OK", "INVITE", "b2")
	for range 20 * 60 {
		c.d.MediaSeen(c.now())
		c.advance(time.Second)
		if len(c.closed) > 0 {
			break
		}
	}
	if len(c.closed) != 1 || c.closed[0].CloseReason != ReasonTimeoutMaxDuration || clk.Now().Sub(start) != 20*time.Minute {
		t.Errorf("max duration: %v after %v", c.closed, clk.Now().Sub(start))
	}
}

// Requirements: 001/FR-010
func TestEvictionAndRefusal(t *testing.T) {
	tb, clk := newTable(2)
	a := newCall(t, tb, clk, "a")
	clk.Advance(10 * time.Second)
	b := newCall(t, tb, clk, "b")
	_ = b
	// Neither is idle for 30 s: refused.
	clk.Advance(5 * time.Second)
	m := a.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", "", "")
	m.CallID = []byte("c")
	if _, err := tb.Create(clk.Now().UnixNano(), m, nil); err != ErrFull || tb.Refused != 1 {
		t.Fatalf("err %v refused %d", err, tb.Refused)
	}
	// After 30 s, the oldest idle (a) is evicted.
	clk.Advance(20 * time.Second)
	var evicted []string
	d, err := tb.Create(clk.Now().UnixNano(), m, func(d *Dialog) {
		evicted = append(evicted, string(d.CallID())+" "+d.CloseReason.String())
	})
	if err != nil || len(evicted) != 1 || evicted[0] != "a evicted" {
		t.Fatalf("err %v evicted %v", err, evicted)
	}
	// The slot was reused: the old reference no longer resolves.
	if tb.Get(a.d.Ref) != nil && tb.Get(a.d.Ref) != d {
		t.Error("stale reference resolved")
	}
	if tb.Get(d.Ref) != d || tb.Lookup([]byte("c")) != d || tb.Evicted != 1 {
		t.Error("new dialog not found")
	}
}

// Requirements: 001/FR-009, 001/FR-010
func TestLookupCollisionsTruncationAndForks(t *testing.T) {
	tb, clk := newTable(100)
	long := strings.Repeat("x", 300)
	c := newCall(t, tb, clk, long)
	if !c.d.CallIDTruncated || len(c.d.CallID()) != MaxCallID || tb.Lookup([]byte(long)) != c.d {
		t.Error("long Call-ID")
	}
	for i := range 50 {
		newCall(t, tb, clk, fmt.Sprintf("id-%d@example.com", i))
	}
	for i := range 50 {
		id := fmt.Sprintf("id-%d@example.com", i)
		if d := tb.Lookup([]byte(id)); d == nil || string(d.CallID()) != id {
			t.Fatalf("lookup %s", id)
		}
	}
	f := newCall(t, tb, clk, "forked")
	f.send("SIP/2.0 180 Ringing", "INVITE", "fork1")
	f.send("SIP/2.0 180 Ringing", "INVITE", "fork2")
	f.send("SIP/2.0 200 OK", "INVITE", "fork1")
	if string(f.d.ToTag()) != "fork1" || f.d.OtherToTags != 1 || f.d.State != Confirmed {
		t.Errorf("forks: %s %d %v", f.d.ToTag(), f.d.OtherToTags, f.d.State)
	}
	var closed int
	tb.CloseAll(clk.Now().UnixNano(), ReasonShutdown, func(d *Dialog) {
		if d.CloseReason == ReasonShutdown {
			closed++
		}
	})
	if closed != 52 || tb.Len() != 0 {
		t.Errorf("shutdown closed %d, %d left", closed, tb.Len())
	}
	if n := testing.AllocsPerRun(100, func() { tb.Lookup([]byte("id-7@example.com")) }); n != 0 {
		t.Errorf("lookup allocates %v", n)
	}
}

func sdpBody(addr string, port int, dir string, extra ...string) string {
	fam := "IP4"
	if strings.Contains(addr, ":") {
		fam = "IP6"
	}
	s := fmt.Sprintf("v=0\r\no=- 1 1 IN %s %s\r\ns=-\r\nc=IN %s %s\r\nt=0 0\r\nm=audio %d RTP/AVP 0 101\r\na=rtpmap:101 telephone-event/8000\r\na=%s\r\n", fam, addr, fam, addr, port, dir)
	for _, e := range extra {
		s += e + "\r\n"
	}
	return s
}

// fromCallee marks a request as sent by the callee, or a response as the
// answer to a request the callee sent: the tags are swapped.
func fromCallee(m *sip.Message) *sip.Message {
	m.FromTag, m.ToTag = []byte("b2"), []byte("a1")
	return m
}

func (c *call) sdp(start, method, toTag, body string) bool {
	return c.apply(c.msg(start, method, toTag, body))
}

func (c *call) apply(m *sip.Message) bool {
	var s sdp.Session
	if err := sdp.Parse(m.Body, &s); err != nil {
		c.t.Fatal(err)
	}
	c.tb.OnMessage(c.d, c.now(), m, c.onClose)
	return c.d.ApplySDP(c.now(), m, &s)
}

// Requirements: 001/FR-008
func TestExpectedMedia(t *testing.T) {
	tb, clk := newTable(10)
	c := newCall(t, tb, clk, "media")
	// The INVITE carries the offer.
	if !c.sdp("INVITE sip:bob@example.com SIP/2.0", "INVITE", "", sdpBody("192.0.2.10", 10000, "sendrecv", "a=rtcp-mux")) {
		t.Error("offer changed nothing")
	}
	c.sdp("SIP/2.0 200 OK", "INVITE", "b2", sdpBody("198.51.100.20", 20000, "sendrecv", "a=rtcp-mux"))
	em := c.d.Media[0]
	if em.Offer != netip.MustParseAddrPort("192.0.2.10:10000") || em.Answer != netip.MustParseAddrPort("198.51.100.20:20000") ||
		!em.RTCPMux() || em.AnswerRTCP != netip.MustParseAddrPort("198.51.100.20:20001") || em.Origin != OriginAnswer {
		t.Errorf("after answer %+v", em)
	}
	if em.ClockRate(101) != 8000 || em.ClockRate(0) != 8000 || len(em.PayloadTypes) != 2 {
		t.Errorf("payload types %+v", em.PayloadTypes)
	}
	// The callee puts the call on hold with a re-INVITE: same endpoint, new direction.
	clk.Advance(time.Minute)
	if c.apply(fromCallee(c.msg("INVITE sip:alice@example.org SIP/2.0", "INVITE", "b2", sdpBody("198.51.100.20", 20000, "sendonly")))) {
		t.Error("hold changed the endpoint")
	}
	em = c.d.Media[0]
	if em.AnswerDir != sdp.SendOnly || em.Origin != OriginReinvite || len(em.DirHistory) != 3 {
		t.Errorf("hold %+v", em)
	}
	// Resume from a new port, then close the section.
	c.apply(fromCallee(c.msg("SIP/2.0 200 OK", "INVITE", "b2", sdpBody("192.0.2.10", 10000, "recvonly"))))
	if c.d.Media[0].OfferDir != sdp.RecvOnly || len(c.d.Media[0].DirHistory) != 4 {
		t.Errorf("hold answer %+v", c.d.Media[0])
	}
	if !c.apply(fromCallee(c.msg("UPDATE sip:alice@example.org SIP/2.0", "UPDATE", "b2", sdpBody("198.51.100.20", 20002, "sendrecv")))) ||
		c.d.Media[0].Answer.Port() != 20002 || c.d.Media[0].Origin != OriginUpdate {
		t.Errorf("update %+v", c.d.Media[0])
	}
	c.apply(fromCallee(c.msg("SIP/2.0 200 OK", "UPDATE", "b2", sdpBody("192.0.2.10", 0, "sendrecv"))))
	if !c.d.Media[0].Closed || c.d.Media[0].Offer.IsValid() {
		t.Errorf("port 0 did not close the section: %+v", c.d.Media[0])
	}
	if len(c.d.Media) != 1 {
		t.Errorf("media duplicated: %d", len(c.d.Media))
	}
}

// Requirements: 001/FR-008
func TestLateOfferAndSecureMedia(t *testing.T) {
	tb, clk := newTable(10)
	c := newCall(t, tb, clk, "late")
	// INVITE without SDP: the 200 carries the offer, the ACK the answer.
	c.sdp("SIP/2.0 200 OK", "INVITE", "b2", sdpBody("2001:db8::20", 20000, "sendrecv", "a=fingerprint:sha-256 AB"))
	ack := c.msg("ACK sip:bob@example.com SIP/2.0", "ACK", "b2", sdpBody("2001:db8::10", 10000, "sendrecv", "a=fingerprint:sha-256 CD"))
	var s sdp.Session
	sdp.Parse(ack.Body, &s)
	c.d.ApplySDP(c.now(), ack, &s)
	em := c.d.Media[0]
	if em.Offer != netip.MustParseAddrPort("[2001:db8::20]:20000") || em.Answer != netip.MustParseAddrPort("[2001:db8::10]:10000") ||
		em.Secure != SecureDTLSSRTP || em.Origin != OriginAnswer {
		t.Errorf("late offer %+v", em)
	}
}
