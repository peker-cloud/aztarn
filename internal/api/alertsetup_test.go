// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// caller asks as a page does.
func (r *alertRig) caller(name string) *Caller {
	r.t.Helper()
	c, err := r.s.Caller(r.t.Context(), Request{ID: "1", Who: r.who[name], Rule: access.Rule{Permission: access.ViewCalls}, Place: "/alerts"})
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

// Requirements: 009/FR-032
func TestEnableSystemRules(t *testing.T) {
	r := withAlerts(t)
	send := func(body string) asked { return r.send("POST", "/alerts/system-rules", "all", body) }
	if !r.caller("all").AlertSetupOffered() || r.caller("reader").AlertSetupOffered() {
		t.Error("it is offered to whoever can")
	}
	for _, x := range []struct {
		body, path string
		code       errcode.Code
	}{
		{`{"rules":[]}`, "", errcode.APIRequestInvalid},
		{`{"rules":["node_silent","one-way"]}`, "rules[1]", errcode.AlertRuleInvalid}, // about calls: one by one
		{`{"rules":["node_silent"],"destinations":["chat","gone"]}`, "destinations[1]", errcode.AlertRuleInvalid},
	} {
		e := r.failed(r.do(send(x.body)), 400, x.code)
		if x.path != "" && (len(e.Values) != 1 || e.Values[0].Path != x.path) {
			t.Errorf("%s: %+v", x.body, e)
		}
	}
	if len(r.defs.Current().Document().Alerts.Rules) != 0 || len(r.audit.records) != 0 {
		t.Fatal("all or none")
	}
	x := got[SystemRules](r.rig, send(`{"definitions_version":0,"rules":["node_silent","disk_space","write_queue"],"destinations":["chat"]}`), 200)
	if x.Version != 1 || len(x.Rules) != 3 || x.Rules[0].Name != "Node without data" || !x.Rules[0].Enabled || x.Rules[0].Severity != "critical" || !slices.Equal(x.Rules[2].Destinations, []string{"chat"}) {
		t.Errorf("%+v", x)
	}
	if len(r.audit.records) != 1 || r.audit.records[0].Action != admin.ActionDefinitionsChange {
		t.Fatalf("%+v", r.audit.records)
	}
	for _, name := range []string{"Node without data", "Little free disk space", "Write queue filling up"} {
		if !strings.Contains(strings.Join(r.audit.records[0].Changes, "\n"), name) {
			t.Errorf("the record does not name %s", name)
		}
	}
	if r.caller("all").AlertSetupOffered() {
		t.Error("it is offered with rules that are enabled")
	}

	// A second time: the values that somebody changed stay, and nothing is
	// there twice.
	d := r.defs.Current().Document().Clone()
	d.Alerts.Rules[1].Enabled, d.Alerts.Rules[1].Parameters.Below = false, new(5.0)
	d.Alerts.Rules = append(d.Alerts.Rules, definitions.AlertRule{Name: "Days not archived", Type: definitions.AlertArchive, Severity: "info"})
	if _, err := r.defs.Change(1, "test", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	r.failed(r.do(send(`{"definitions_version":1,"rules":["disk_space"]}`)), 412, errcode.DefinitionsChanged)
	x = got[SystemRules](r.rig, send(`{"definitions_version":2,"rules":["disk_space","archive"]}`), 200)
	if l := r.defs.Current().Document().Alerts.Rules; len(l) != 5 || len(x.Rules) != 2 || !l[1].Enabled || *l[1].Parameters.Below != 5 || !slices.Equal(l[1].Destinations, []string{"chat"}) || l[4].Name != "Days not archived (2)" {
		t.Errorf("%+v", l)
	}
	r.failed(r.do(r.send("POST", "/alerts/system-rules", "reader", `{"rules":["disk_space"]}`)), 403, errcode.APIPermissionMissing)
}

// Requirements: 009/FR-032
func TestDismissSetup(t *testing.T) {
	r := withAlerts(t)
	c := r.caller("all")
	r.audit.fail = errors.New("full")
	if c.DismissAlertSetup(0) == nil || !c.AlertSetupOffered() {
		t.Error("without a record")
	}
	r.audit.fail = nil
	if err := c.DismissAlertSetup(0); err != nil || c.AlertSetupOffered() || len(r.audit.records) != 1 {
		t.Errorf("%v, %d records", err, len(r.audit.records))
	}
	// The rules can still be enabled, in the language of the person.
	x, err := c.EnableSystemRules(SystemRulesRequest{Version: 1, Rules: []string{"node_silent"}}, i18n.For("es"))
	if err != nil || x.Rules[0].Name == "Node without data" {
		t.Errorf("%+v %v", x, err)
	}
}
