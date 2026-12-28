// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// Requirements: 007/FR-006, 007/FR-022, 007/FR-027
func TestReviewOfLinks(t *testing.T) {
	s := open(t)
	at := s.Clock.Now()
	legs := append(webrig.Transferred("moved"), webrig.Recorder("moved"))
	ids := s.PlayLegs(at, legs)
	_, secret := s.Token("ana", []access.Permission{access.ViewCalls, access.ManageCorrelation})
	_, only := s.Token("reader", []access.Permission{access.ViewCalls})
	ana, reader := s.signIn(secret, false), s.signIn(only, false)
	first, last := "/calls/"+ids[2], "/calls/"+ids[3]
	action := first + "/links/" + ids[3]
	if x := s.see(first, ana); strings.Contains(x.body, "/links/") {
		t.Error("the link of a call in progress can be reviewed")
	}
	if x, _ := s.send("/calls/"+ids[0]+"/links/"+ids[1], ana, url.Values{"state": {"rejected"}}); x.status != http.StatusConflict {
		t.Errorf("in progress: %d", x.status)
	}
	s.EndLegs(at, legs)
	s.Resembles(at, ids[2], ids[3], 82)

	list := func(params, cookie string) string {
		t.Helper()
		return strings.Join(strings.Fields(s.follow("/correlation?last=7d&"+params, cookie).listed(ids[2]+" "+ids[3])), " ")
	}
	n := len(s.records())
	got := list("", reader)
	for _, want := range []string{"Probable, 82%", "Similarity. Score 82%, next candidate 41%", legs[2].To, legs[3].To, "Both legs in one flow"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, "Review") {
		t.Errorf("who may only look can review: %q", got)
	}
	// follow reads the page twice.
	if r := s.records()[n:]; len(r) != 2 || r[0].Action != accesslog.Search || r[0].Object.State != "pending" {
		t.Errorf("%+v", r)
	}
	if got := list("", ana); !strings.Contains(got, "Review this link") {
		t.Errorf("%q", got)
	}
	for params, there := range map[string]bool{"below=80": false, "below=83": true, "method=similarity": true, "method=header": false, "state=rejected": false, "state=all": true} {
		if got := list(params, reader); (got != "") != there {
			t.Errorf("%s: %q", params, got)
		}
	}

	if x, _ := s.send(action, reader, url.Values{"state": {"rejected"}}); x.status != http.StatusForbidden {
		t.Errorf("without the permission: %d", x.status)
	}
	next := "/correlation?state=all"
	if x, to := s.send(action, ana, url.Values{"state": {"confirmed"}, "note": {"the same\r\ncaller"}, "next": {next}}); x.status != http.StatusSeeOther || to != next {
		t.Fatalf("%d %q", x.status, to)
	}
	if got := list("state=confirmed", reader); !strings.Contains(got, "confirmed by a person") || !strings.Contains(got, "By ana, ") || !strings.Contains(got, "the same caller") || !strings.Contains(got, "82%") {
		t.Errorf("confirmed: %q", got)
	}
	if list("", reader) != "" {
		t.Error("it still waits for a review")
	}
	if x, to := s.send(action, ana, url.Values{"state": {"rejected"}, "next": {"https://example.net/"}}); x.status != http.StatusSeeOther || to != first+"#legs" {
		t.Fatalf("%d %q", x.status, to)
	}
	x := s.see(first, reader)
	if rows := x.table("legs-title"); len(rows) != 3 || !strings.Contains(x.one("rejected"), "rejected by a person") || !strings.Contains(x.one("rejected"), "By ana, ") {
		t.Errorf("%q %q", rows, x.one("rejected"))
	}
	if x = s.see(last, ana); len(x.table("legs-title")) != 0 || !strings.Contains(x.body, "Linked legs: none") || !strings.Contains(x.one("rejected"), "Undo the review") {
		t.Errorf("alone: %q", x.one("rejected"))
	}
	if x, _ := s.send(last+"/links/"+ids[2], ana, url.Values{"state": {"automatic"}}); x.status != http.StatusSeeOther {
		t.Errorf("%d", x.status)
	}
	if rows := s.see(last, reader).table("legs-title"); len(rows) != 4 {
		t.Errorf("undone: %q", rows)
	}

	if x, _ := s.send(action, ana, url.Values{"state": {"x"}}); x.status != http.StatusBadRequest {
		t.Errorf("%d", x.status)
	}
	if x, _ := s.send("/calls/"+ids[0]+"/links/"+ids[3], ana, url.Values{"state": {"confirmed"}}); x.status != http.StatusNotFound || !strings.Contains(x.body, "AZ-1601") {
		t.Errorf("not linked: %d", x.status)
	}
	for path, status := range map[string]int{"/correlation?below=x": 400, "/correlation?state=x&last=1h": 400, "/correlation?last=x": 400, "/correlation?last=1h&cursor=x": 303} {
		if x := s.see(path, reader); x.status != status && s.follow(path, reader).status != status {
			t.Errorf("%s: %d", path, x.status)
		}
	}
}
