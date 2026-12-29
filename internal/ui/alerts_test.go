// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
)

// clocks is a rule about the clocks of the nodes, which a test can move.
func clocks(name string, change ...func(*definitions.AlertRule)) definitions.AlertRule {
	r := definitions.AlertRule{Name: name, Enabled: true, Type: definitions.AlertClockOffset, Severity: "warning", For: new(60), RecoverAfter: new(60), Note: "Look at the clock."}
	for _, c := range change {
		c(&r)
	}
	return r
}

// firing has two alerts, of edge-a and of edge-b.
func firing(t *testing.T, change ...func(*config.Config)) (s *site, rule string) {
	t.Helper()
	s = open(t, change...)
	rule = s.AlertRules(clocks("Clocks"))[0]
	s.Offset("edge-a", 900*time.Millisecond)
	s.Offset("edge-b", -1500*time.Millisecond)
	s.Offset("edge-c", 0)
	s.Evaluate(3 * time.Minute)
	return s, rule
}

func (s *site) alertOf(node string) *alerts.Alert {
	s.t.Helper()
	for _, a := range s.Alerts.Alerts() {
		if a.Object.Name == node {
			return &a
		}
	}
	s.t.Fatalf("no alert of %s", node)
	return nil
}

func (x seen) row(id string) string {
	for _, n := range all(x.Node, "data-row", id) {
		return words(n)
	}
	return ""
}

func (x seen) has(id string) bool { return len(all(x.Node, "id", id)) > 0 }

// form is what a browser would send of a form.
func (x seen) form(id string) url.Values {
	out := url.Values{}
	var visit func(n *parse.Node, choice string)
	visit = func(n *parse.Node, choice string) {
		name, named := attr(n, "name")
		value, _ := attr(n, "value")
		_, off := attr(n, "disabled")
		switch {
		case n.Data == "select":
			choice = name
		case n.Data == "option":
			if _, ok := attr(n, "selected"); ok || !out.Has(choice) { // the first one, when none is
				out[choice] = []string{value}
			}
		case !named || off:
		case n.Data == "textarea":
			out.Add(name, words(n))
		case n.Data == "input":
			if kind, _ := attr(n, "type"); kind == "checkbox" {
				if _, ok := attr(n, "checked"); !ok {
					break
				}
			}
			out.Add(name, value)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, choice)
		}
	}
	for _, n := range all(x.Node, "id", id) {
		visit(n, "")
	}
	return out
}

