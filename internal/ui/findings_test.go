// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
)

// follow opens where an address leads.
func (s *site) follow(path, cookie string) seen {
	s.t.Helper()
	for range 3 {
		res := s.do(asked{path: path, cookie: cookie})
		if res.StatusCode != http.StatusSeeOther {
			return s.see(path, cookie)
		}
		path = res.Header.Get("Location")
	}
	s.t.Fatal("it leads nowhere")
	return seen{}
}

func (x seen) listed(call string) string {
	for _, n := range all(x.Node, "data-row", call) {
		return words(n)
	}
	return ""
}

// Requirements: 006/FR-015, 006/FR-033, 006/FR-034, 006/FR-037
func TestFindingsPage(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("reviewer", []access.Permission{access.ViewCalls, access.Acknowledge})
	cookie := s.signIn(secret, false)
	_, only := s.Token("reader", []access.Permission{access.ViewCalls})
	reader := s.signIn(only, false)
	call := s.Calls["two-points-loss-between"][0].String()
	const path = "/findings?last=7d"

	count := func() (out []accesslog.Record) {
		for _, r := range s.records() {
			if r.Action == accesslog.Search {
				out = append(out, r)
			}
		}
		return out
	}
	n := len(count())
	x := s.follow(path, reader)
	if got := x.listed(call); !strings.Contains(got, "Info Packet loss") || !strings.Contains(got, "threshold 3% (default)") || !strings.Contains(got, "Pending") {
		t.Fatalf("%d: %q", x.status, got)
	}
	if got := count(); len(got) != n+2 || got[n].Object == nil || got[n].Object.State != "pending" {
		t.Errorf("records: %+v", got[n:])
	}
	if x.listed(s.Calls["basic-call"][0].String()) != "" {
		t.Error("a call without findings is in the list")
	}
	detail := s.see("/calls/"+call, reader)
	if strings.Contains(detail.body, "/acknowledge") || strings.Contains(detail.body, "/suppressions") {
		t.Error("who may only look has the forms")
	}

	form := url.Values{"rule": {"media.loss"}, "state": {"acknowledged"}, "note": {"seen,\r\nwaiting for the operator"}}
	if x, _ := s.send("/calls/"+call+"/acknowledge", reader, form); x.status != http.StatusForbidden {
		t.Errorf("without the permission: %d", x.status)
	}
	if x, to := s.send("/calls/"+call+"/acknowledge", cookie, form); x.status != http.StatusSeeOther || to != "/calls/"+call+"#diagnostics" {
		t.Fatalf("%d %s %s", x.status, to, x.one("why"))
	}
	if got := s.follow(path, reader).listed(call); strings.Contains(got, "Packet loss") && !strings.Contains(got, "Pending") {
		t.Errorf("still pending: %q", got)
	}
	if got := s.follow(path+"&state=acknowledged", reader).listed(call); !strings.Contains(got, "Acknowledged by reviewer") || !strings.Contains(got, "waiting for the operator") {
		t.Errorf("acknowledged: %q", got)
	}
	if got := s.see("/calls/"+call, reader).one("findings"); !strings.Contains(got, "Acknowledged by reviewer") {
		t.Errorf("the panel does not say who: %q", got)
	}
	form.Set("state", "pending")
	if x, _ := s.send("/calls/"+call+"/acknowledge", cookie, form); x.status != http.StatusSeeOther {
		t.Errorf("undo: %d", x.status)
	}
	if got := s.follow(path, reader).listed(call); !strings.Contains(got, "Pending") {
		t.Errorf("after the undo: %q", got)
	}
	form.Set("state", "other")
	if x, _ := s.send("/calls/"+call+"/acknowledge", cookie, form); x.status != http.StatusBadRequest {
		t.Errorf("another state: %d", x.status)
	}

	// The conditions are those of the search, with the mistake marked.
	if x := s.follow(path+"&rule=media.other", reader); x.status != http.StatusBadRequest || x.one("why") == "" {
		t.Errorf("another rule: %d", x.status)
	}
	if x := s.follow(path+"&q="+url.QueryEscape("cde:486"), reader); x.status != http.StatusBadRequest || x.one("mistake") != "cde" {
		t.Errorf("a mistake: %d %q", x.status, x.one("mistake"))
	}
	if x := s.follow(path+"&rule=media.one-way&severity=critical&state=all", reader); x.status != http.StatusOK || x.listed(call) != "" {
		t.Errorf("another rule and severity: %d", x.status)
	}
}

