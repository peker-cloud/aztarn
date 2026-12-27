// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
)

func invite(r *webrig.Rig, id, node, from string) string {
	r.Play(webrig.Message{Node: node, CallID: id, At: r.Clock.Now(), First: "INVITE sip:5550009@example.com SIP/2.0", CSeq: "1 INVITE", From: "<sip:" + from + "@example.com>;tag=a"})
	return r.Live(id, 1)
}

// Requirements: 005/FR-010, 005/FR-022, 005/FR-029
func TestLivePage(t *testing.T) {
	s := open(t)
	one, two := invite(s.Rig, "one@example.com", "edge-a", "5550001"), invite(s.Rig, "two@example.com", "edge-b", "5550002")
	_, all := s.Token("all", nil)
	_, limited := s.Token("limited", nil, "edge-a")
	person, node := s.signIn(all, false), s.signIn(limited, false)

	n := len(s.records())
	body := text(s.do(asked{path: "/live", cookie: person}))
	for _, want := range []string{one, two, `id="active">2<`, `id="today">2<`, assets.Hash()} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the page", want)
		}
	}
	if got := s.actions(n); !slices.Equal(got, []string{"live.search"}) {
		t.Errorf("records %q", got)
	}
	body = text(s.do(asked{path: "/live?q=" + url.QueryEscape("from:5550002"), cookie: person}))
	if strings.Contains(body, one) || !strings.Contains(body, two) || !strings.Contains(body, `id="active">2<`) {
		t.Error("the filter is of the list, not of the numbers")
	}
	body = text(s.do(asked{path: "/live", cookie: node}))
	if !strings.Contains(body, one) || strings.Contains(body, two) || strings.Contains(body, "edge-b") || !strings.Contains(body, `id="active">1<`) {
		t.Error("the page of who is limited to a node")
	}

	r := s.do(asked{path: "/live?q=" + url.QueryEscape("stat:confirmed"), cookie: person})
	if body = text(r); r.StatusCode != 400 || !strings.Contains(body, `id="mistake"`) || strings.Contains(body, one) || !strings.Contains(body, "AZ-13") {
		t.Errorf("a mistake: %d", r.StatusCode)
	}
	if r = s.do(asked{path: "/live?q=" + url.QueryEscape("duration:>5s"), cookie: person}); r.StatusCode != 400 {
		t.Errorf("a field that calls in progress do not have: %d", r.StatusCode)
	}
}

// Requirements: 005/FR-003, 005/FR-022, 005/FR-023
func TestLivePanelStream(t *testing.T) {
	s := open(t)
	one, two := invite(s.Rig, "one@example.com", "edge-a", "5550001"), invite(s.Rig, "two@example.com", "edge-b", "5550002")
	_, limited := s.Token("limited", nil, "edge-a")
	node := s.signIn(limited, false)
	n := len(s.records())
	r := s.do(asked{path: "/live/panel?q=" + url.QueryEscape("state:trying"), cookie: node})
	body := text(r)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/event-stream") || !strings.HasPrefix(body, "event: hello\ndata: {") || !strings.Contains(body, assets.Hash()) {
		t.Fatalf("%d %.200s", r.StatusCode, body)
	}
	if !strings.Contains(body, "event: view\n") || !strings.Contains(body, "event: nodes\n") || !strings.Contains(body, one) || strings.Contains(body, two) || strings.Contains(body, "edge-b") {
		t.Errorf("%s", body)
	}
	if strings.Contains(body, "one@example.com") || strings.Contains(body, "INVITE") {
		t.Error("it sends more than the list shows")
	}
	if got := s.actions(n); !slices.Equal(got, []string{"live.subscribe", "live.end"}) {
		t.Errorf("records %q", got)
	}
	for path, status := range map[string]int{"/live/panel?size=51": 400, "/live/panel?size=x": 400, "/live/panel?q=" + url.QueryEscape("stat:x"): 400, "/live/panel?more=1": 400} {
		if r := s.do(asked{path: path, cookie: node}); r.StatusCode != status {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
	s.Until("the panel to end", func() bool { return s.Metrics.Gauge("collector_ui_boards").Value() == 0 })
}
