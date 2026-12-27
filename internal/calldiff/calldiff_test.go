// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldiff_test

import (
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	. "github.com/peker-cloud/aztarn/internal/calldiff"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

func side(messages ...api.Message) Side { return Side{Messages: slices.Values(messages)} }

const a, b = "192.0.2.10:5060", "198.51.100.20:5060"

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// message makes one of a call. raw is what it has after its first line.
func message(seq int, first, cseq, raw string) api.Message {
	m := api.Message{Seq: seq, CSeqMethod: cseq}
	from, to := a, b
	if code, ok := strings.CutPrefix(first, "SIP/2.0 "); ok {
		n := 0
		_, _ = fmt.Sscan(code, &n)
		m.Status, from, to = &n, b, a
	} else {
		method, _, _ := strings.Cut(first, " ")
		m.Method = &method
	}
	o := api.Observation{Node: "node-a", CorrectedAt: t0.Add(time.Duration(seq) * time.Second), Src: &from, Dst: &to}
	if raw != "" {
		text := strings.ReplaceAll(first+"\n"+raw, "\n", "\r\n")
		o.Raw = &text
	}
	m.Observations = []api.Observation{o}
	return m
}

func deref(s *string) string {
	if s == nil {
		return "none"
	}
	return *s
}

func label(m *Message) string {
	switch {
	case m == nil:
		return "-"
	case m.Status != nil:
		return fmt.Sprint(*m.Status)
	}
	return *m.Method
}

// written is a comparison as text: a line for each row, and one for each of
// its differences.
func written(c *Comparison) (out []string) {
	for _, r := range c.Rows {
		out = append(out, fmt.Sprintf("%s %s %s", r.State, label(r.First), label(r.Second)))
		for _, d := range r.Differences {
			mark := ""
			if d.Unique {
				mark = " (unique)"
			}
			out = append(out, fmt.Sprintf("  %s %s: %s | %s%s", d.Part, d.Name, deref(d.First), deref(d.Second), mark))
		}
	}
	return out
}

func expect(t *testing.T, what string, c *Comparison, want ...string) {
	t.Helper()
	if got := written(c); !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Requirements: 005/FR-027
func TestGoldenPairs(t *testing.T) {
	r := webrig.Start(t, "../../testdata/golden")
	_, secret := r.Token("person", nil)
	golden := func(name string) Side {
		t.Helper()
		q, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, r.URL+api.Base+"/calls/"+r.Calls[name][0].String()+"?raw=true", nil)
		q.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var d api.CallDetail
		if err := json.NewDecoder(resp.Body).Decode(&d); err != nil || len(d.Messages) == 0 || d.Messages[0].Observations[0].Text() == "" {
			t.Fatal(name, resp.Status, err)
		}
		return side(d.Messages...)
	}
	busy, answered, codec := golden("busy"), golden("early-media"), golden("codec-change")
	expect(t, "rejected and answered", Compare(busy, answered, false),
		"equal INVITE INVITE", "equal 100 100", "only_first 486 -", "only_second - 183", "only_second - 200", "equal ACK ACK", "only_second - BYE", "only_second - 200",
	)
	offer := []string{
		"different INVITE INVITE", "  sdp : m=audio 10000 RTP/AVP 0 | m=audio 10000 RTP/AVP 0 8", "  sdp : none | a=rtpmap:8 PCMA/8000",
	}
	c := Compare(answered, codec, false)
	if got := written(c); len(got) < 3 || !slices.Equal(got[:3], offer) {
		t.Errorf("the offer: %q", got)
	}
	expect(t, "with itself", Compare(busy, busy, true), "equal INVITE INVITE", "equal 100 100", "equal 486 486", "equal ACK ACK")

	// Everything that was left out is there when it is asked for.
	all := written(Compare(busy, answered, true))
	for _, want := range []string{
		"different INVITE INVITE", "  header Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bKab5d21INVITE | SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bKaf9b51INVITE (unique)",
		"  header From: <sip:alice@example.org>;tag=ab5d2 | <sip:alice@example.org>;tag=af9b5 (unique)", "  header Call-ID: b5d2f1a3@example.com | f9b5c4d6@example.com (unique)",
	} {
		if !slices.Contains(all, want) {
			t.Errorf("no %q in\n%s", want, strings.Join(all, "\n"))
		}
	}
}

const invite = "Via: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK1\nFrom: <sip:1@example.com>;tag=a\nTo: <sip:2@example.com>\nCall-ID: one\nCSeq: 1 INVITE\nMax-Forwards: 70\n\n"

// Requirements: 005/FR-027
func TestAlignment(t *testing.T) {
	again := message(2, "INVITE sip:2@example.com SIP/2.0", "INVITE", invite)
	again.Retransmission = true
	list := func(first int, names ...string) (out []api.Message) {
		for i, n := range names {
			cseq := "INVITE"
			if n == "BYE" {
				cseq = "BYE"
			}
			out = append(out, message(first+i, n, cseq, ""))
		}
		return out
	}
	const ringing, progress, ok = "SIP/2.0 180", "SIP/2.0 183", "SIP/2.0 200"
	expect(t, "sent again on one side", Compare(side(append(list(1, "INVITE"), append([]api.Message{again}, list(3, ringing, ok)...)...)...), side(list(1, "INVITE", ringing, ok)...), false),
		"equal INVITE INVITE", "only_first INVITE -", "equal 180 180", "equal 200 200")
	expect(t, "of two answers of a class, the one with the same status", Compare(side(list(1, "INVITE", "SIP/2.0 100", ringing)...), side(list(1, "INVITE", ringing)...), false),
		"equal INVITE INVITE", "only_first 100 -", "equal 180 180")
	expect(t, "without captured text", Compare(side(list(1, "INVITE", ringing)...), side(list(1, "INVITE", progress)...), false),
		"equal INVITE INVITE", "different 180 183", "  line : 180 (INVITE) | 183 (INVITE)")
	other := message(3, "BYE", "BYE", "")
	other.Observations[0].Src, other.Observations[0].Dst = other.Observations[0].Dst, other.Observations[0].Src
	expect(t, "in the other direction", Compare(side(list(1, "INVITE", ok, "BYE")...), side(append(list(1, "INVITE", ok), other)...), false),
		"equal INVITE INVITE", "equal 200 200", "only_first BYE -", "only_second - BYE")
	expect(t, "without messages", Compare(side(), side(list(1, "INVITE")...), false), "only_second - INVITE")
	expect(t, "without anything", Compare(Side{}, Side{}, false))
	if c := Compare(side(list(5, "INVITE", ok)...), side(list(1, "INVITE")...), false); c.Rows[0].First.After != 0 || c.Rows[1].First.After != time.Second {
		t.Errorf("times %v, %v", c.Rows[0].First.After, c.Rows[1].First.After)
	}
}

// Requirements: 005/FR-027
func TestHeadersAndSDP(t *testing.T) {
	const first = "INVITE sip:2@example.com SIP/2.0"
	compare := func(x, y string, all bool) *Comparison {
		return Compare(side(message(1, first, "INVITE", x)), side(message(1, first, "INVITE", y)), all)
	}
	const same = "Subject: x\nv: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK2;rport\nf: <sip:1@example.com>;tag=b\nCSEQ: 7 INVITE\ni: two\nt:\n <sip:2@example.com>\nMax-Forwards: 70\n\n"
	x := strings.Replace(invite, "z9hG4bK1", "z9hG4bK1;rport", 1)
	expect(t, "another order, compact names and folded lines", compare("Subject: x\n"+x, same, false), "equal INVITE INVITE")
	expect(t, "what is of each call", compare("Subject: x\n"+x, same, true), "different INVITE INVITE",
		"  header Via: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK1;rport | SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK2;rport (unique)",
		"  header From: <sip:1@example.com>;tag=a | <sip:1@example.com>;tag=b (unique)", "  header Call-ID: one | two (unique)", "  header CSeq: 1 INVITE | 7 INVITE (unique)")
	expect(t, "headers", compare("User-Agent: A\nVia: p\nVia: q\nAllow: INVITE\n\n", "Via: q\nUser-Agent: B\nX-New: \n\n", false), "different INVITE INVITE",
		"  header User-Agent: A | B", "  header Via: p | none", "  header Allow: INVITE | none", "  header X-New: none | ")
	expect(t, "a password", compare(`Authorization: Digest username="1", realm="r", nonce="n1", response="r1", cnonce=c1, nc=00000001, algorithm=MD5`+"\n\n",
		`Authorization: Digest username="1", realm="r", nonce="n2", response="r2", cnonce=c2, nc=00000002, algorithm=MD5`+"\n\n", false), "equal INVITE INVITE")

	const sdp = "\nv=0\no=- %d %d IN IP4 192.0.2.10\ns=-\nc=IN IP4 192.0.2.10\nt=0 0\nm=audio %d RTP/AVP %s\n"
	write := func(id, port int, formats, rest string) string { return fmt.Sprintf(sdp, id, id, port, formats) + rest }
	expect(t, "SDP of another session", compare(write(1, 4000, "0", "a=sendrecv\n"), write(2, 4002, "0", "a=sendrecv\n"), false), "equal INVITE INVITE")
	expect(t, "SDP", compare(write(1, 4000, "0 8", "a=rtpmap:0 PCMU/8000\na=rtpmap:8 PCMA/8000\na=sendrecv\n"), write(1, 4000, "0 18", "a=rtpmap:0 PCMU/8000\na=rtpmap:18 G729/8000\na=sendonly\n"), false),
		"different INVITE INVITE", "  sdp : m=audio 4000 RTP/AVP 0 8 | m=audio 4000 RTP/AVP 0 18",
		"  sdp : a=rtpmap:8 PCMA/8000 | none", "  sdp : a=sendrecv | none", "  sdp : none | a=rtpmap:18 G729/8000", "  sdp : none | a=sendonly")
	expect(t, "media that is refused", compare(write(1, 4000, "0", ""), write(1, 0, "0", ""), false),
		"different INVITE INVITE", "  sdp : m=audio 4000 RTP/AVP 0 | m=audio 0 RTP/AVP 0")
	expect(t, "SDP on one side", compare("\nv=0\ns=-\n", "\n", false), "different INVITE INVITE", "  sdp : v=0 | none", "  sdp : s=- | none")
	expect(t, "another body", compare("\nSignal=1\nDuration=160\n", "\nSignal=2\nDuration=160\n", false), "different INVITE INVITE", "  body : Signal=1 | Signal=2")
	for _, bad := range []string{" folded first\n:\n: x\nno colon\n", "\x00\xff\n\n\n", "\n"} { // nothing that was captured stops it
		compare(bad, invite, true)
		compare(invite, bad, true)
	}
}

// Requirements: 005/FR-027
func TestSummary(t *testing.T) {
	facts := func(kv ...string) (out []Value) {
		for i := 0; i < len(kv); i += 2 {
			v := Value{Name: kv[i]}
			if kv[i+1] != "" {
				v.Text = &kv[i+1]
			}
			out = append(out, v)
		}
		return out
	}
	x := Side{UUID: "one", Summary: facts("call_id", "a", "codecs", "PCMU", "srd", "", "duration", "", "state", "Ended")}
	y := Side{UUID: "two", Summary: facts("call_id", "b", "codecs", "PCMA", "srd", "", "duration", "3 s", "state", "Ended")}
	for all, want := range map[bool][]string{
		false: {"codecs PCMU PCMA true", "srd none none false", "duration none 3 s true", "state Ended Ended false"},
		true:  {"call_id a b true", "codecs PCMU PCMA true", "srd none none false", "duration none 3 s true", "state Ended Ended false"},
	} {
		c := Compare(x, y, all)
		var got []string
		for _, f := range c.Summary {
			got = append(got, fmt.Sprintf("%s %s %s %t", f.Name, deref(f.First), deref(f.Second), f.Different))
		}
		if !slices.Equal(got, want) || c.First != "one" || c.Second != "two" {
			t.Errorf("%t: %q, want %q", all, got, want)
		}
	}
}

// Requirements: 005/FR-027
func TestFiveHundredMessages(t *testing.T) {
	made := 0
	long := func(n int, subject string) iter.Seq[api.Message] {
		return func(yield func(api.Message) bool) {
			for i := range n {
				made++
				if !yield(message(i, "INVITE sip:2@example.com SIP/2.0", "INVITE", invite[:len(invite)-1]+"Subject: "+subject+"\n\nv=0\n"+strings.Repeat("a=x\n", 300)+"a="+subject+"\n")) {
					return
				}
			}
		}
	}
	began := time.Now()
	c := Compare(Side{Messages: long(MaxMessages, "one")}, Side{Messages: long(9000, "two")}, false)
	if !c.Cut || len(c.Rows) != MaxMessages || made > 2*MaxMessages+1 || c.Rows[499].State != Different || len(c.Rows[499].Differences) != 3 {
		t.Errorf("cut %t, %d rows, %d messages read, %+v", c.Cut, len(c.Rows), made, c.Rows[len(c.Rows)-1])
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
	if c := Compare(Side{Messages: long(MaxMessages, "one")}, side(), false); c.Cut {
		t.Error("exactly the limit is not cut")
	}
}