// Requirements: 009/FR-012, 009/FR-023, 009/FR-026
func TestAlertsPage(t *testing.T) {
	s := open(t)
	_, secret := s.Token("all", nil)
	_, plain := s.Token("reader", []access.Permission{access.ViewCalls})
	_, limited := s.Token("limited", nil, "edge-a")
	boss, reader, node := s.signIn(secret, false), s.signIn(plain, false), s.signIn(limited, false)

	// Without rules nothing is evaluated, and the page never says that
	// everything is in order.
	x := s.see("/alerts", boss)
	if got := x.one("no-alerts"); !strings.Contains(got, "No alert rule is enabled: nothing is evaluated") || !x.has("begin") || !x.has("offer") {
		t.Errorf("without rules: %q", got)
	}
	if x := s.see("/alerts", reader); x.has("begin") || x.has("offer") || !strings.Contains(x.one("no-alerts"), "nothing is evaluated") {
		t.Error("who cannot enable them is led to a form")
	}

	rule := s.AlertRules(clocks("Clocks"))[0]
	s.Offset("edge-a", 0)
	s.Offset("edge-b", 0)
	s.Evaluate(time.Minute)
	if got := s.see("/alerts", reader).one("no-alerts"); !strings.Contains(got, "No active alerts. 1 rules evaluated, 0 not evaluated now") {
		t.Errorf("no alerts: %q", got)
	}
	if got := s.see("/alerts", node).one("no-alerts"); !strings.Contains(got, "No active alert about what you can see") || strings.Contains(got, "1 rules") {
		t.Errorf("somebody with limits: %q", got)
	}

	s.Offset("edge-a", 900*time.Millisecond)
	s.Offset("edge-b", -1500*time.Millisecond)
	s.Evaluate(2 * time.Minute)
	a, b := s.alertOf("edge-a"), s.alertOf("edge-b")
	x = s.see("/alerts", boss)
	if got := x.row(b.ID); !strings.Contains(got, "Warning") || !strings.Contains(got, "Clocks") || !strings.Contains(got, "edge-b") || !strings.Contains(got, "1,500 ms") || !strings.Contains(got, "threshold") || !strings.Contains(got, "state of Aztarn") {
		t.Errorf("the row is %q", got)
	}
	if x.one("alert-count") != "Active alerts: 2" || !strings.Contains(x.body, `href="/alerts/silences?node=edge-a&amp;rule=`+rule+`#new"`) || !strings.Contains(x.body, `href="/nodes"`) {
		t.Errorf("the number is %q", x.one("alert-count"))
	}
	// Whoever has limits sees theirs, and nothing says that there are more.
	x = s.see("/alerts", node)
	if x.row(a.ID) == "" || strings.Contains(x.body, "edge-b") || x.one("alert-count") != "Active alerts: 1" {
		t.Errorf("limited: %s, %q", x.row(a.ID), x.one("alert-count"))
	}
	for q, n := range map[string]int{"node=edge-a": 1, "rule=" + rule: 2, "severity=critical": 0, "trunk=other": 0, "severity=&rule=": 2} {
		x := s.see("/alerts?"+q, boss)
		if got := len(all(x.Node, "data-row", a.ID)) + len(all(x.Node, "data-row", b.ID)); got != n {
			t.Errorf("%s: %d", q, got)
		}
		if n == 0 && !strings.Contains(x.one("no-alerts"), "No active alert with these filters") {
			t.Errorf("%s: %q", q, x.one("no-alerts"))
		}
	}
	if x := s.see("/alerts?severity=high", boss); x.status != http.StatusBadRequest {
		t.Errorf("another severity: %d", x.status)
	}

	// One of them.
	n := len(s.records())
	x = s.see("/alerts/"+b.ID, boss)
	if got := x.one("alert"); !strings.Contains(got, "1,500 ms") || !strings.Contains(got, "Look at the clock.") || !strings.Contains(got, "Over the threshold since") || !x.has("deliveries") {
		t.Errorf("the alert: %q", got)
	}
	if got := s.actions(n); !slices.Equal(got, []string{"alert.view"}) {
		t.Errorf("records: %q", got)
	}
	if x := s.see("/alerts/"+b.ID, reader); x.has("deliveries") || strings.Contains(x.body, "/alerts/rules/edit") || x.has("silence") {
		t.Error("more than a reader may see")
	}
	for path, cookie := range map[string]string{"/alerts/" + b.ID: node, "/alerts/gone": boss} {
		if x := s.see(path, cookie); x.status != http.StatusNotFound {
			t.Errorf("%s: %d", path, x.status)
		}
	}

	// It ends, and stays in the history.
	s.Offset("edge-b", 0)
	s.Evaluate(2 * time.Minute)
	x = s.see("/alerts/history", boss)
	if got := x.row(b.ID); !strings.Contains(got, "1,500 ms") || !strings.Contains(got, "The value came back within the threshold") {
		t.Errorf("the history: %q", got)
	}
	if got := s.see("/alerts/"+b.ID, boss).one("alert"); !strings.Contains(got, "Ended") {
		t.Errorf("ended: %q", got)
	}
	if x := s.see("/alerts/history", node); strings.Contains(x.body, "edge-b") {
		t.Error("the history shows what is of others")
	}
	for q, there := range map[string]bool{"reason=recovered": true, "reason=expired": false, "node=edge-a": false, "last=30d&node=edge-b": true, "from=2020-01-01+00:00&to=2020-01-02+00:00&last=": false} {
		if x := s.see("/alerts/history?"+q, boss); x.status != 200 || (x.row(b.ID) != "") != there {
			t.Errorf("%s: %d %q", q, x.status, x.row(b.ID))
		}
	}
	for _, q := range []string{"reason=other", "last=often", "from=yesterday&to=&last=", "cursor=x"} {
		if x := s.see("/alerts/history?"+q, boss); x.status != http.StatusBadRequest {
			t.Errorf("%s: %d", q, x.status)
		}
	}
}

// Requirements: 009/FR-012, 009/FR-023
func TestAlertsLive(t *testing.T) {
	s, _ := firing(t)
	_, limited := s.Token("limited", nil, "edge-a")
	node := s.signIn(limited, false)
	n := len(s.records())
	r := s.do(asked{path: "/alerts/live", cookie: node})
	body := text(r)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/event-stream") || strings.Count(body, "event: alerts\n") != 1 || !strings.Contains(body, assets.Hash()) {
		t.Fatalf("%d %.300s", r.StatusCode, body)
	}
	if !strings.Contains(body, "edge-a") || strings.Contains(body, "edge-b") || !strings.Contains(body, `"active":"1"`) || !strings.Contains(body, `"said":""`) {
		t.Errorf("%s", body)
	}
	if got := s.actions(n); !slices.Equal(got, []string{"live.subscribe", "live.end"}) {
		t.Errorf("records: %q", got)
	}
	if r := s.do(asked{path: "/alerts/live?severity=high", cookie: node}); r.StatusCode != http.StatusBadRequest {
		t.Errorf("another severity: %d", r.StatusCode)
	}
}

