// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// ruleRow is the text of a rule, or of a metric, at a level.
func (x seen) ruleRow(kind, id, scope string) string {
	for _, n := range all(x.Node, "data-"+kind, id) {
		if s, _ := attr(n, "data-scope"); s == scope {
			return words(n)
		}
	}
	return ""
}

// field is the value of an input of a form.
func (x seen) field(id string) string {
	for _, n := range all(x.Node, "id", id) {
		v, _ := attr(n, "value")
		return v
	}
	return "no field"
}

func (s *site) version() string {
	return strconv.FormatInt(s.Definitions.Current().Document().Version, 10)
}

// save sends a form that has to work, and opens where it leads.
func (s *site) save(path, cookie string, form url.Values) seen {
	s.t.Helper()
	x, to := s.send(path, cookie, form)
	if x.status != http.StatusSeeOther || !strings.Contains(to, "saved=1") {
		s.t.Fatalf("%s: %d %s %s", path, x.status, to, x.one("why"))
	}
	return s.see(to, cookie)
}

// Requirements: 006/FR-009, 006/FR-010, 006/FR-034, 006/FR-037
func TestRules(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("rules", []access.Permission{access.ViewCalls, access.ManageRules})
	cookie := s.signIn(secret, false)
	_, only := s.Token("reader", []access.Permission{access.ViewCalls})
	reader := s.signIn(only, false)

	list := s.see("/rules", reader)
	if n := len(all(list.Node, "data-scope", "")); n != len(definitions.Rules)+len(definitions.ViewMetrics) {
		t.Errorf("%d rows", n)
	}
	if strings.Contains(list.body, "/rules/media.loss") || strings.Contains(list.body, "confirm-all") {
		t.Error("who cannot change the rules is led to a form")
	}
	if got := list.ruleRow("rule", "media.loss", ""); !strings.Contains(got, "Loss over: 3% default") {
		t.Errorf("the rule is %q", got)
	}

	// A value, with its origin, and the audit of the change.
	page := s.see("/rules/media.loss", cookie)
	form := url.Values{"version": {s.version()}, "scope": {""}, "max_loss_pct": {"2,5"}, "severity": {"warning"}}
	if got := page.one("max_loss_pct-about"); !strings.Contains(got, "Without a value: 3%, default. From 0.01% to 100%") {
		t.Errorf("the field says %q", got)
	}
	n := len(s.audited())
	page = s.save("/rules/media.loss", cookie, form)
	if page.field("max_loss_pct") != "2.5" || page.one("kept") == "" {
		t.Errorf("the value is %q", page.field("max_loss_pct"))
	}
	if r := s.audited(); len(r) != n+1 || r[n].Action != admin.ActionDefinitionsChange {
		t.Errorf("audited: %+v", r[n:])
	}
	if got := s.see("/rules", reader).ruleRow("rule", "media.loss", ""); !strings.Contains(got, "Loss over: 2.5% the whole installation") || !strings.Contains(got, "Warning the whole installation") {
		t.Errorf("the rule is %q", got)
	}

	// Another value for a node: it says what applies without it, and
	// returning to the default leaves nothing.
	at := url.Values{"version": {s.version()}, "scope": {"node:edge-a"}, "enabled": {"off"}}
	page = s.save("/rules/media.loss", cookie, at)
	if got := page.one("max_loss_pct-about"); !strings.Contains(got, "Without a value: 2.5%, the whole installation") {
		t.Errorf("the field of the node says %q", got)
	}
	if got := s.see("/rules", cookie).ruleRow("rule", "media.loss", "node:edge-a"); !strings.Contains(got, "not enabled the node edge-a") {
		t.Errorf("the rule of the node is %q", got)
	}
	s.save("/rules/media.loss", cookie, url.Values{"version": {s.version()}, "scope": {"node:edge-a"}, "enabled": {"off"}, "return": {"1"}})
	s.save("/rules/media.loss", cookie, url.Values{"version": {s.version()}, "return": {"1"}})
	if d := s.Definitions.Current().Document(); len(d.Overrides) != 0 || len(d.Rules) != 0 {
		t.Errorf("left: %+v %+v", d.Overrides, d.Rules)
	}

	// Values that are not accepted stay in the form, each with its reason.
	form = url.Values{"version": {s.version()}, "max_loss_pct": {"a lot"}, "min_packets": {"250"}}
	x, _ := s.send("/rules/media.loss", cookie, form)
	if x.status != http.StatusBadRequest || x.field("max_loss_pct") != "a lot" || x.field("min_packets") != "250" || !strings.Contains(x.one("not-accepted"), "rules.media.loss.parameters.max_loss_pct") {
		t.Errorf("%d %q %s", x.status, x.field("max_loss_pct"), x.one("why"))
	}

	// A metric of the views.
	page = s.save("/rules/metric.asr", cookie, url.Values{"version": {s.version()}, "warning": {"60"}, "critical": {"40"}, "minimum_calls": {"30"}})
	if page.field("warning") != "60" || page.field("minimum_calls") != "30" {
		t.Errorf("the metric has %q %q", page.field("warning"), page.field("minimum_calls"))
	}
	if x, _ := s.send("/rules/metric.asr", cookie, url.Values{"version": {s.version()}, "warning": {"many"}, "minimum_calls": {"1.5"}}); x.status != http.StatusBadRequest || !strings.Contains(x.one("not-accepted"), "a number is needed") || !strings.Contains(x.one("not-accepted"), "a whole number") {
		t.Errorf("%d %s", x.status, x.one("why"))
	}

	for _, path := range []string{"/rules/media.other", "/rules/metric.other", "/rules/media.loss?scope=trunk:none", "/rules/media.loss?scope=else", "/rules/metric.asr?scope=node:edge-a"} {
		if x := s.see(path, cookie); x.status != http.StatusNotFound {
			t.Errorf("%s: %d", path, x.status)
		}
	}
}

