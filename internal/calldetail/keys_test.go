// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldetail

import (
	"bytes"
	"strings"
	"testing"
)

const (
	keyA = "WVNfX19zZW1jdGwgKCkgewkyMjA7fQp9CnVubGVz"
	keyB = "PS1uQCVeeCFCanVmcjkpPywjNWhcYD0mXXtxaVBR"
)

// Requirements: 008/FR-010
func TestHideKeys(t *testing.T) {
	const sip = "INVITE sip:1155550142@example.com SIP/2.0\r\nFrom: <sip:1155550100@example.com>;tag=1\r\nk: 100rel\r\nContent-Type: application/sdp\r\n\r\n"
	for name, x := range map[string][2]string{
		"one key":             {"a=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:" + keyA + "\r\n", "a=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:[hidden]\r\n"},
		"lifetime and MKI":    {"a=crypto:1 S inline:" + keyA + "|2^20|1:4\r\n", "a=crypto:1 S inline:[hidden]|2^20|1:4\r\n"},
		"several keys":        {"a=crypto:2 S inline:" + keyA + "|2^20|1:4;inline:" + keyB + "|2^20|2:4 KDR=1 UNENCRYPTED_SRTP\r\n", "a=crypto:2 S inline:[hidden]|2^20|1:4;inline:[hidden]|2^20|2:4 KDR=1 UNENCRYPTED_SRTP\r\n"},
		"a key as parameter":  {"a=crypto:1 S inline:" + keyA + " FEC_KEY=inline:" + keyB + "\r\n", "a=crypto:1 S inline:[hidden] FEC_KEY=inline:[hidden]\r\n"},
		"other case":          {"A=Crypto:1 S INLINE:" + keyA + "\r\n", "A=Crypto:1 S INLINE:[hidden]\r\n"},
		"another method":      {"a=crypto:1 S future:" + keyA + "\r\n", "a=crypto:1 S future:[hidden]\r\n"},
		"folded":              {"a=crypto:1 S\r\n inline:" + keyA + "\r\n\t|2^20\r\na=sendrecv\r\n", "a=crypto:1 S\r\n inline:[hidden]\r\n\t|2^20\r\na=sendrecv\r\n"},
		"folded after inline": {"a=crypto:1 S inline:\r\n " + keyA + "\r\n", "a=crypto:1 S inline:\r\n [hidden]\r\n"},
		"no start of line":    {"xx crypto 1 inline:" + keyA, "xx crypto 1 inline:[hidden]"},
		"only line feeds":     {"v=0\na=crypto:1 S inline:" + keyA + "\na=crypto:2 S inline:" + keyB + "\n", "v=0\na=crypto:1 S inline:[hidden]\na=crypto:2 S inline:[hidden]\n"},
		"k=clear":             {"k=clear:" + keyA + "\r\nm=audio 4000 RTP/AVP 0\r\n", "k=clear:[hidden]\r\nm=audio 4000 RTP/AVP 0\r\n"},
		"k=base64":            {"k=base64:" + keyA, "k=base64:[hidden]"},
		"k=uri":               {"k=uri:https://example.com/" + keyA + "\r\n", "k=uri:[hidden]\r\n"},
		"k= without a method": {"k=" + keyA + "\r\n", "k=[hidden]\r\n"},
		"MIKEY":               {"a=key-mgmt:mikey " + keyA + "\r\n", "a=key-mgmt:mikey [hidden]\r\n"},
		"MIKEY alone":         {"a=key-mgmt:" + keyA + "\r\n", "a=key-mgmt:[hidden]\r\n"},
		"multipart":           {"--b\r\nContent-Type: application/sdp\r\n\r\nk=clear:" + keyA + "\r\na=crypto:1 S inline:" + keyB + "\r\n--b--\r\n", "--b\r\nContent-Type: application/sdp\r\n\r\nk=clear:[hidden]\r\na=crypto:1 S inline:[hidden]\r\n--b--\r\n"},
		"bytes":               {"\xff\x00\r\na=crypto:1 S inline:" + keyA + "\xff\r\n\x80", "\xff\x00\r\na=crypto:1 S inline:[hidden]\r\n\x80"},
	} {
		in := []byte(sip + x[0])
		was := bytes.Clone(in)
		out, hidden := HideKeys(in)
		if string(out) != sip+x[1] || !hidden {
			t.Errorf("%s: %t %q, want %q", name, hidden, out[len(sip):], x[1])
		}
		if !bytes.Equal(in, was) {
			t.Errorf("%s: the stored bytes changed", name)
		}
		if again, _ := HideKeys(out); !bytes.Equal(again, out) {
			t.Errorf("%s: twice gives %q", name, again)
		}
	}
	for _, same := range []string{
		"", "\r\n", sip, "k=prompt\r\n", "k=\r\n", "a=crypto:\r\n", "a=crypto:1 S\r\n", "a=crypto:1 S inline:\r\n",
		"Content-Disposition: inline\r\nk: timer\r\nK = x:y\r\na=fmtp:96 key=1\r\na=fingerprint:sha-256 AA:BB\r\na=key-mgmt:\r\n",
	} {
		in := []byte(same)
		if out, hidden := HideKeys(in); hidden || string(out) != same || len(in) > 0 && &out[0] != &in[0] {
			t.Errorf("%q: %t %q", same, hidden, out)
		}
	}
}

// Wherever a key is, and whatever is around it, it does not come out.
//
// Requirements: 008/FR-010
func FuzzHideKeys(f *testing.F) {
	for _, s := range []string{"", "\r\n", " ", "|", ";", "k=clear:", "v=0\r\n", "a=crypto:", "\r\n ", "--b\r\n"} {
		f.Add([]byte(s), []byte(s), uint8(len(s)))
	}
	f.Fuzz(func(t *testing.T, before, after []byte, form uint8) {
		forms := []string{"\r\na=crypto:1 S inline:", "\na=crypto:1 S\r\n inline:", "\rk=clear:", "\nk=base64:", "inline:", "\r\na=key-mgmt:mikey ", "\r\na=crypto:1 S other:"}
		if len(before) > 0 && bytes.Contains(before, []byte(keyA)) || bytes.Contains(after, []byte(keyA)) {
			return
		}
		// What follows a key ends it: these are not of base64.
		in := []byte(string(before) + forms[int(form)%len(forms)] + keyA + "\r\n" + string(after))
		out, hidden := HideKeys(in)
		if !hidden || bytes.Contains(out, []byte(keyA)) {
			t.Fatalf("%q gives %q", in, out)
		}
		// The rest stays: without the marks nothing is new.
		i := 0
		for part := range strings.SplitSeq(string(out), Hidden) {
			j := bytes.Index(in[i:], []byte(part))
			if j < 0 && !bytes.Contains(in, []byte(Hidden)) {
				t.Fatalf("%q is not in %q", part, in)
			}
			i += max(j, 0)
		}
	})
}

func BenchmarkHideKeys(b *testing.B) {
	raw := []byte("INVITE sip:1155550142@example.com SIP/2.0\r\n" + strings.Repeat("Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-1\r\n", 12) + "\r\nv=0\r\nm=audio 4000 RTP/AVP 0 8\r\na=rtpmap:0 PCMU/8000\r\n")
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		HideKeys(raw)
	}
}