// Requirements: 009/FR-004, 009/FR-020, 009/FR-023, 009/FR-025
func TestSilencePages(t *testing.T) {
	s, rule := firing(t)
	_, secret := s.Token("all", nil)
	_, plain := s.Token("reader", []access.Permission{access.ViewCalls})
	_, limited := s.Token("limited", []access.Permission{access.ViewCalls, access.SilenceAlerts}, "edge-a")
	boss, reader, node := s.signIn(secret, false), s.signIn(plain, false), s.signIn(limited, false)
	if x := s.see("/alerts/silences", reader); x.has("new") || !strings.Contains(x.one("silences-active"), "No silence is in force") {
		t.Error("a form for who cannot use it")
	}

	n := len(s.audited())
	x := s.save("/alerts/silences", boss, url.Values{"node": {"edge-b"}, "for": {"2h"}, "reason": {"Changing the NTP server"}})
	if got := x.one("silences-active"); !strings.Contains(got, "edge-b") || !strings.Contains(got, "Changing the NTP server") {
		t.Errorf("the silence: %q", got)
	}
	if r := s.audited(); len(r) != n+1 || r[n].Action != admin.ActionSilenceCreate {
		t.Errorf("audited: %+v", r[n:])
	}
	s.Alerts.Evaluate()
	b := s.alertOf("edge-b")
	x = s.see("/alerts", boss)
	if !strings.Contains(x.one("quiet"), "edge-b") || x.one("alert-count") != "Active alerts: 1" {
		t.Errorf("silenced: %q, %q", x.one("quiet"), x.one("alert-count"))
	}
	if got := s.see("/alerts/"+b.ID, boss).one("silences"); !strings.Contains(got, "Changing the NTP server") {
		t.Errorf("the alert says %q", got)
	}
	if x := s.see("/alerts/silences", node); strings.Contains(x.body, "edge-b") || strings.Contains(x.body, "NTP") {
		t.Error("a silence of others")
	}

	// What is not accepted stays in the form.
	for name, form := range map[string]url.Values{
		"without a reason": {"node": {"edge-a"}, "for": {"1h"}}, "nothing": {"for": {"1h"}, "reason": {"why"}},
		"no time": {"node": {"edge-a"}, "for": {""}, "reason": {"why"}}, "a time that is not one": {"node": {"edge-a"}, "for": {""}, "to": {"later"}, "reason": {"why"}},
	} {
		x, _ := s.send("/alerts/silences", boss, form)
		if x.status != http.StatusBadRequest || !x.has("why") || x.field("reason") != form.Get("reason") || x.field("to") != form.Get("to") {
			t.Errorf("%s: %d %q", name, x.status, x.one("why"))
		}
	}
	if x, _ := s.send("/alerts/silences", boss, url.Values{"node": {"edge-a"}, "for": {"5h"}, "reason": {"why"}}); x.status != http.StatusBadRequest {
		t.Errorf("another time: %d", x.status)
	}
	// Whoever has limits only silences what is theirs.
	if x, _ := s.send("/alerts/silences", node, url.Values{"everything": {"1"}, "for": {"1h"}, "reason": {"why"}}); x.status < 400 {
		t.Errorf("everything, with limits: %d", x.status)
	}
	form := s.see("/alerts/silences?rule="+rule+"&node=edge-a", node)
	if form.has("everything") || !strings.Contains(form.one("new"), "Clocks") || strings.Contains(form.body, "edge-b") {
		t.Errorf("the form with limits: %q", form.one("new"))
	}
	// From a time to another one.
	at := func(d time.Duration) string { return s.Clock.Now().UTC().Add(d).Format("2006-01-02 15:04") }
	x = s.save("/alerts/silences", node, url.Values{"node": {"edge-a"}, "rule": {rule}, "for": {""}, "from": {at(time.Hour)}, "to": {at(3 * time.Hour)}, "reason": {"Tomorrow"}})
	planned := x.one("silences-planned")
	if !strings.Contains(planned, "Tomorrow") || !strings.Contains(planned, "Clocks") {
		t.Errorf("planned: %q", planned)
	}

	id := ""
	for _, y := range s.Alerts.Silences() {
		if y.Reason == "Changing the NTP server" {
			id = y.ID
		}
	}
	if x, _ := s.send("/alerts/silences/"+id+"/end", node, url.Values{}); x.status != http.StatusNotFound {
		t.Errorf("that of others: %d", x.status)
	}
	x = s.save("/alerts/silences/"+id+"/end", boss, url.Values{})
	if got := x.one("silences-ended"); !strings.Contains(got, "Changing the NTP server") {
		t.Errorf("ended: %q", got)
	}
	if x, _ := s.send("/alerts/silences/"+id+"/end", boss, url.Values{}); x.status != http.StatusConflict || !x.has("why") {
		t.Errorf("twice: %d", x.status)
	}
}

