// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// alertRig is a rig whose engine evaluates when it is told to. The offsets of
// the clocks of the nodes are what the tests change.
type alertRig struct {
	*rig
	audit   *auditDouble
	engine  *alerts.Engine
	history *alerts.History
	facts   *alerts.Facts
	places  []config.AlertDestination
	sent    []string
	refuses error
	past    alerts.Past
}

func (r *alertRig) Send(_ context.Context, m *notify.Message) error {
	r.sent = append(r.sent, m.Kind)
	return r.refuses
}

func (r *alertRig) Close() {}

// withoutPast has the statistics of nothing.
type withoutPast struct{}

func (withoutPast) Past(context.Context, quality.PastRequest, func(time.Time, string, *quality.Values), func(time.Time)) error {
	return nil
}

func withAlerts(t *testing.T) *alertRig {
	t.Helper()
	r := &alertRig{rig: newRig(t), audit: &auditDouble{}, facts: &alerts.Facts{}, past: withoutPast{}}
	for _, n := range []string{"edge-a", "edge-b", "edge-c"} {
		r.facts.Nodes = append(r.facts.Nodes, alerts.NodeFact{ID: n, Offset: new(0.0)})
	}
	r.places = []config.AlertDestination{
		{Name: "chat", Kind: config.KindWebhook, URL: "http://hooks.example.com/secret-path?key=1", AllowUnencrypted: true},
		{Name: "ops", Kind: config.KindZabbix, Address: "127.0.0.1:10051", Tenants: []string{"acme"}},
	}
	r.history = alerts.NewHistory(alerts.HistoryOptions{Dir: t.TempDir(), Clock: r.clk, Retention: func() time.Duration { return 90 * 24 * time.Hour }, MaxBytes: func() int64 { return 1 << 30 }})
	hub := notify.New(notify.Options{Clock: r.clk})
	r.engine = alerts.New(alerts.Options{Clock: r.clk, Definitions: r.defs.Current, Facts: func() *alerts.Facts { return r.facts }, Notify: hub, Settings: alerts.Settings{Interval: 15 * time.Second, MaxBytes: 64 << 20, MaxPerRule: 100}})
	hub.Attach(r.engine)
	hub.Configure([]notify.Spec{{Name: "chat", Key: "1", New: func() notify.Sender { return r }}})
	t.Cleanup(hub.Close)
	reg := nodes.New()
	for _, n := range r.facts.Nodes {
		reg.Update(n.ID, nodes.KindAgent, nodes.AuthCertificate, func(*nodes.Status) {})
	}
	r.rebuild(func(o *Options) {
		o.Nodes = reg
		o.Admin = admin.New(admin.Deps{Audit: r.audit, Clock: r.clk, Log: o.Log})
		o.Alerts = &Alerting{
			Engine: r.engine, History: r.history, Hub: hub, Destinations: func() []config.AlertDestination { return r.places }, Public: func() string { return "https://aztarn.example.com" },
			Past: r.past, Facts: func() *alerts.Facts { return r.facts }, Settings: func() alerts.Settings { return alerts.Settings{MaxBytes: 64 << 20, MaxPerRule: 100} }, Minutes: func() time.Duration { return 48 * time.Hour },
		}
	})
	r.s.perIdentity, r.s.perAddress = unlimited(), unlimited()
	r.who["reader"] = &access.Identity{Kind: access.KindUser, ID: "reader", Name: "reader", Permissions: []access.Permission{access.ViewCalls}, Scope: access.Everything()}
	return r
}

func (r *alertRig) pass(d time.Duration) {
	for range d / (15 * time.Second) {
		r.clk.Advance(15 * time.Second)
		r.engine.Evaluate()
	}
}

func (r *alertRig) offset(node string, ms float64) {
	for i := range r.facts.Nodes {
		if r.facts.Nodes[i].ID == node {
			r.facts.Nodes[i].Offset = &ms
		}
	}
}

const offsetRule = `{"definitions_version":%v,"name":"clocks","enabled":true,"type":"clock_offset","for":60,"recover_after":60,"severity":"warning","note":"Look at the clock.","destinations":["chat"]}`

func body(text string, version int64) string {
	b, _ := json.Marshal(version)
	return strings.Replace(text, "%v", string(b), 1)
}

