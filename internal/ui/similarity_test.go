// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/correlation"
)

// The weights can be written, proposed and taken back, and a proposal alone
// changes nothing.
//
// Requirements: 007/FR-003, 007/FR-007
func TestSimilarityPage(t *testing.T) {
	const page = "/correlation/similarity"
	s := open(t)
	_, secret := s.Token("correlation", []access.Permission{access.ViewCalls, access.ManageCorrelation})
	cookie := s.signIn(secret, false)
	_, only := s.Token("calls", []access.Permission{access.ViewCalls})
	other := s.signIn(only, false)
	if x := s.see(page, other); x.status != http.StatusForbidden {
		t.Errorf("without the permission: %d", x.status)
	}
	if x, _ := s.send(page, other, url.Values{"version": {"0"}, "do": {"initial"}}); x.status != http.StatusForbidden {
		t.Errorf("without the permission it changes: %d", x.status)
	}
	form := func(do string, weights ...int) url.Values {
		v := url.Values{"version": {s.version()}, "do": {do}}
		for i, w := range weights {
			v.Set("weight_"+correlation.SignalNames[i], strconv.Itoa(w))
		}
		return v
	}
	use := func() correlation.Similarity { return s.Definitions.Current().Correlation().Similarity }
	first := correlation.Defaults().Similarity

	x := s.see(page, cookie)
	if x.status != http.StatusOK || x.one("similarity-off") == "" || x.field("weight_numbers") != "25" || x.field("weight_silences") != "10" || strings.Count(x.body, "data-version=") != 1 {
		t.Fatalf("%d %s", x.status, x.body)
	}
	s.save(page, cookie, form("save", first.Weights[:]...))
	if s.Definitions.Current().Document().Correlation.Similarity.Weights != nil {
		t.Error("the weights of the product were written")
	}
	x = s.save(page, cookie, form("save", 5, 15, 10, 15, 20, 5, 0))
	if use().Weights != (correlation.Weights{5, 15, 10, 15, 20, 5, 0}) || x.field("weight_numbers") != "5" || strings.Count(x.body, "data-version=") != 2 {
		t.Errorf("%+v", use())
	}
	for _, weights := range [][]int{{0, 0, 0, 0, 0, 0, 0}, {101, 1, 1, 1, 1, 1, 1}, {1, 1}} {
		if x, _ := s.send(page, cookie, form("save", weights...)); x.status != http.StatusBadRequest || x.one("not-accepted") == "" {
			t.Errorf("%v: %d", weights, x.status)
		}
	}
	if x, _ := s.send(page, cookie, form("something")); x.status != http.StatusBadRequest {
		t.Errorf("something: %d", x.status)
	}

	// Without enough links there is no proposal.
	x, _ = s.send(page, cookie, form("propose"))
	if x.status != http.StatusConflict || !strings.Contains(x.one("why"), "AZ-1603") || x.one("proposal") != "" {
		t.Errorf("%d %q", x.status, x.one("why"))
	}
	s.save(page, cookie, form("initial"))
	s.Reviewed(s.Clock.Now(), 80, 60)
	s.Clock.Forward(time.Minute)
	version := s.version()
	x, _ = s.send(page, cookie, form("propose"))
	if x.status != http.StatusOK || !strings.Contains(x.one("measured"), "80 confirmed and 60 rejected") || !strings.Contains(x.one("proposal"), "100%") || s.version() != version {
		t.Fatalf("%d %q %q", x.status, x.one("measured"), x.one("proposal"))
	}

	// It is applied with the values that were shown, and taken back.
	before := use()
	apply := form("save")
	for _, field := range append([]string{"threshold"}, weightFields()...) {
		apply.Set(field, x.inside("recalibration", field))
	}
	x = s.save(page, cookie, apply)
	if use() == before || use().Margin != before.Margin {
		t.Errorf("nothing changed: %+v", use())
	}
	x, _ = s.send(page, cookie, form("propose"))
	if x.one("same") == "" {
		t.Errorf("the proposal moves: %s", x.one("proposal"))
	}
	v := form("earlier")
	v.Set("earlier", version)
	s.save(page, cookie, v)
	if use() != before {
		t.Errorf("the earlier values: %+v, want %+v", use(), before)
	}
	v = form("earlier")
	v.Set("earlier", "999")
	if x, _ := s.send(page, cookie, v); x.status != http.StatusPreconditionFailed {
		t.Errorf("values that nobody used: %d", x.status)
	}
	s.save(page, cookie, form("initial"))
	if l := s.Definitions.Current().Document().Correlation.Similarity; use() != first || l.Weights != nil || l.Threshold != nil || len(l.Previous) != 4 {
		t.Errorf("the initial values: %+v", l)
	}
}

func weightFields() (out []string) {
	for _, n := range correlation.SignalNames {
		out = append(out, "weight_"+n)
	}
	return out
}

// inside is the value of a field of one form.
func (x seen) inside(form, name string) string {
	for _, f := range all(x.Node, "id", form) {
		for _, n := range all(f, "name", name) {
			for _, a := range n.Attr {
				if a.Key == "value" {
					return a.Val
				}
			}
		}
	}
	return ""
}