// Requirements: 006/FR-015, 006/FR-016, 006/FR-033, 006/FR-037
func TestSuppressionForms(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("rules", []access.Permission{access.ViewCalls, access.ManageRules})
	cookie := s.signIn(secret, false)
	_, only := s.Token("reader", []access.Permission{access.ViewCalls})
	reader := s.signIn(only, false)
	call := s.Calls["two-points-loss-between"][0].String()

	if got := s.see("/calls/"+call, cookie); !has(got, "suppress-form-media.loss") {
		t.Error("the panel has no form")
	}
	form := url.Values{"rule": {"media.loss"}, "scope": {"node:edge-a"}, "for": {"7d"}, "from": {""}, "reason": {"maintenance"}}
	n := len(s.audited())
	page := s.save("/suppressions", cookie, form)
	if got := page.one("suppressions"); !strings.Contains(got, "Packet lossthe node edge-aactive") || !strings.Contains(got, "maintenancerules") {
		t.Errorf("the list has %q", got)
	}
	if got := page.ruleRow("rule", "media.loss", ""); !strings.Contains(got, "Suppressed for the node edge-a, by rules until") {
		t.Errorf("the rule does not say it: %q", got)
	}
	if r := s.audited(); len(r) != n+1 || r[n].Action != admin.ActionSuppressionCreate {
		t.Errorf("audited: %+v", r[n:])
	}
	list := s.see("/rules", reader)
	if strings.Contains(list.one("suppressions"), "End now") || !strings.Contains(list.one("suppressions"), "maintenance") {
		t.Errorf("a reader has %q", list.one("suppressions"))
	}

	// One that is planned, in the time of the person.
	form.Set("from", s.Clock.Now().Add(48*time.Hour).UTC().Format("2006-01-02T15:04"))
	form.Set("scope", "")
	if got := s.save("/suppressions", cookie, form).one("suppressions"); !strings.Contains(got, "Packet lossthe whole installationplanned") {
		t.Errorf("planned: %q", got)
	}

	// What is refused stays in the form.
	wrong := url.Values{"rule": {"media.loss"}, "scope": {"trunk:none"}, "for": {"30d"}, "reason": {"kept"}}
	x, _ := s.send("/suppressions", cookie, wrong)
	if x.status != http.StatusBadRequest || !strings.Contains(x.one("why"), "trunk") || x.one("suppress-reason") != "kept" {
		t.Errorf("%d %q %q", x.status, x.one("why"), x.one("suppress-reason"))
	}
	for name, form := range map[string]url.Values{
		"scope": {"rule": {"media.loss"}, "scope": {"profile:x"}, "for": {"1h"}}, "for": {"rule": {"media.loss"}, "for": {"long"}}, "from": {"rule": {"media.loss"}, "for": {"1h"}, "from": {"soon"}},
	} {
		if x, _ := s.send("/suppressions", cookie, form); x.status != http.StatusBadRequest {
			t.Errorf("%s: %d", name, x.status)
		}
	}
	if x, _ := s.send("/suppressions", reader, form); x.status != http.StatusForbidden {
		t.Errorf("a reader: %d", x.status)
	}

	for _, row := range page.with("data-suppression") {
		id, _ := attr(row, "data-suppression")
		if x, _ := s.send("/suppressions/"+id+"/end", cookie, nil); x.status != http.StatusSeeOther {
			t.Fatalf("end: %d", x.status)
		}
		if got := s.see("/rules", cookie).one("suppressions"); !strings.Contains(got, "ended by a person") {
			t.Errorf("after the end: %q", got)
		}
		if x, _ := s.send("/suppressions/"+id+"/end", cookie, nil); x.status == http.StatusSeeOther {
			t.Error("ended twice")
		}
	}
}