// sameRule tells whether two rules are saved alike.
func sameRule(a, b definitions.AlertRule) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// Requirements: 009/FR-003, 009/FR-013, 009/FR-014, 009/FR-016, 009/FR-030
func TestAlertRulePages(t *testing.T) {
	s, _ := firing(t)
	s.trunks("carrier-a", "carrier-b")
	_, secret := s.Token("all", nil)
	_, plain := s.Token("reader", []access.Permission{access.ViewCalls})
	boss, reader := s.signIn(secret, false), s.signIn(plain, false)

	x := s.see("/alerts/rules", reader)
	if got := x.one("alert-rules"); !strings.Contains(got, "Clocks") || !strings.Contains(got, "3 objects") || !strings.Contains(got, "Active: 2") || !strings.Contains(got, "Only on these pages") || x.has("add") {
		t.Errorf("the rules: %q", got)
	}
	id := s.Definitions.Current().Document().Alerts.Rules[0].ID
	if got := s.see("/alerts/rules?rule="+id, reader).one("objects"); !strings.Contains(got, "edge-c") || !strings.Contains(got, "0 ms") || !strings.Contains(got, "Within the threshold") {
		t.Errorf("the values: %q", got)
	}

	// Every rule that comes with the product, and every type, has its form, and
	// what it shows is what is saved.
	x = s.see("/alerts/rules/edit", boss)
	for _, m := range definitions.AlertTemplates() {
		if !strings.Contains(x.body, "template="+m.Name+`"`) {
			t.Errorf("no link to %s", m.Name)
		}
		p := s.see("/alerts/rules/edit?template="+m.Name, boss)
		if p.status != 200 || !p.has("save") || p.has("see") != alerts.CanPreview(&m.Rule) {
			t.Errorf("%s: %d", m.Name, p.status)
			continue
		}
		s.save("/alerts/rules", boss, p.form("alert-rule"))
		rules := s.Definitions.Current().Document().Alerts.Rules
		got, want := rules[len(rules)-1], m.Rule
		want.ID, want.Name, want.Enabled, want.By = got.ID, got.Name, true, m.Rule.Division()
		if !sameRule(got, want) {
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(want)
			t.Errorf("%s: %s, not %s", m.Name, a, b)
		}
		s.save("/alerts/rules/"+got.ID+"/action", boss, url.Values{"version": {s.version()}, "do": {"delete"}})
	}
	for _, m := range definitions.AlertTypes {
		if p := s.see("/alerts/rules/edit?type="+m.Name, boss); p.status != 200 || !p.has("save") {
			t.Errorf("%s: %d", m.Name, p.status)
		}
	}
	for _, q := range []string{"rule=gone", "template=gone", "type=gone"} {
		if x := s.see("/alerts/rules/edit?"+q, boss); x.status != http.StatusNotFound {
			t.Errorf("%s: %d", q, x.status)
		}
	}

	// A rule with everything keeps it.
	form := url.Values{
		"version": {s.version()}, "type": {definitions.AlertMetric}, "name": {"NER by day"}, "enabled": {"1"}, "note": {"Call\r\nthe carrier"}, "metric": {"ner"}, "by": {"trunk"}, "trunk": {"carrier-a"},
		"window": {"30"}, "hold": {"2,5"}, "recover": {"0"}, "warning": {"95,5"}, "critical": {"80"}, "calls": {"50"}, "reminder": {"4"},
		"day0": {"mon", "tue"}, "from0": {"08:00"}, "to0": {"18:00"}, "zone0": {"Europe/Madrid"}, "zone1": {"UTC"},
	}
	n := len(s.audited())
	s.save("/alerts/rules", boss, form)
	rules := s.Definitions.Current().Document().Alerts.Rules
	r := rules[len(rules)-1]
	if r.Note != "Call\nthe carrier" || r.Window != 1800 || *r.For != 150 || *r.RecoverAfter != 0 || *r.Warning != 95.5 || *r.Critical != 80 || r.MinimumCalls != 50 || r.Reminder != 14400 || len(r.Schedule) != 1 || r.Schedule[0].Zone != "Europe/Madrid" || !slices.Equal(r.Limits.Trunks, []string{"carrier-a"}) {
		t.Errorf("%+v", r)
	}
	if a := s.audited(); len(a) != n+1 || a[n].Action != admin.ActionDefinitionsChange {
		t.Errorf("audited: %+v", a[n:])
	}
	p := s.see("/alerts/rules/edit?rule="+r.ID, boss)
	s.save("/alerts/rules", boss, p.form("alert-rule"))
	rules = s.Definitions.Current().Document().Alerts.Rules
	if again := rules[len(rules)-1]; !sameRule(again, r) {
		t.Errorf("the form changes it: %+v, was %+v", again, r)
	}
	if x := s.see("/alerts/rules", boss).one("alert-rules"); !strings.Contains(x, "NER · for each trunk · calls that ended · last 30 min · at least 50 calls · only Label of carrier-a") || !strings.Contains(x, "< 95.5%") {
		t.Errorf("the rules: %q", x)
	}

	// What is not accepted is beside its field.
	for field, bad := range map[string]string{"warning": "many", "window": "1.5h", "metric": "other", "from0": "25:00", "calls": "0.5", "trunk": "nobody", "destination": "nowhere"} {
		f := url.Values{}
		for k, v := range form {
			f[k] = v
		}
		f.Set("version", s.version())
		f.Set("name", "Other")
		f.Set(field, bad)
		x, _ := s.send("/alerts/rules", boss, f)
		if x.status != http.StatusBadRequest || !x.has("why") || !strings.Contains(x.one("not-accepted"), field) {
			t.Errorf("%s: %d %q", field, x.status, x.one("not-accepted"))
		}
	}

	// The switch, and who deletes what a rule uses.
	list := s.save("/alerts/rules/"+r.ID+"/action", boss, url.Values{"version": {s.version()}, "do": {"disable"}})
	if got := list.one("alert-rules"); !strings.Contains(got, "Disabled") {
		t.Errorf("disabled: %q", got)
	}
	if x, _ := s.send("/alerts/rules/"+r.ID+"/action", boss, url.Values{"version": {"1"}, "do": {"enable"}}); x.status != http.StatusPreconditionFailed || !x.has("why") {
		t.Errorf("an old version: %d", x.status)
	}
	if got := s.see("/trunks/edit?trunk=carrier-a", boss).one("alert-rules-using"); !strings.Contains(got, "NER by day") {
		t.Errorf("the trunk says %q %s", got, s.see("/trunks/edit?trunk=carrier-a", boss).one("remove"))
	}
	if s.see("/trunks/edit?trunk=carrier-b", boss).has("alert-rules-using") {
		t.Error("the other trunk too")
	}
}

