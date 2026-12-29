// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/csv"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

// Who opened a call, from the call.
//
// Requirements: 008/FR-025
func TestWhoOpenedACall(t *testing.T) {
	s := withCalls(t)
	ann := s.enter(s.Person("ann", accounts.Limits{}, accounts.RoleAdmin))
	bea := s.enter(s.Person("bea", accounts.Limits{}, accounts.RoleOperator))
	var id string
	for _, l := range s.Calls {
		id = l[0].String()
		break
	}
	if r := s.do(asked{path: "/calls/" + id + "/raw?visit=00112233445566778899aabbccddeeff", cookie: bea}); r.StatusCode != http.StatusOK {
		t.Fatal(r.StatusCode)
	}
	if page := s.see("/calls/"+id, bea); has(page, "opened") {
		t.Error("who may not read the audit has the link")
	}
	link := s.see("/calls/"+id, ann).href("opened")
	page := s.follow(link, ann)
	rows := page.one("records")
	if page.status != http.StatusOK || page.one("count") != "3 records" || !strings.Contains(rows, "bea") || !strings.Contains(rows, "Call opened") || strings.Contains(rows, "Audit read") || !strings.Contains(rows, "Messages of a call read") || !strings.Contains(rows, "192.0.2.1") || !strings.Contains(rows, id) {
		t.Errorf("%d %q %q", page.status, page.one("count"), rows)
	}
	for _, who := range []string{bea, ""} {
		for _, path := range []string{"/audit", "/audit/export?from=2020-01-01"} {
			if r := s.do(asked{path: path, cookie: who}); r.StatusCode == http.StatusOK {
				t.Errorf("%s is open: %d", path, r.StatusCode)
			}
		}
	}
}

