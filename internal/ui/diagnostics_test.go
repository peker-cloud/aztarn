// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// change makes a change of the definitions, as an administrator does.
func (s *site) change(edit func(*definitions.Document)) {
	s.t.Helper()
	d := s.Definitions.Current().Document().Clone()
	edit(d)
	if _, err := s.Definitions.Change(d.Version, "root", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) prefers(cookie, level string) {
	s.t.Helper()
	if x, _ := s.send("/preferences", cookie, url.Values{"assistance": {level}, "language": {"en"}}); x.status != http.StatusSeeOther {
		s.t.Fatal(x.status)
	}
}

// with are the elements that have an attribute.
func (x seen) with(name string) (out []*parse.Node) {
	for n := range x.Node.Descendants() {
		if _, ok := attr(n, name); ok {
			out = append(out, n)
		}
	}
	return out
}

// Requirements: 006/FR-003, 006/FR-007, 006/FR-011, 006/FR-012, 006/FR-013, 006/FR-034
func TestDiagnosticsByLevel(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	call := func(name string) seen {
		t.Helper()
		x := s.see("/calls/"+s.Calls[name][0].String(), cookie)
		if x.status != http.StatusOK {
			t.Fatal(x.status)
		}
		return x
	}
	for _, x := range []struct {
		level                                    string
		threshold, segment, findings, suggestion bool
	}{
		{"off", false, false, false, false},
		{"metrics", true, false, false, false},
		{"findings", true, true, true, false},
		{"suggestions", true, true, true, true},
	} {
		s.prefers(cookie, x.level)
		p := call("two-points-loss-between")
		media := strings.Join(slices.Concat(p.table("media")...), " ")
		if got := strings.Contains(media, "threshold 3%"); got != x.threshold || strings.Contains(media, "▲") != x.threshold {
			t.Errorf("%s: thresholds in %q", x.level, media)
		}
		path := p.one("path")
		if got := strings.Contains(path, "the first segment observed over the threshold is between "); got != x.segment || !strings.Contains(path, "MOS of what the callee heard") {
			t.Errorf("%s: %q", x.level, path)
		}
		if has(p, "diagnostics") != x.findings || has(p, "findings") != x.findings || has(p, "suggestions") != x.suggestion {
			t.Errorf("%s: findings %t, suggestions %t", x.level, has(p, "findings"), has(p, "suggestions"))
		}
	}

	// Neutral with the thresholds of the product, and always with its name.
	marks := func(name string) (class, all string) {
		p := call(name)
		li := p.with("data-rule")[0]
		class, _ = attr(li, "class")
		return class, words(li)
	}
	s.prefers(cookie, "")
	class, text := marks("two-points-loss-between")
	if class != "finding default" || !strings.Contains(text, "Info") || !strings.Contains(text, "Packet loss") || !strings.Contains(text, "(default)") || strings.Contains(call("two-points-loss-between").body, "crossed warning") {
		t.Errorf("before confirming: %q %q", class, text)
	}
	// What is stored does not change with the definitions: the evaluation of
	// now has the color.
	s.change(func(d *definitions.Document) {
		d.Rules = map[string]definitions.RuleChange{"media.loss": {Severity: "warning", Parameters: map[string]any{"max_loss_pct": 4.0}}}
	})
	if class, _ = marks("two-points-loss-between"); class != "finding default" {
		t.Errorf("stored: %q", class)
	}
	p := s.see("/calls/"+s.Calls["two-points-loss-between"][0].String()+"/analysis?profile=conservative", cookie)
	if n := all(p.Node, "id", "now-findings"); p.status != http.StatusOK || len(n) != 1 || !strings.Contains(words(n[0]), "set by an administrator") || len(all(n[0], "class", "finding warning")) != 1 {
		t.Errorf("after setting: %d %s", p.status, p.one("now"))
	}
	if n := all(p.Node, "id", "stored-findings"); len(n) != 1 || len(all(n[0], "class", "finding default")) != 1 {
		t.Errorf("stored beside it: %s", p.one("stored"))
	}
}

// What was not found is said as such, and never that the call was good.
//
// Requirements: 006/FR-014, 006/FR-024, 006/FR-025
func TestDiagnosticsSayWhatWasEvaluated(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	page := func(name string) seen { return s.see("/calls/"+s.Calls[name][0].String(), cookie) }
	p := page("basic-call")
	if text := p.one("diagnostics"); !strings.Contains(text, "There are no findings.") || !strings.Contains(p.one("not-evaluated"), "Expected early media missing: not enabled for this call, its node or its trunks") || len(p.one("not-met")) == 0 {
		t.Errorf("%s", text)
	}
	// Each reference leads to a place that exists.
	seenKinds := map[string]bool{}
	for name, ids := range s.Calls {
		p := s.see("/calls/"+ids[0].String(), cookie)
		var d api.CallDetail
		for _, a := range p.with("href") {
			for _, kind := range []string{"data-message", "data-stream", "data-from"} {
				v, ok := attr(a, kind)
				if !ok {
					continue
				}
				seenKinds[kind] = true
				if kind == "data-message" && d.Messages == nil {
					d = s.detail(secret, ids[0].String())
				}
				switch kind {
				case "data-message":
					if !slices.ContainsFunc(d.Messages, func(m api.Message) bool { return s.plain(m.Seq) == v }) {
						t.Errorf("%s: message %s", name, v)
					}
				case "data-stream":
					if !has(p, "stream-"+v) {
						t.Errorf("%s: stream %s", name, v)
					}
				case "data-from":
					if !has(p, "over-time") {
						t.Errorf("%s: no time", name)
					}
				}
			}
		}
	}
	if !seenKinds["data-message"] || !seenKinds["data-stream"] {
		t.Errorf("only %v", seenKinds)
	}
	p = s.see("/calls/"+s.Calls["basic-call"][0].String()+"/analysis?profile=nothing", cookie)
	if p.status != http.StatusNotFound || !strings.Contains(p.body, "AZ-1504") {
		t.Errorf("a profile that does not exist: %d", p.status)
	}
	// The series of each stream, as the API has them.
	id := s.Calls["two-points-loss-between"][0].String()
	var a api.Analysis
	s.get(secret, "/calls/"+id+"/analysis", &a)
	p = s.see("/calls/"+id, cookie)
	if len(a.Series) == 0 {
		t.Fatal("no series")
	}
	for _, x := range a.Series {
		if got := len(p.table("series-" + s.plain(x.Flow))); got != len(x.Packets) {
			t.Errorf("stream %d: %d steps, want %d", x.Flow, got, len(x.Packets))
		}
	}
}