// What somebody else saved is beside what was typed.
//
// Requirements: 006/FR-027
func TestRuleChangedMeanwhile(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("rules", []access.Permission{access.ViewCalls, access.ManageRules})
	cookie := s.signIn(secret, false)
	form := url.Values{"version": {s.version()}, "max_loss_pct": {"2"}}
	s.change(func(d *definitions.Document) {
		d.Rules = map[string]definitions.RuleChange{"media.loss": {Parameters: map[string]any{"max_loss_pct": 7.0}}}
	})
	x, _ := s.send("/rules/media.loss", cookie, form)
	if x.status != http.StatusPreconditionFailed || x.field("max_loss_pct") != "2" || x.one("max_loss_pct-now") != "Saved now: 7%" || !strings.Contains(x.one("changed-by"), "root") {
		t.Fatalf("%d %q %q %q", x.status, x.field("max_loss_pct"), x.one("max_loss_pct-now"), x.one("changed-by"))
	}
	form.Set("version", s.version())
	if x := s.save("/rules/media.loss", cookie, form); x.field("max_loss_pct") != "2" {
		t.Error(x.field("max_loss_pct"))
	}
	if x, _ := s.send("/rules/confirm", cookie, url.Values{"version": {"1"}, "all": {"1"}}); x.status != http.StatusPreconditionFailed || x.one("why") == "" {
		t.Errorf("confirming what changed: %d", x.status)
	}
	if x, _ := s.send("/rules/profiles", cookie, url.Values{"version": {"x"}, "action": {"use"}, "profile": {"strict"}}); x.status != http.StatusPreconditionFailed {
		t.Errorf("without a version: %d", x.status)
	}
}

// Requirements: 006/FR-010, 006/FR-012, 006/FR-034
func TestConfirmAndProfiles(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("rules", []access.Permission{access.ViewCalls, access.ManageRules})
	cookie := s.signIn(secret, false)
	before := s.Definitions.Current().Rule(definitions.RuleIndex("media.loss"), definitions.Of{})

	x := s.save("/rules/confirm", cookie, url.Values{"version": {s.version()}, "rule": {"media.loss"}})
	if got := x.ruleRow("rule", "media.loss", ""); !strings.Contains(got, "Loss over: 3% the whole installation") {
		t.Errorf("confirmed: %q", got)
	}
	if got := x.ruleRow("rule", "media.jitter", ""); strings.Contains(got, "the whole installation") {
		t.Errorf("not confirmed: %q", got)
	}
	s.save("/rules/confirm", cookie, url.Values{"version": {s.version()}, "all": {"1"}})
	after := s.Definitions.Current().Rule(definitions.RuleIndex("media.loss"), definitions.Of{})
	if before.Params[0].Value != after.Params[0].Value || before.Severity.Value != after.Severity.Value {
		t.Errorf("confirming changed the values: %+v %+v", before, after)
	}

	s.save("/rules/profiles", cookie, url.Values{"version": {s.version()}, "action": {"clone"}, "from": {"strict"}, "name": {"ours"}})
	s.save("/rules/media.loss", cookie, url.Values{"version": {s.version()}, "scope": {"profile:ours"}, "max_loss_pct": {"0.5"}})
	s.save("/rules/profiles", cookie, url.Values{"version": {s.version()}, "action": {"clone"}, "from": {"ours"}, "name": {"second"}})
	page := s.save("/rules/profiles", cookie, url.Values{"version": {s.version()}, "action": {"use"}, "profile": {"second"}})
	d := s.Definitions.Current().Document()
	if len(d.Profiles) != 2 || d.Profile != "second" || d.Profiles[1].Base != "strict" || d.Profiles[1].Rules["media.loss"].Parameters["max_loss_pct"] != 0.5 {
		t.Fatalf("the profiles are %+v, %s in use", d.Profiles, d.Profile)
	}
	if n := strings.Count(page.body, `value="delete"`); n != 1 {
		t.Errorf("%d profiles can be deleted, the one in use cannot", n)
	}
	s.save("/rules/profiles", cookie, url.Values{"version": {s.version()}, "action": {"delete"}, "profile": {"ours"}})

	if x, _ := s.send("/rules/profiles", cookie, url.Values{"version": {s.version()}, "action": {"clone"}, "from": {"strict"}, "name": {"Not A Name"}}); x.status != http.StatusBadRequest || x.field("name") != "Not A Name" || x.one("not-accepted") == "" {
		t.Errorf("%d %s", x.status, x.one("why"))
	}
	for _, form := range []url.Values{{"action": {"use"}, "profile": {"none"}}, {"action": {"clone"}, "from": {"none"}, "name": {"x"}}, {"action": {"delete"}, "profile": {"none"}}, {"action": {"else"}}} {
		form.Set("version", s.version())
		if x, _ := s.send("/rules/profiles", cookie, form); x.status != http.StatusNotFound {
			t.Errorf("%v: %d", form, x.status)
		}
	}

	// The highest level holds for a person who chose a higher one.
	s.prefers(cookie, "suggestions")
	s.save("/rules/profiles", cookie, url.Values{"version": {s.version()}, "action": {"assistance"}, "default": {"metrics"}, "maximum": {"metrics"}})
	if x := s.see("/calls/"+s.Calls["two-points-loss-between"][0].String(), cookie); x.status != http.StatusOK || strings.Contains(x.body, `id="stored-findings"`) {
		t.Errorf("%d, findings over the highest level", x.status)
	}
}