// Requirements: 008/FR-025, 008/FR-012
func TestAuditPage(t *testing.T) {
	s := open(t)
	ann := s.enter(s.Person("ann", accounts.Limits{}, accounts.RoleAdmin))
	hostile := `<img src=x onerror=alert(1)> "&'`
	now := s.Clock.Now()
	who := s.Person("carl", accounts.Limits{}, accounts.RoleViewer)
	for i, r := range []admin.Record{
		{Action: admin.ActionUserChange, Actor: state.Actor{Kind: state.ActorUser, ID: "0011", User: hostile, From: hostile, Client: hostile, Token: "t0"}, Target: who.ID, Changes: []string{"name: " + hostile + " -> carl"}},
		{Action: admin.ActionStorageRestore, Actor: state.Actor{User: "root"}, Target: "backup-1"},
		{Action: "from.a.later.version", Actor: state.Actor{Kind: state.ActorToken, ID: "t1", User: "dashboard"}, Target: "x"},
	} {
		r.At, r.Result = now.Add(time.Duration(i-10)*time.Minute), admin.ResultOK
		if err := s.Audit.Write(r); err != nil {
			t.Fatal(err)
		}
	}
	page := s.follow("/audit?last=1h", ann)
	rows := page.one("records")
	if page.status != http.StatusOK || strings.Contains(page.body, "<img src=x") {
		t.Fatalf("%d", page.status)
	}
	for _, want := range []string{hostile, "carl", "Account changed", "Command on the server", "Backup restored", "from.a.later.version", "API token", "With the token t0", "Signed in"} {
		if !strings.Contains(rows, want) {
			t.Errorf("no %q in %q", want, rows)
		}
	}
	s.Until("the records are verified", func() bool { return s.Verifier.Last() != nil })
	if page = s.follow("/audit?last=1h&object=backup&record=administrative", ann); page.one("count") != "1 record" || !strings.Contains(page.one("chain"), "No record was changed") || page.value("object") != "backup" {
		t.Errorf("%q, %q", page.one("count"), page.one("chain"))
	}
	if page = s.follow("/audit?last=1h&action=from.a.later.version", ann); page.one("count") != "1 record" {
		t.Errorf("%q", page.one("count"))
	}
	if page = s.follow("/audit?last=1h&user=nobody", ann); !strings.Contains(page.body, "There are no records") {
		t.Errorf("%s", page.body)
	}

	// Pages, each once.
	for i := range 120 {
		if err := s.Audit.Write(admin.Record{At: now.Add(-time.Hour), Action: admin.ActionAgentRevoke, Actor: state.Actor{User: "root"}, Target: "edge-" + s.plain(i), Result: admin.ResultRefused, Code: "AZ-1102"}); err != nil {
			t.Fatal(err)
		}
	}
	first := s.follow("/audit?last=6h&action=agent_revoke", ann)
	second := s.follow(first.href("next"), ann)
	third := s.follow(second.href("next"), ann)
	for i, p := range []seen{first, second, third} {
		if n := strings.Count(p.body, `data-action="agent_revoke"`); n != []int{50, 50, 20}[i] || !strings.Contains(p.one("records"), "AZ-1102") {
			t.Errorf("page %d has %d", i+1, n)
		}
	}
	if has(third, "next") || !strings.Contains(third.one("records"), "edge-0") || strings.Contains(first.one("records"), "edge-69") {
		t.Error("the pages do not follow")
	}

	// What it shows is what is exported.
	r := s.do(asked{path: first.href("csv"), cookie: ann})
	list, err := csv.NewReader(strings.NewReader(text(r))).ReadAll()
	if err != nil || len(list) != 121 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/csv") || !strings.HasPrefix(r.Header.Get("Content-Disposition"), `attachment; filename="aztarn-audit-`) {
		t.Errorf("%d rows, %v, %v", len(list), err, r.Header)
	}
	if r := s.do(asked{path: first.href("json"), cookie: ann}); r.StatusCode != http.StatusOK || strings.Count(text(r), `"agent_revoke"`) != 120 {
		t.Errorf("%d", r.StatusCode)
	}
	if n := strings.Count(s.audit(), `"audit.export"`); n != 2 {
		t.Errorf("%d records of two exports", n)
	}
	n := len(s.records())
	s.follow(first.href("next"), ann)
	if got := s.records()[n:]; len(got) != 0 { // once per search and not per page
		t.Errorf("%+v", got)
	}

	// Refusals are explained, and one of a change from outside shows.
	for path, want := range map[string]string{"/audit?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z": "AZ-1304", "/audit?from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z&cursor=x": "AZ-1306"} {
		if page := s.see(path, ann); page.status < 400 || !strings.Contains(page.one("why"), want) {
			t.Errorf("%s: %d %q", path, page.status, page.one("why"))
		}
	}
	file := filepath.Join(s.Config().State.Dir, admin.AuditDir, "audit-0001.jsonl")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(b), "backup-1", "backup-2", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Verifier.Check()
	if page = s.follow("/audit?last=1h", ann); !strings.Contains(page.one("chain"), "audit-0001.jsonl:") {
		t.Errorf("%q", page.one("chain"))
	}
}

// Everything that a record can say has a text.
//
// Requirements: 008/FR-025
func TestAuditTexts(t *testing.T) {
	s := open(t)
	_, secret := s.Token("auditor", []access.Permission{access.ViewAudit})
	cookie := s.signIn(secret, false)
	page := s.follow("/audit?last=1h", cookie)
	for _, a := range []accesslog.Action{accesslog.Search, accesslog.CallReadRaw, accesslog.AccessDenied, accesslog.SessionEnd, accesslog.AuditSearch, accesslog.RecordsExpired} {
		if !strings.Contains(page.body, `value="`+string(a)+`"`) {
			t.Errorf("%s cannot be chosen", a)
		}
	}
	if !strings.Contains(page.body, `href="/audit"`) || strings.Contains(page.body, `href="/users"`) || strings.Contains(page.body, `href="/search"`) {
		t.Error("the navigation is not that of who only reads the audit")
	}
	for _, x := range []string{"&", "?"} {
		if r := s.do(asked{path: "/audit/export" + x + url.Values{"from": {"2026-01-01"}, "format": {"xlsx"}}.Encode(), cookie: cookie}); r.StatusCode < 400 {
			t.Errorf("%d", r.StatusCode)
		}
	}
}
