// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// Media keys are for whoever can listen. The others read that there is one,
// wherever the text is (008 R-15): tokens and people alike.
//
// Requirements: 008/FR-010
func TestMediaKeys(t *testing.T) {
	const secret = "WVNfX19zZW1jdGwgKCkgewkyMjA7fQp9CnVubGVz"
	s := open(t)
	var uuids []string
	for _, id := range []string{"keys-1@example.com", "keys-2@example.com"} {
		s.Play(webrig.Message{
			Node: "edge-a", At: s.Clock.Now(), First: "INVITE sip:1155550142@example.org SIP/2.0", CallID: id, CSeq: "1 INVITE", From: "<sip:1155550100@example.com>;tag=a", To: "<sip:1155550142@example.org>",
			More: []string{"Content-Type: application/sdp"}, Body: "v=0\r\nc=IN IP4 192.0.2.10\r\nm=audio 4000 RTP/SAVP 0\r\na=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:" + secret + "|2^20\r\na=sendrecv\r\n",
		})
		uuids = append(uuids, s.Live(id, 1))
	}
	reads := []access.Permission{access.ViewCalls, access.ViewRaw}
	_, reader := s.Token("reader", reads)
	_, listener := s.Token("listener", append(reads, access.ListenAudio))
	for name, x := range map[string]struct {
		token  string
		listen bool
	}{"who reads": {reader, false}, "who listens": {listener, true}} {
		cookie := s.signIn(x.token, false)
		call := text(s.do(asked{path: "/calls/" + uuids[0], cookie: cookie}))
		raw := regexp.MustCompile(`/calls/[^"]*/raw\?visit=[0-9a-f]+`).FindString(call)
		if raw == "" {
			t.Fatal("no address of the captured text")
		}
		for path, mark := range map[string]string{
			raw: `"keys_hidden":true`, "/calls/" + uuids[0] + "/messages/1": `id="keys-hidden"`, "/compare?a=" + uuids[0] + "&b=" + uuids[1]: `id="keys-hidden"`,
		} {
			r := s.do(asked{path: path, cookie: cookie})
			body := text(r)
			if r.StatusCode != http.StatusOK || strings.Contains(body, mark) == x.listen {
				t.Errorf("%s, %s: %d, %s: %t", name, path, r.StatusCode, mark, !x.listen)
			}
			if strings.Contains(path, "compare") {
				continue // it shows only what differs
			}
			if strings.Contains(body, secret) != x.listen || strings.Contains(body, "[hidden]") == x.listen || !strings.Contains(body, "|2^20") {
				t.Errorf("%s, %s: the key, in %s", name, path, body)
			}
		}
	}
}
