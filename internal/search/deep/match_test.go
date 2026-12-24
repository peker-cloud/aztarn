// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"google.golang.org/protobuf/proto"
)

const invite = "INVITE sip:5550002@example.org SIP/2.0\r\n" +
	"Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK1\r\n" +
	"v: SIP/2.0/UDP 192.0.2.11:5060;branch=z9hG4bK2\r\n" +
	"f: \"Ñandú\" <sip:5550001@example.com>;tag=1\r\n" +
	"To: <sip:5550002@example.org>\r\n" +
	"X-Campaign: 7731,\r\n   summer sale\r\n" +
	"X-Campaign : second\r\n" +
	"s: Hello\r\n" +
	"CSeq: 1 INVITE\r\n\r\n" +
	"v=0\r\nX-Body: 7731\r\n"

func matcherOf(t testing.TB, l Look) *matcher {
	t.Helper()
	m, err := newMatcher(l)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// block is what the quick test sees of a message.
func block(t testing.TB, raw []byte) []byte {
	t.Helper()
	b, err := proto.Marshal(&callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{{Seq: 1, Observations: []*callv1.Observation{{NodeId: "edge-a", Raw: raw}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Requirements: 004/FR-006, 004/FR-007, 004/FR-022
func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		look Look
		want string // what is found; empty for no match
	}{
		{"text", Look{Text: "summer"}, "summer"},
		{"another case", Look{Text: "SUMMER Sale"}, "summer sale"},
		{"case that counts", Look{Text: "SUMMER", CaseSensitive: true}, ""},
		{"its own case", Look{Text: "summer", CaseSensitive: true}, "summer"},
		{"plain text is not an expression", Look{Text: "s.mmer"}, ""},
		{"letters outside ASCII", Look{Text: "ñandÚ"}, "Ñandú"},
		{"across lines of the message", Look{Text: "sale\r\nX-"}, "sale\r\nX-"},
		{"a break is not a space outside headers", Look{Text: "7731, summer"}, ""},
		{"body", Look{Text: "x-body: 7731"}, "X-Body: 7731"},
		{"expression", Look{Text: `s[aeiou]mmer\s+\w+`, Regex: true}, "summer sale"},
		{"expression, case that counts", Look{Text: `S[aeiou]mmer`, Regex: true, CaseSensitive: true}, ""},
		{"expression without a literal", Look{Text: `\d{4},`, Regex: true}, "7731,"},
		{"alternatives", Look{Text: `winter|summer`, Regex: true}, "summer"},

		{"header", Look{Header: "x-campaign"}, "X-Campaign: 7731,\r\n   summer sale"},
		{"header that is absent", Look{Header: "X-Other"}, ""},
		{"line of the body is not a header", Look{Header: "X-Body"}, ""},
		{"folded content", Look{Header: "X-Campaign", Text: "7731, Summer"}, "7731,\r\n   summer"},
		{"folded content, expression", Look{Header: "X-Campaign", Text: "7731, summer$|x", Regex: true}, ""},
		{"second header of the name", Look{Header: "X-Campaign", Text: "second"}, "second"},
		{"text only in another header", Look{Header: "X-Campaign", Text: "5550002"}, ""},
		{"compact form", Look{Header: "Via", Text: "192.0.2.11"}, "192.0.2.11"},
		{"compact name asked for", Look{Header: "V", Text: "192.0.2.10"}, "192.0.2.10"},
		{"compact subject", Look{Header: "Subject", Text: "hello"}, "Hello"},
		{"content of a compact header", Look{Header: "From", Text: "ÑANDÚ"}, "Ñandú"},

		{"conditions of the query", Look{Headers: []HeaderText{{"X-Campaign", "7731, summer"}, {"Subject", ""}}}, "7731,\r\n   summer"},
		{"one condition does not hold", Look{Headers: []HeaderText{{"X-Campaign", "7731"}, {"X-Other", ""}}}, ""},
		{"text and condition", Look{Text: "branch=z9hG4bK2", Headers: []HeaderText{{"X-Campaign", ""}}}, "branch=z9hG4bK2"},

		{"method", Look{Text: "7731", Method: "invite"}, "7731"},
		{"another method", Look{Text: "7731", Method: "BYE"}, ""},
		{"code", Look{Text: "7731", Code: 200}, ""},
	} {
		m := matcherOf(t, tc.look)
		raw := []byte(invite)
		at, n, ok := m.message("INVITE", 0, raw)
		if got := string(raw[at : at+n]); ok != (tc.want != "") || ok && got != tc.want {
			t.Errorf("%s: %t %q, want %q", tc.name, ok, got, tc.want)
		}
		if ok && !m.possible(block(t, raw)) {
			t.Errorf("%s: the quick test leaves it out", tc.name)
		}
	}
	// Method and code of the same answer.
	answer := []byte("SIP/2.0 403 Forbidden\r\nCSeq: 1 INVITE\r\nReason: blocked\r\n\r\n")
	m := matcherOf(t, Look{Text: "blocked", Method: "INVITE", Code: 403})
	if _, _, ok := m.message("INVITE", 403, answer); !ok || !m.possible(block(t, answer)) {
		t.Error("the answer does not match")
	}
	if _, _, ok := m.message("INVITE", 404, answer); ok {
		t.Error("another code matches")
	}
}

// Requirements: 004/FR-022
func TestQuickTest(t *testing.T) {
	for _, tc := range []struct {
		look Look
		slow bool
		pass []string
		stop []string
	}{
		{Look{Text: "Kiosk"}, false, []string{"KIOSK", "\u212aio\u017f\u212a", "kio\u017fk"}, []string{"kios", "xyz"}},
		{Look{Text: "ab"}, true, []string{"AB"}, []string{"a b"}},
		{Look{Text: "ÑÑ"}, true, []string{"ññ", "anything"}, nil},
		{Look{Text: "é-campaign"}, false, []string{"É-CAMPAIGN"}, []string{"campaign"}},
		{Look{Text: `\d+`, Regex: true}, true, []string{"anything"}, nil},
		{Look{Text: `a*|campaign`, Regex: true}, true, []string{"anything"}, nil},
		{Look{Text: `(x-)+(campaign|promotion)=\d{2}`, Regex: true}, false, []string{"X-CAMPAIGN", "promotion"}, []string{"x-other"}},
		{Look{Text: `(campaign){0,3}`, Regex: true}, true, []string{"anything"}, nil},
		{Look{Text: `(campaign){2}`, Regex: true}, false, []string{"campaign"}, []string{"x"}},
		{Look{Text: "one two-three", Header: "X-A"}, false, []string{"x-a: two-three"}, []string{"x-a: one two", "two-three"}},
		{Look{Header: "Contact"}, true, []string{"anything"}, nil}, // it has a compact form
		{Look{Header: "X-Campaign"}, false, []string{"x-campaign"}, []string{"x-other"}},
		{Look{Text: "abc", Code: 403}, false, []string{"SIP/2.0 403 abc"}, []string{"SIP/2.0 404 abc"}},
	} {
		m := matcherOf(t, tc.look)
		if m.slow != tc.slow {
			t.Errorf("%+v: slow %t", tc.look, m.slow)
		}
		for _, b := range tc.pass {
			if !m.possible([]byte(b)) {
				t.Errorf("%+v leaves %q out", tc.look, b)
			}
		}
		for _, b := range tc.stop {
			if m.possible([]byte(b)) {
				t.Errorf("%+v lets %q pass", tc.look, b)
			}
		}
	}
	if _, err := newMatcher(Look{Text: "a(b", Regex: true}); err == nil {
		t.Error("an expression that does not compile")
	}
}

// An expression that takes exponential time in other engines takes four
// times as long for four times the text, not more.
//
// Requirements: 004/FR-007
func TestExpressionTime(t *testing.T) {
	m := matcherOf(t, Look{Text: `(a+)+(a|aa)+$b`, Regex: true})
	took := func(n int) time.Duration {
		raw := bytes.Repeat([]byte("a"), n)
		best := time.Hour
		for range 5 {
			start := time.Now()
			m.message("", 0, raw)
			best = min(best, time.Since(start))
		}
		return best
	}
	if short, long := took(8<<10), took(32<<10); long > 20*short+20*time.Millisecond {
		t.Errorf("%s for 8 KiB, %s for 32 KiB", short, long)
	}
}

func TestExcerpt(t *testing.T) {
	raw := []byte(strings.Repeat("ñ", 400))
	for _, at := range []int{0, 2, 128, 400, 798} {
		for _, n := range []int{2, 100, 256, 700} {
			n = min(n, len(raw)-at)
			got := excerpt(raw, at, n)
			if len(got) > Excerpt || len(got) < Excerpt-2 || !utf8.Valid(got) {
				t.Errorf("at %d of %d: %d bytes, valid %t", at, n, len(got), utf8.Valid(got))
			}
		}
	}
	if got := excerpt([]byte("abc"), 1, 1); string(got) != "abc" {
		t.Errorf("%q", got)
	}
	bad := bytes.Repeat([]byte{0x80}, 1000)
	if got := excerpt(bad, 500, 3); len(got) < Excerpt-8 {
		t.Errorf("%d bytes", len(got))
	}
}

// FuzzMatch compares the search with one that has no quick test and no plain
// text: only the expression.
func FuzzMatch(f *testing.F) {
	f.Add("7731", "X-Campaign", []byte(invite), byte(0))
	f.Add("7731, s", "X-Campaign", []byte(invite), byte(2))
	f.Add("kiosk", "", []byte("OPTIONS sip:a SIP/2.0\r\nX: \u212aIO\u017fk\r\n\r\n"), byte(0))
	f.Add("s(a|b)le|ña+", "", []byte(invite), byte(1))
	f.Add("\ufffd1", "", []byte("A b C\r\nX: \xff1\r\n\r\n"), byte(2))
	f.Add("(?-i)SaLe", "v", []byte("A\r\nX\r\n :\r\n\t\r\nv:a\r\n sale"), byte(1))
	f.Fuzz(func(t *testing.T, text, name string, raw []byte, flags byte) {
		if text == "" && name == "" || len(text) > MaxText || !utf8.ValidString(text) || strings.ContainsAny(name, ": \t\r\n") || !utf8.ValidString(name) {
			return
		}
		look := Look{Text: text, Regex: flags&1 != 0, CaseSensitive: flags&2 != 0, Header: name}
		m, err := newMatcher(look)
		if err != nil {
			return
		}
		plain := *m
		plain.quick = nil
		if m.text != nil {
			plain.text = &finder{re: m.text.re}
		}
		at, n, ok := m.message("", 0, raw)
		wantAt, wantN, want := plain.message("", 0, raw)
		if ok != want || at != wantAt || n != wantN {
			t.Fatalf("%d+%d %t, the expression alone finds %d+%d %t", at, n, ok, wantAt, wantN, want)
		}
		if ok && (at < 0 || n < 0 || at+n > len(raw)) {
			t.Fatalf("%d+%d of %d bytes", at, n, len(raw))
		}
		if ok && !m.possible(block(t, raw)) {
			t.Fatal("the quick test leaves a match out")
		}
		if ok {
			if x := excerpt(raw, at, n); len(x) > Excerpt {
				t.Fatalf("%d bytes around it", len(x))
			}
		}
	})
}

func BenchmarkFind(b *testing.B) {
	raw := []byte(strings.Repeat(strings.ReplaceAll(invite, "summer", "winter"), 15))
	m := matcherOf(b, Look{Text: "summer sale"})
	re := regexp.MustCompile("(?i)summer sale")
	b.Run("quick", func(b *testing.B) {
		b.SetBytes(int64(len(raw)))
		for b.Loop() {
			m.possible(raw)
		}
	})
	b.Run("expression", func(b *testing.B) {
		b.SetBytes(int64(len(raw)))
		for b.Loop() {
			re.Match(raw)
		}
	})
}