// Requirements: 009/FR-013, 009/FR-016, 009/FR-023, 009/FR-028
func TestAlertEndpoints(t *testing.T) {
	r := withAlerts(t)
	if x := got[ActiveAlerts](r.rig, asked{path: "/alerts/active", token: "all"}, 200); x.Alerts == nil || len(x.Alerts) != 0 || x.HighestSeverity != nil || x.EvaluatedAt != nil {
		t.Errorf("before anything: %+v", x)
	}
	made := got[AlertRuleChanged](r.rig, r.send("POST", "/alerts/rules", "all", body(offsetRule, 0)), 201)
	if made.Version != 1 || len(made.Rule.ID) != 16 || len(made.Ended) != 0 {
		t.Fatalf("%+v", made)
	}
	if rec := r.audit.records[0]; rec.Action != admin.ActionDefinitionsChange || !strings.Contains(strings.Join(rec.Changes, "\n"), "clock_offset") {
		t.Errorf("audit: %+v", rec)
	}
	r.offset("edge-a", 900)
	r.offset("edge-b", -1500)
	r.pass(3 * time.Minute)

	x := got[ActiveAlerts](r.rig, asked{path: "/alerts/active", token: "all"}, 200)
	if len(x.Alerts) != 2 || *x.HighestSeverity != "warning" || !x.EvaluatedAt.Equal(r.clk.Now()) {
		t.Fatalf("%+v", x)
	}
	i := slices.IndexFunc(x.Alerts, func(a Alert) bool { return *a.Object.Name == "edge-b" })
	b := x.Alerts[i]
	if b.State != "firing" || b.Rule.Name != "clocks" || *b.Rule.Note != "Look at the clock." || *b.Value != 1500 || b.Last.Value != 1500 || b.Last.Calls != nil || b.Basis != "state" ||
		b.Silence != nil || *b.Link != "/nodes" || *b.URL != "https://aztarn.example.com/nodes" || !strings.Contains(b.Summary, "edge-b") {
		t.Errorf("%+v, last %+v", b, b.Last)
	}
	// Somebody limited to a node sees that one, and nothing of the others.
	limited := got[ActiveAlerts](r.rig, asked{path: "/alerts/active", token: "calls"}, 200)
	if len(limited.Alerts) != 1 || *limited.Alerts[0].Object.Name != "edge-a" {
		t.Errorf("limited: %+v", limited)
	}
	for q, n := range map[string]int{"node=edge-a&node=edge-c": 1, "rule=clocks": 2, "rule=" + made.Rule.ID + "&severity=critical": 0, "trunk=edge-a": 0, "tenant=acme": 0} {
		if x := got[ActiveAlerts](r.rig, asked{path: "/alerts/active?" + q, token: "all"}, 200); len(x.Alerts) != n {
			t.Errorf("%s: %d", q, len(x.Alerts))
		}
	}
	r.failed(r.do(asked{path: "/alerts/active?severity=high", token: "all"}), 400, errcode.APIRequestInvalid)

	r.records = nil
	one := got[AlertDetail](r.rig, asked{path: "/alerts/" + b.ID, token: "all"}, 200)
	if one.ID != b.ID || one.HighestSeverity != "warning" || one.Silences == nil {
		t.Errorf("%+v", one)
	}
	if got[AlertDetail](r.rig, asked{path: "/alerts/" + b.ID, token: "reader"}, 200).Deliveries == nil {
		t.Error("deliveries without the permission")
	}
	r.failed(r.do(asked{path: "/alerts/" + b.ID, token: "calls"}), 404, errcode.AlertNotFound)
	r.failed(r.do(asked{path: "/alerts/gone", token: "all"}), 404, errcode.AlertNotFound)
	if len(r.records) != 4 || r.records[0].Action != accesslog.AlertView || r.records[0].Object.Alert != b.ID || r.records[0].Object.Rule != made.Rule.ID || r.records[2].Result != accesslog.Refused || r.records[2].Object.Rule != "" {
		t.Errorf("records: %+v", r.records)
	}

	// Whoever has no limits reads the rules; only an administrator changes them.
	list := got[AlertRules](r.rig, asked{path: "/alerts/rules", token: "reader"}, 200)
	if e := list.Rules[0].Evaluation; list.Version != 1 || e.State != "firing" || e.Active != 2 || e.Basis != "state" || len(e.Objects) != 0 {
		t.Errorf("%+v", list)
	}
	rule := got[EvaluatedAlertRule](r.rig, asked{path: "/alerts/rules/" + made.Rule.ID, token: "reader"}, 200)
	if o := rule.Evaluation.Objects; len(o) != 3 || *o[0].Alert == "" || o[2].Alert != nil || o[2].State != "within" || o[2].Value.Value != 0 {
		t.Errorf("%+v", o)
	}
	r.failed(r.do(asked{path: "/alerts/rules", token: "calls"}), 403, errcode.APINotForNodeTokens)
	r.failed(r.do(r.send("POST", "/alerts/rules", "reader", body(offsetRule, 1))), 403, errcode.APIPermissionMissing)

	// A change of the name goes on with the alerts, and one of what is measured
	// ends them.
	path := "/alerts/rules/" + made.Rule.ID
	named := got[AlertRuleChanged](r.rig, r.send("PUT", path, "all", strings.Replace(body(offsetRule, 1), "clocks", "clocks of nodes", 1)), 200)
	if named.Version != 2 || len(named.Ended) != 0 || named.Rule.ID != made.Rule.ID {
		t.Errorf("%+v", named)
	}
	slower := got[AlertRuleChanged](r.rig, r.send("PUT", path, "all", strings.Replace(body(offsetRule, 2), `"for":60`, `"for":120`, 1)), 200)
	if len(slower.Ended) != 2 || *slower.Ended[0].Object.Name == "" {
		t.Errorf("%+v", slower)
	}
	r.failed(r.do(r.send("PUT", path, "all", body(offsetRule, 2))), 412, errcode.DefinitionsChanged)
	r.failed(r.do(r.send("PUT", "/alerts/rules/0123456789abcdef", "all", body(offsetRule, 3))), 404, errcode.AlertNotFound)
	r.failed(r.do(asked{method: "DELETE", path: path, token: "all"}), 400, errcode.APIRequestInvalid)
	gone := got[AlertRuleChanged](r.rig, asked{method: "DELETE", path: path + "?definitions_version=3", token: "all"}, 200)
	if gone.Rule != nil || gone.Version != 4 {
		t.Errorf("%+v", gone)
	}
	r.failed(r.do(asked{path: path, token: "all"}), 404, errcode.AlertNotFound)
	r.audit.fail = errors.New("full")
	if w := r.do(r.send("POST", "/alerts/rules", "all", body(offsetRule, 4))); w.Code < 500 || len(r.defs.Current().Document().Alerts.Rules) != 0 {
		t.Errorf("without a record: %d", w.Code)
	}
}

