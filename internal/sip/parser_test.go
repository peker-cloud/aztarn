// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sip

import (
	"errors"
	"strings"
	"testing"
)

func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

const invite = `INVITE sip:bob@example.com SIP/2.0
Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK776asdhds;rport, SIP/2.0/UDP 192.0.2.1;branch=z9hG4bKold
Max-Forwards: 70
To: Bob <sip:bob@example.com>
From: "Alice, A." <sip:alice@example.org>;tag=1928301774
Call-ID: a84b4c76e66710@pc33.example.org
CSeq: 314159 INVITE
Contact: <sip:alice@192.0.2.10:5060>
User-Agent: TestPhone/1.0
Session-Expires: 1800;refresher=uac
X-Account: 42
Content-Type: application/sdp
Content-Length: 5

v=0
`

// Requirements: 001/FR-006, 001/FR-007
func TestParseRequestFields(t *testing.T) {
	var m Message
	b := crlf(invite)
	n, err := Parse(b, &m, Limits{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(b) || string(m.Body) != "v=0\r\n" {
		t.Errorf("n=%d len=%d body=%q", n, len(b), m.Body)
	}
	checks := map[string][2]string{
		"method":     {string(m.Method), "INVITE"},
		"uri":        {string(m.URI), "sip:bob@example.com"},
		"call-id":    {string(m.CallID), "a84b4c76e66710@pc33.example.org"},
		"from uri":   {string(m.FromURI), "sip:alice@example.org"},
		"from tag":   {string(m.FromTag), "1928301774"},
		"to uri":     {string(m.ToURI), "sip:bob@example.com"},
		"to tag":     {string(m.ToTag), ""},
		"cseq":       {string(m.CSeqMethod), "INVITE"},
		"via branch": {string(m.ViaBranch), "z9hG4bK776asdhds"},
		"contact":    {string(m.Contact), "<sip:alice@192.0.2.10:5060>"},
		"user-agent": {string(m.UserAgent), "TestPhone/1.0"},
		"custom":     {string(m.Get("x-account")), "42"},
		"type":       {string(m.Get("Content-Type")), "application/sdp"},
	}
	for k, v := range checks {
		if v[0] != v[1] {
			t.Errorf("%s = %q, want %q", k, v[0], v[1])
		}
	}
	if !m.IsRequest || m.CSeq != 314159 || m.SessionExpires != 1800 || m.ContentLength != 5 || m.ToTag != nil {
		t.Errorf("request %v cseq %d se %d cl %d", m.IsRequest, m.CSeq, m.SessionExpires, m.ContentLength)
	}
	if len(m.Headers()) != 12 {
		t.Errorf("%d headers", len(m.Headers()))
	}
}

// Requirements: 001/FR-006, 001/FR-007
func TestCompactFormsFoldingAndResponses(t *testing.T) {
	msg := crlf(`SIP/2.0 180 Ringing
v: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bKx
f: sip:alice@example.org;tag=a1
t: <sip:bob@example.com>
 ;tag=b2
i: abc@192.0.2.10
CSeq: 1
	INVITE
Reason: SIP ;cause=200
x: 90
l: 0

`)
	var m Message
	if _, err := Parse(msg, &m, Limits{}, true); err != nil {
		t.Fatal(err)
	}
	if m.IsRequest || m.Status != 180 || string(m.Phrase) != "Ringing" {
		t.Errorf("status %d %q", m.Status, m.Phrase)
	}
	if string(m.FromURI) != "sip:alice@example.org" || string(m.FromTag) != "a1" || string(m.ToTag) != "b2" ||
		string(m.CallID) != "abc@192.0.2.10" || string(m.CSeqMethod) != "INVITE" || m.CSeq != 1 ||
		string(m.ViaBranch) != "z9hG4bKx" || string(m.Reason) != "SIP ;cause=200" || m.SessionExpires != 90 {
		t.Errorf("fields: %+v", m)
	}
	if string(m.Get("Call-ID")) != "abc@192.0.2.10" || string(m.Get("i")) != "abc@192.0.2.10" {
		t.Error("Get does not map compact forms")
	}
	for _, line := range []string{"SIP/2.0 200", "SIP/2.0 200 OK"} {
		if _, err := Parse(crlf(line+"\nCall-ID: x\nCSeq: 1 BYE\n\n"), &m, Limits{}, false); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}

// Requirements: 001/FR-006
func TestStreamsAndContentLength(t *testing.T) {
	b := crlf(invite)
	var m Message
	// Two messages back to back on a stream.
	two := append(append([]byte(nil), b...), b...)
	n, err := Parse(two, &m, Limits{}, true)
	if err != nil || n != len(b) {
		t.Fatalf("first of two: n=%d err=%v", n, err)
	}
	// A split message asks for more.
	for _, cut := range []int{10, len(b) - 2} {
		if _, err := Parse(b[:cut], &m, Limits{}, true); !errors.Is(err, ErrIncomplete) {
			t.Errorf("cut at %d: %v", cut, err)
		}
	}
	// On a datagram a short body is truncated.
	if _, err := Parse(b[:len(b)-2], &m, Limits{}, false); !errors.Is(err, ErrTruncated) {
		t.Errorf("datagram: %v", err)
	}
	// On a stream Content-Length is required; on a datagram the body is the rest.
	noCL := crlf("MESSAGE sip:a@example.com SIP/2.0\nCall-ID: c\nCSeq: 2 MESSAGE\n\nhello")
	if _, err := Parse(noCL, &m, Limits{}, true); !errors.Is(err, ErrContentLength) {
		t.Errorf("stream without Content-Length: %v", err)
	}
	if _, err := Parse(noCL, &m, Limits{}, false); err != nil || string(m.Body) != "hello" {
		t.Errorf("datagram without Content-Length: %q %v", m.Body, err)
	}
}

// Requirements: 001/FR-006
func TestLimitsAndErrors(t *testing.T) {
	var m Message
	many := "OPTIONS sip:a@example.com SIP/2.0\nCall-ID: c\nCSeq: 1 OPTIONS\n" + strings.Repeat("X-H: 1\n", MaxHeaders) + "\n"
	long := "OPTIONS sip:a@example.com SIP/2.0\nCall-ID: c\nCSeq: 1 OPTIONS\nX-Long: " + strings.Repeat("a", MaxHeaderBytes) + "\n\n"
	cases := map[string]struct {
		msg string
		lim Limits
		err *Error
	}{
		"too many headers": {many, Limits{}, ErrTooMany},
		"header too long":  {long, Limits{}, ErrHeaderTooLong},
		"too large":        {invite, Limits{MaxMessageBytes: 100}, ErrTooLarge},
		"start line":       {"HELLO\nCall-ID: c\nCSeq: 1 X\n\n", Limits{}, ErrStartLine},
		"bad version":      {"INVITE sip:a SIP/3.0\nCall-ID: c\nCSeq: 1 X\n\n", Limits{}, ErrStartLine},
		"bad status":       {"SIP/2.0 99 Low\nCall-ID: c\nCSeq: 1 X\n\n", Limits{}, ErrStartLine},
		"no colon":         {"BYE sip:a SIP/2.0\nCall-ID c\n\n", Limits{}, ErrHeaderSyntax},
		"no call-id":       {"BYE sip:a SIP/2.0\nCSeq: 1 BYE\n\n", Limits{}, ErrNoCallID},
		"bad cseq":         {"BYE sip:a SIP/2.0\nCall-ID: c\nCSeq: one BYE\n\n", Limits{}, ErrCSeq},
		"bad length":       {"BYE sip:a SIP/2.0\nCall-ID: c\nCSeq: 1 BYE\nContent-Length: -1\n\n", Limits{}, ErrContentLength},
	}
	for name, c := range cases {
		_, err := Parse(crlf(c.msg), &m, c.lim, false)
		if !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v, want %v", name, err, c.err)
		}
		if err != nil && Reason(err) != c.err.Reason {
			t.Errorf("%s: reason %q", name, Reason(err))
		}
	}
	if Reason(errors.New("x")) != "other" {
		t.Error("Reason of a foreign error")
	}
}

// Requirements: 001/FR-009
func TestFindCallIDLenient(t *testing.T) {
	broken := crlf("INVITE sip:a SIP/2.0 garbage\nCSeq: x\ni: tracked-1@192.0.2.5\n\n")
	var m Message
	if _, err := Parse(broken, &m, Limits{}, false); err == nil {
		t.Fatal("broken message parsed")
	}
	if got := FindCallID(broken); string(got) != "tracked-1@192.0.2.5" {
		t.Errorf("FindCallID = %q", got)
	}
	if got := FindCallID(crlf("INVITE x\n\nCall-ID: in-body\n")); got != nil {
		t.Errorf("Call-ID in the body found: %q", got)
	}
}

// Requirements: 001/FR-014
func TestParseDoesNotAllocate(t *testing.T) {
	b := crlf(invite)
	var m Message
	if n := testing.AllocsPerRun(200, func() {
		if _, err := Parse(b, &m, Limits{}, false); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("%v allocations per message", n)
	}
	bad := crlf("BYE sip:a SIP/2.0\nCSeq: 1 BYE\n\n")
	if n := testing.AllocsPerRun(200, func() { Parse(bad, &m, Limits{}, false) }); n != 0 {
		t.Errorf("%v allocations per failed message", n)
	}
}

func BenchmarkSIPIndex(b *testing.B) {
	msg := crlf(invite)
	var m Message
	b.ReportAllocs()
	b.SetBytes(int64(len(msg)))
	for b.Loop() {
		if _, err := Parse(msg, &m, Limits{}, false); err != nil {
			b.Fatal(err)
		}
	}
}