// Requirements: 009/FR-014
func TestAlertRulePreview(t *testing.T) {
	s := withCalls(t)
	s.Observed(s.Clock.Now().Add(-25*time.Hour), s.Clock.Now())
	_, secret := s.Token("all", nil)
	boss := s.signIn(secret, false)
	form := url.Values{"version": {s.version()}, "type": {definitions.AlertAttempts}, "name": {"Attempts"}, "enabled": {"1"}, "by": {"all"}, "direction": {"above"}, "window": {"60"}, "warning": {"1"}, "last": {"24h"}}
	n := len(s.records())
	x, _ := s.send("/alerts/rules/preview", boss, form)
	if x.status != 200 || !strings.Contains(x.one("preview"), "Alerts it would have had") || x.field("name") != "Attempts" || len(s.Definitions.Current().Document().Alerts.Rules) != 0 {
		t.Errorf("%d %q %s", x.status, x.one("preview"), x.one("why"))
	}
	if got := s.actions(n); !slices.Equal(got, []string{"search"}) {
		t.Errorf("records: %q", got)
	}
	form.Set("warning", "")
	if x, _ := s.send("/alerts/rules/preview", boss, form); x.status != http.StatusBadRequest || !x.has("why") {
		t.Errorf("without a threshold: %d", x.status)
	}
}

