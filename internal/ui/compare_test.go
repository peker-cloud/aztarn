// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/access"
)

// aligned are the rows of the comparison: the state of each message, or the
// part of each difference, and its cells.
func (x seen) aligned(id string) (out []string) {
	for _, table := range all(x.Node, "id", id) {
		for tr := range table.Descendants() {
			if tr.Type != parse.ElementNode || tr.Data != "tr" {
				continue
			}
			kind, ok := attr(tr, "data-state")
			if !ok {
				if kind, ok = attr(tr, "data-part"); !ok {
					continue
				}
			}
			cells := []string{kind}
			for td := range tr.ChildNodes() {
				cells = append(cells, words(td))
			}
			out = append(out, strings.Join(cells, "|"))
		}
	}
	return out
}

// Requirements: 005/FR-012, 005/FR-022, 005/FR-027
func TestCompare(t *testing.T) {
	s := withCalls(t, anyRange)
	_, secret := s.Token("person", nil)
	_, less := s.Token("without raw", []access.Permission{access.ViewCalls})
	_, narrow := s.Token("one node", nil, "nowhere")
	cookie := s.signIn(secret, false)
	busy, answered := s.Calls["busy"][0].String(), s.Calls["early-media"][0].String()
	path := func(kv ...string) string {
		v := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			v.Add(kv[i], kv[i+1])
		}
		return "/compare?" + v.Encode()
	}

	// From the list.
	page := s.see(find("", "from", "2025-12-01T00:00:00Z", "to", s.Clock.Now().UTC().Format("2006-01-02T15:04:05Z")), cookie)
	if n := len(all(page.Node, "name", "call")); n < 20 || !has(page, "compare-button") {
		t.Errorf("%d calls to choose", n)
	}
	r := s.do(asked{path: path("call", busy, "call", answered), cookie: cookie})
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != path("a", busy, "b", answered) {
		t.Errorf("%d to %q", r.StatusCode, r.Header.Get("Location"))
	}

	n := len(s.records())
	x := s.see(path("a", busy, "b", answered), cookie)
	if got := s.reads(n); !slices.Equal(got, []string{busy, answered}) {
		t.Errorf("readings of %q", got)
	}
	rows := x.aligned("aligned")
	var states []string
	for _, r := range rows {
		state, _, _ := strings.Cut(r, "|")
		states = append(states, state)
	}
	if want := []string{"equal", "equal", "only_first", "only_second", "only_second", "equal", "only_second", "only_second"}; !slices.Equal(states, want) {
		t.Errorf("%q, want %q", rows, want)
	}
	if !strings.Contains(rows[2], "Only in the first call") || !strings.Contains(rows[2], "486 (INVITE)") || !strings.HasPrefix(rows[2], "only_first|−") {
		t.Errorf("the sign of %q", rows[2])
	}
	facts := x.aligned("summary")
	for _, want := range []string{"different|≠Different|How it ended|", "different|≠Different|Codecs|", "different|≠Different|Time to answer|–|"} {
		if !slices.ContainsFunc(facts, func(f string) bool { return strings.HasPrefix(f, want) }) {
			t.Logf("%q", facts)
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(fmt.Sprint(facts), "Call-ID") || strings.Contains(x.body, "tag=") {
		t.Error("values of each call, without asking for them")
	}

	x = s.see(path("a", busy, "b", answered, "all", "1"), cookie)
	if rows := x.aligned("aligned"); !strings.HasPrefix(rows[0], "different|") || !slices.ContainsFunc(rows, func(r string) bool { return strings.HasPrefix(r, "header|≠Different|Call-ID|b5d2f1a3@") }) {
		t.Errorf("everything: %q", rows)
	}
	x = s.see(path("a", answered, "b", s.Calls["codec-change"][0].String()), cookie)
	if rows := x.aligned("aligned"); len(rows) < 3 || rows[1] != "sdp|≠Different|SDP|m=audio 10000 RTP/AVP 0|m=audio 10000 RTP/AVP 0 8" || !strings.HasPrefix(rows[2], "sdp|≠Different|SDP|Not in this message|a=rtpmap:8") {
		t.Errorf("SDP: %q", rows)
	}

	// Without captured text there is no reading, and the page says so.
	n = len(s.records())
	x = s.see(path("a", busy, "b", answered), s.signIn(less, false))
	if got := s.reads(n); len(got) != 0 || !strings.Contains(x.one("no-raw"), "calls.view_raw") || len(x.aligned("aligned")) != 8 {
		t.Errorf("without the permission: readings of %q, %q", got, x.one("no-raw"))
	}

	for name, y := range map[string]struct {
		path, cookie string
		status       int
	}{
		"nothing": {"/compare", cookie, 400}, "one": {path("call", busy), cookie, 400}, "three": {path("call", busy, "call", answered, "call", busy), cookie, 400},
		"one side": {path("a", busy), cookie, 400}, "the same": {path("a", busy, "b", strings.ToUpper(busy)), cookie, 400}, "twice": {"/compare?a=1&a=2&b=3", cookie, 400},
		"unknown": {path("a", busy, "b", "00000000-0000-4000-8000-000000000000"), cookie, 404}, "of other nodes": {path("a", busy, "b", answered), s.signIn(narrow, false), 404},
	} {
		if x := s.see(y.path, y.cookie); x.status != y.status {
			t.Errorf("%s: %d, want %d", name, x.status, y.status)
		}
	}
}