// Requirements: 009/FR-003, 009/FR-016
func TestAlertRuleErrors(t *testing.T) {
	r := withAlerts(t)
	got[AlertRuleChanged](r.rig, r.send("POST", "/alerts/rules", "all", body(offsetRule, 0)), 201)
	for _, x := range []struct {
		from, to string
		status   int
		code     errcode.Code
		paths    string
	}{
		{"", "", 409, errcode.AlertRuleExists, "name"},
		{`"name":"clocks"`, `"name":"other","window":5,"limits":{"nodes":["edge-a"],"trunks":["carrier-z"]}`, 400, errcode.AlertRuleInvalid, ""},
		{`"name":"clocks"`, `"name":""`, 400, errcode.AlertRuleInvalid, "name"},
		{`"chat"`, `"chat","gone"`, 400, errcode.AlertRuleInvalid, "destinations[1]"},
		{`"name":"clocks"`, `"name":"other","id":"0123456789abcdef"`, 400, errcode.APIRequestInvalid, ""},
		{`"name":"clocks"`, `"name":"other","surprise":1`, 400, errcode.APIRequestInvalid, ""},
	} {
		text := strings.Replace(body(offsetRule, 1), x.from, x.to, 1)
		if x.paths == "destinations[1]" {
			text = strings.Replace(text, "clocks", "other", 1)
		}
		e := r.failed(r.do(r.send("POST", "/alerts/rules", "all", text)), x.status, x.code)
		if x.paths != "" && (len(e.Values) != 1 || e.Values[0].Path != x.paths) {
			t.Errorf("%s: %+v", x.to, e.Values)
		}
		for _, v := range e.Values {
			if strings.HasPrefix(v.Path, "alerts") || v.Path == "" || v.Message == "" {
				t.Errorf("%s: %+v", x.to, v)
			}
		}
	}
	// One whose destination is not in the configuration any more is kept.
	r.places = r.places[1:]
	id := r.defs.Current().Document().Alerts.Rules[0].ID
	got[AlertRuleChanged](r.rig, r.send("PUT", "/alerts/rules/"+id, "all", strings.Replace(body(offsetRule, 1), "Look at", "See", 1)), 200)

	next := r.defs.Current().Document().Clone()
	for i := len(next.Alerts.Rules); i < definitions.MaxAlertRules; i++ {
		x := next.Alerts.Rules[0]
		x.ID, x.Name = "", "rule "+strings.Repeat("i", i%90)+string(rune('a'+i/90))
		next.Alerts.Rules = append(next.Alerts.Rules, x)
	}
	if _, err := r.defs.Change(2, "test", next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	e := r.failed(r.do(r.send("POST", "/alerts/rules", "all", strings.Replace(strings.Replace(body(offsetRule, 3), "clocks", "one more", 1), `"chat"`, "", 1))), 409, errcode.AlertRuleLimit)
	if !strings.Contains(e.Message, "500") {
		t.Error(e.Message)
	}
}

// Requirements: 009/FR-014
func TestAlertPreviewEndpoint(t *testing.T) {
	r := withAlerts(t)
	ask := func(rule, more string) asked {
		return r.send("POST", "/alerts/rules/preview", "all", `{"rule":`+rule+more+`}`)
	}
	metric := `{"type":"metric","parameters":{"metric":"one_way"},"warning":3}`
	r.records = nil
	p := got[AlertPreview](r.rig, ask(metric, ""), 200)
	if p.Step != 900 || p.Basis != "started" || p.Alerts == nil || p.To.Sub(p.From) != DefaultPreviewRange {
		t.Errorf("%+v", p)
	}
	if len(r.records) != 1 || r.records[0].Action != accesslog.Search || !r.records[0].Object.From.Equal(p.From) {
		t.Errorf("records: %+v", r.records)
	}
	if p = got[AlertPreview](r.rig, ask(metric, `,"last":"6h"`), 200); p.Step != 60 {
		t.Errorf("six hours: %+v", p)
	}
	if p = got[AlertPreview](r.rig, ask(metric, `,"from":"2026-12-01T00:00:00Z","to":"2026-12-01T06:00:00Z"`), 200); p.Step != 900 {
		t.Errorf("the minutes of then are not kept: %+v", p)
	}
	r.failed(r.do(ask(metric, `,"last":"31d"`)), 400, errcode.SearchRangeTooLong)
	r.failed(r.do(ask(`{"type":"metric"}`, "")), 400, errcode.AlertRuleInvalid)
	r.failed(r.do(ask(`{"type":"write_queue","severity":"warning"}`, "")), 422, errcode.AlertWithoutPreview)
	r.failed(r.do(ask(`{"type":"metric","parameters":{"metric":"one_way"},"warning":3,"limits":{"query":"code:503"}}`, "")), 422, errcode.AlertWithoutPreview)
	who := r.who["all"].Ref()
	r.s.previews.begin(who)
	r.failed(r.do(ask(metric, "")), 429, errcode.AlertBusy)
	r.s.previews.end(who)
	r.rebuild(func(o *Options) { o.Alerts.Past = nil })
	r.failed(r.do(ask(metric, "")), 503, errcode.APIStorageNotAvailable)
}

// Requirements: 009/FR-001a, 009/FR-017, 009/FR-019, 009/FR-029
func TestAlertDestinationEndpoints(t *testing.T) {
	r := withAlerts(t)
	if l := got[AlertTemplates](r.rig, asked{path: "/alerts/templates", token: "all"}, 200).Templates; len(l) != len(definitions.AlertTemplates()) || l[0].Title == "" || l[0].Text == "" || l[0].Rule.Type != "metric" {
		t.Errorf("templates: %+v", l)
	}
	got[AlertRuleChanged](r.rig, r.send("POST", "/alerts/rules", "all", body(offsetRule, 0)), 201)
	next := r.defs.Current().Document().Clone()
	next.Alerts.Rules[0].Destinations = []string{"chat", "gone"}
	if _, err := r.defs.Change(1, "test", next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	w := r.do(asked{path: "/alerts/destinations", token: "all"})
	if strings.Contains(w.Body.String(), "secret-path") || strings.Contains(w.Body.String(), "key=") {
		t.Error("the address of a webhook can be a secret")
	}
	l := got[AlertDestinations](r.rig, asked{path: "/alerts/destinations", token: "all"}, 200).Destinations
	if len(l) != 3 || l[0].Name != "chat" || !strings.HasPrefix(*l[0].Address, "http://hooks.example.com") || !l[0].Unencrypted || l[0].State != "unknown" || l[0].Rules[0] != "clocks" ||
		l[1].Tenants[0] != "acme" || l[1].Unencrypted || l[2].Name != "gone" || l[2].State != DestinationMissing || l[2].Kind != nil {
		t.Errorf("%+v", l)
	}
	r.audit.records = nil
	if x := got[AlertTest](r.rig, r.send("POST", "/alerts/destinations/chat/test", "all", ""), 200); !x.Delivered || x.Error != nil {
		t.Errorf("%+v", x)
	}
	r.refuses = errors.New("status 500")
	if x := got[AlertTest](r.rig, r.send("POST", "/alerts/destinations/chat/test", "all", ""), 200); x.Delivered || *x.Error != "status 500" {
		t.Errorf("%+v", x)
	}
	if !slices.Equal(r.sent, []string{"test", "test"}) || len(r.audit.records) != 2 || r.audit.records[0].Action != admin.ActionDestinationTest || r.audit.records[0].Target != "chat" {
		t.Errorf("%v %+v", r.sent, r.audit.records)
	}
	r.failed(r.do(r.send("POST", "/alerts/destinations/gone/test", "all", "")), 404, errcode.AlertNotFound)
	r.failed(r.do(r.send("POST", "/alerts/destinations/chat/test", "reader", "")), http.StatusForbidden, errcode.APIPermissionMissing)
}
