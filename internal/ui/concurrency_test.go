// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// Requirements: 006/FR-019, 006/FR-033, 006/FR-034, 006/FR-037
func TestConcurrencyPage(t *testing.T) {
	s := withCalls(t)
	s.trunks("carrier-a", "carrier-b")
	_, secret := s.Token("operator", nil)
	cookie := s.signIn(secret, false)

	// Three calls in progress now, one of them with a finding.
	a, b := &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a"}, &quality.Presence{Node: "edge-b", TrunkIn: "carrier-a", TrunkOut: "carrier-b", Finding: true}
	for _, p := range []*quality.Presence{a, a, b} {
		s.Quality.Moved(nil, p)
	}
	s.Clock.Forward(time.Second)
	most := func(x seen, group string) string {
		t.Helper()
		for _, c := range all(x.Node, "data-group", group) {
			for _, n := range (seen{Node: c}).with("data-max") {
				v, _ := attr(n, "data-max")
				return v
			}
		}
		return "none"
	}
	for _, step := range []string{"", "&step=1m", "&step=15m", "&step=1h"} {
		x := s.see("/concurrency?last=6h"+step, cookie)
		if x.status != http.StatusOK || most(x, "") != "3" {
			t.Fatalf("%q: %d, the most is %s", step, x.status, most(x, ""))
		}
		if got := x.one("concurrent"); !strings.Contains(got, "no data") || !strings.Contains(got, "observed in part") {
			t.Errorf("%q: before the start there is no data: %q", step, got)
		}
		if len(all(x.Node, "class", "unobserved")) == 0 || len(all(x.Node, "class", "value")) == 0 || len(all(x.Node, "class", "found")) == 0 {
			t.Errorf("%q: a line is missing", step)
		}
	}
	x := s.see("/concurrency?by=trunk&last=1h", cookie)
	if most(x, "carrier-a") != "3" || most(x, "carrier-b") != "1" || !strings.Contains(x.body, "Label of carrier-b") || !strings.Contains(x.body, "in progress in both") {
		t.Errorf("by trunk: %s and %s", most(x, "carrier-a"), most(x, "carrier-b"))
	}
	if x = s.see("/concurrency?by=node&last=1h", cookie); most(x, "edge-a") != "2" || most(x, "edge-b") != "1" {
		t.Errorf("by node: %s and %s", most(x, "edge-a"), most(x, "edge-b"))
	}
	if x = s.see("/concurrency?trunk=carrier-b&last=1h", cookie); x.one("concurrency-title") != "Label of carrier-b" || most(x, "") != "1" {
		t.Errorf("one trunk: %q, %s", x.one("concurrency-title"), most(x, ""))
	}
	// From the quality views.
	for _, path := range []string{"/quality", "/quality/trend?trunk=carrier-a"} {
		l := links(all(s.see(path, cookie).Node, "id", "concurrency")[0].Parent)
		found := false
		for _, to := range l {
			if strings.HasPrefix(to, "/concurrency?") {
				if found = true; s.see(to, cookie).status != http.StatusOK {
					t.Errorf("%s leads to %s", path, to)
				}
			}
		}
		if !found {
			t.Errorf("%s does not lead to the calls in progress: %q", path, l)
		}
	}
	for _, path := range []string{"by=destination", "by=trunk&node=edge-a", "trunk=", "trunk=a&node=b", "step=2m", "compare=2", "last=x", "cursor=x"} {
		if x := s.see("/concurrency?"+path, cookie); x.status != http.StatusBadRequest || x.one("why") == "" {
			t.Errorf("%s: %d", path, x.status)
		}
	}

	// Limited to a node it is exact, and to two it says that it can be less.
	limited := func(nodes ...string) string {
		_, only := s.Token("limited "+strings.Join(nodes, " "), []access.Permission{access.ViewCalls}, nodes...)
		return s.signIn(only, false)
	}
	if x = s.see("/concurrency?last=1h", limited("edge-a")); most(x, "") != "2" || len(all(x.Node, "id", "at-most")) != 0 {
		t.Errorf("limited to a node: %s", most(x, ""))
	}
	if x = s.see("/concurrency?last=1h", limited("edge-a", "edge-b")); most(x, "") != "3" || len(all(x.Node, "id", "at-most")) != 1 || !strings.Contains(x.one("concurrent"), "at most 3") {
		t.Errorf("limited to two: %s", most(x, ""))
	}
}