// Requirements: 009/FR-008, 009/FR-015, 009/FR-017, 009/FR-032
func TestAlertSetupAndDestinations(t *testing.T) {
	hook := receivers.NewWebhook("a secret of the tests, with 32 characters", false)
	defer hook.Close()
	t.Setenv("ALERTS_SECRET", "a secret of the tests, with 32 characters")
	s := open(t, func(c *config.Config) {
		c.Alerts.Destinations = []config.AlertDestination{
			{Name: "chat", Kind: config.KindWebhook, URL: hook.URL + "/secret-path", AllowUnencrypted: true, SecretEnv: "ALERTS_SECRET"},
			{Name: "acme", Kind: config.KindWebhook, URL: "http://hooks.example.com/other-path", AllowUnencrypted: true, Tenants: []string{"acme"}, SecretEnv: "ALERTS_SECRET"},
		}
	})
	_, secret := s.Token("all", nil)
	boss := s.signIn(secret, false)

	x := s.see("/alerts/setup", boss)
	form := x.form("setup")
	system := 0
	for _, m := range definitions.AlertTemplates() {
		if m.System {
			system++
		}
	}
	if len(form["rule"]) != system || len(form["destination"]) != 0 || !strings.Contains(x.one("setup"), "Reserved for some tenants") {
		t.Fatalf("%v", form)
	}
	form["rule"], form["destination"] = form["rule"][:3], []string{"chat"}
	list := s.save("/alerts/setup", boss, form)
	if rules := s.Definitions.Current().Document().Alerts.Rules; len(rules) != 3 || !rules[0].Enabled || !slices.Equal(rules[2].Destinations, []string{"chat"}) || list.has("offer") {
		t.Errorf("%+v", rules)
	}
	if got := s.see("/alerts/setup", boss).one("setup"); !strings.Contains(got, "You already have it") {
		t.Errorf("again: %q", got)
	}
	form.Set("version", "0")
	if x, _ := s.send("/alerts/setup", boss, form); x.status != http.StatusPreconditionFailed || !x.has("why") {
		t.Errorf("an old version: %d", x.status)
	}

	x = s.see("/alerts/destinations", boss)
	chat := words(all(x.Node, "data-destination", "chat")[0])
	if !strings.Contains(chat, "Nothing sent yet") || len(all(x.Node, "data-plain", "")) != 1 || strings.Contains(x.body, "secret-path") || strings.Contains(x.body, "other-path") {
		t.Errorf("chat: %q", chat)
	}
	n := len(s.audited())
	x, _ = s.send("/alerts/destinations/chat/test", boss, url.Values{})
	if got := x.one("result"); !strings.Contains(got, "chat accepted the test") || len(hook.Got()) == 0 {
		t.Errorf("the test: %q", got)
	}
	if a := s.audited(); len(a) != n+1 || a[n].Action != admin.ActionDestinationTest {
		t.Errorf("audited: %+v", a[n:])
	}
	hook.Answer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	x, _ = s.send("/alerts/destinations/chat/test", boss, url.Values{})
	if got := x.one("result"); !strings.Contains(got, "was not delivered to chat") || !strings.Contains(got, "418") {
		t.Errorf("a refusal: %q", got)
	}
	if x, _ := s.send("/alerts/destinations/gone/test", boss, url.Values{}); x.status != http.StatusNotFound {
		t.Errorf("another one: %d", x.status)
	}
	r := s.do(asked{path: "/alerts/files/zabbix-template.yaml", cookie: boss})
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Disposition"), "zabbix-template.yaml") || !strings.Contains(text(r), "zabbix_export") {
		t.Errorf("the template: %d %v", r.StatusCode, r.Header)
	}
	if r := s.do(asked{path: "/alerts/files/other.json", cookie: boss}); r.StatusCode != http.StatusNotFound {
		t.Errorf("another file: %d", r.StatusCode)
	}

	// Without rules, the offer goes away when it is closed.
	s = open(t)
	_, secret = s.Token("all", nil)
	boss = s.signIn(secret, false)
	if !s.see("/alerts/destinations", boss).has("no-destinations") || !s.see("/alerts", boss).has("offer") {
		t.Error("nothing says how to begin")
	}
	if x, to := s.send("/alerts/setup/dismiss", boss, url.Values{"version": {s.version()}}); x.status != http.StatusSeeOther || to != "/alerts" || s.see("/alerts", boss).has("offer") {
		t.Errorf("closed: %d", x.status)
	}
}
