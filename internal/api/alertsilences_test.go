// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 009/FR-004, 009/FR-023, 009/FR-024
func TestSilenceEndpoints(t *testing.T) {
	r := withAlerts(t)
	r.who["night"] = &access.Identity{Kind: access.KindUser, ID: "night", Name: "night", Permissions: []access.Permission{access.ViewCalls, access.SilenceAlerts}, Scope: limitedTo(t, "edge-a")}
	made := got[AlertRuleChanged](r.rig, r.send("POST", "/alerts/rules", "all", body(offsetRule, 0)), 201)
	r.offset("edge-a", 900)
	r.offset("edge-b", 900)
	r.pass(3 * time.Minute)
	until := r.clk.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	send := func(who, fields string) asked {
		return r.send("POST", "/alerts/silences", who, `{"ends_at":"`+until+`","reason":"The clock is replaced."`+fields+`}`)
	}
	r.failed(r.do(send("reader", `,"everything":true`)), 403, errcode.APIPermissionMissing)
	r.failed(r.do(send("all", "")), 400, errcode.SilenceInvalid)
	for _, f := range []string{`"rules":["0123456789abcdef"]`, `"trunks":["gone"]`, `"nodes":["gone"]`, `"tenants":["gone"]`} {
		if e := r.failed(r.do(send("all", ","+f)), 400, errcode.SilenceInvalid); !strings.Contains(e.Message, "there is no") {
			t.Errorf("%s: %s", f, e.Message)
		}
	}
	// Whoever has limits silences something of theirs, and learns nothing of
	// the rest.
	for _, f := range []string{"", `,"everything":true`, `,"nodes":["edge-a","edge-b"]`, `,"nodes":["gone"]`, `,"rules":["` + made.Rule.ID + `"]`} {
		if e := r.failed(r.do(send("night", f)), 400, errcode.SilenceInvalid); !strings.Contains(e.Message, "that you can see") {
			t.Errorf("%s: %s", f, e.Message)
		}
	}
	r.audit.records = nil
	mine := got[AlertSilence](r.rig, send("night", `,"nodes":["edge-a"],"rules":["`+made.Rule.ID+`"]`), 201)
	if mine.State != "active" || !mine.Complete || *mine.CreatedBy != "night" || *mine.Rules[0].Name != "clocks" || mine.MinimumSeverity != nil || mine.EndedAt != nil {
		t.Errorf("%+v", mine)
	}
	if rec := r.audit.records; len(rec) != 1 || rec[0].Action != admin.ActionSilenceCreate || rec[0].Target != mine.ID || rec[0].Actor.User != "night" || !slices.Contains(rec[0].Changes, "nodes: edge-a") || !slices.Contains(rec[0].Changes, "reason: The clock is replaced.") {
		t.Errorf("audit: %+v", rec)
	}
	x := got[ActiveAlerts](r.rig, asked{path: "/alerts/active?node=edge-a", token: "night"}, 200)
	if x.HighestSeverity != nil || x.Alerts[0].State != "silenced" || *x.Alerts[0].Silence != mine.ID {
		t.Errorf("%+v", x)
	}
	other := got[AlertSilence](r.rig, send("all", `,"nodes":["edge-b"]`), 201)
	both := got[AlertSilence](r.rig, send("all", `,"nodes":["edge-a","edge-b"]`), 201)
	later := got[AlertSilence](r.rig, send("all", `,"everything":true,"minimum_severity":"critical","starts_at":"`+r.clk.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"`), 201)
	if later.State != "planned" || *later.MinimumSeverity != "critical" {
		t.Errorf("%+v", later)
	}
	if l := got[AlertSilences](r.rig, asked{path: "/alerts/silences", token: "all"}, 200).Silences; len(l) != 4 || l[0].ID != later.ID {
		t.Errorf("%+v", l)
	}
	w := r.do(asked{path: "/alerts/silences", token: "night"})
	if strings.Contains(w.Body.String(), "edge-b") || strings.Contains(w.Body.String(), "everything\",") {
		t.Error(w.Body)
	}
	l := got[AlertSilences](r.rig, asked{path: "/alerts/silences", token: "night"}, 200).Silences
	if len(l) != 3 {
		t.Fatalf("%+v", l)
	}
	for _, s := range l {
		if whole := s.ID == mine.ID; s.Complete != whole || (s.Reason != nil) != whole || (s.CreatedBy != nil) != whole {
			t.Errorf("%+v", s)
		}
	}
	end := func(who, id string) asked { return r.send("POST", "/alerts/silences/"+id+"/end", who, "") }
	r.failed(r.do(end("night", other.ID)), 404, errcode.AlertNotFound)
	r.failed(r.do(end("night", both.ID)), 403, errcode.APINotForNodeTokens)
	r.failed(r.do(end("all", "gone")), 404, errcode.AlertNotFound)
	if s := got[AlertSilence](r.rig, end("night", mine.ID), 200); s.State != "ended" || s.EndedAt == nil || *s.EndedBy != "night" {
		t.Errorf("%+v", s)
	}
	r.failed(r.do(end("night", mine.ID)), 409, errcode.SilenceEnded)
	if last := r.audit.records[len(r.audit.records)-1]; last.Action != admin.ActionSilenceEnd || last.Target != mine.ID {
		t.Errorf("audit: %+v", last)
	}
}

// Requirements: 009/FR-004, 009/FR-023, 009/FR-028
func TestAlertHistoryEndpoint(t *testing.T) {
	r := withAlerts(t)
	for i := range 5 {
		end := r.clk.Now().Add(-time.Duration(i+1) * time.Hour).UTC()
		a := alerts.Alert{
			ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i), Rule: "0011223344556677", RuleName: "clocks", Type: definitions.AlertClockOffset, Basis: definitions.BasisState, State: alerts.StateEnded, Severity: "warning", HighestSeverity: "critical",
			Object: alerts.Object{Kind: definitions.ByNode, Name: []string{"edge-a", "edge-b"}[i%2]}, StartedAt: end.Add(-time.Hour), ConditionSince: end.Add(-time.Hour), EndedAt: &end, EndReason: alerts.EndRecovered,
			Deliveries: []alerts.Delivery{{Destination: "chat", Change: 1, Event: "started", At: end, Result: "delivered", Attempts: 1}},
		}
		if err := r.history.Keep([]alerts.Alert{a}); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(who, q string) AlertHistory {
		return got[AlertHistory](r.rig, asked{path: "/alerts/history" + q, token: who}, 200)
	}
	r.records = nil
	x := ask("all", "?limit=2")
	if len(x.Alerts) != 2 || x.Next == nil || !strings.HasSuffix(x.Alerts[0].ID, "0") || x.Alerts[0].HighestSeverity != "critical" || *x.Alerts[0].Reason != "recovered" || x.Alerts[0].State != "ended" || x.To.Sub(x.From) != DefaultHistoryRange {
		t.Errorf("%+v", x)
	}
	r.clk.Advance(time.Hour)
	y := ask("all", "?limit=2&cursor="+*x.Next)
	z := ask("all", "?limit=2&cursor="+*y.Next)
	if len(y.Alerts) != 2 || !strings.HasSuffix(y.Alerts[0].ID, "2") || !y.To.Equal(x.To) || len(z.Alerts) != 1 || z.Next != nil {
		t.Errorf("pages: %+v %+v", y, z)
	}
	if len(r.records) != 1 || r.records[0].Action != accesslog.AlertView || !r.records[0].Object.From.Equal(x.From) {
		t.Errorf("records: %+v", r.records)
	}
	for q, n := range map[string]int{"?last=150m": 1, "?severity=critical": 5, "?severity=warning": 0, "?node=edge-b": 2, "?end_reason=recovered": 5, "?end_reason=expired": 0, "?rule=clocks&node=edge-a": 3} {
		if l := ask("all", q).Alerts; len(l) != n {
			t.Errorf("%s: %d", q, len(l))
		}
	}
	if l := ask("calls", "").Alerts; len(l) != 3 || *l[0].Object.Name != "edge-a" {
		t.Errorf("limited to a node: %+v", l)
	}
	for _, q := range []string{"?cursor=x", "?cursor=e30", "?limit=1001", "?end_reason=tired", "?from=yesterday"} {
		if w := r.do(asked{path: "/alerts/history" + q, token: "all"}); w.Code != 400 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	// One of them, with what happened with it for whoever manages alerts.
	one := got[AlertDetail](r.rig, asked{path: "/alerts/" + x.Alerts[0].ID, token: "all"}, 200)
	if len(one.Deliveries) != 1 || one.Deliveries[0].Destination != "chat" || one.Ended == nil {
		t.Errorf("%+v", one)
	}
	if one = got[AlertDetail](r.rig, asked{path: "/alerts/" + x.Alerts[0].ID, token: "calls"}, 200); len(one.Deliveries) != 0 {
		t.Errorf("%+v", one)
	}
	r.failed(r.do(asked{path: "/alerts/" + x.Alerts[1].ID, token: "calls"}), 404, errcode.AlertNotFound)
}
