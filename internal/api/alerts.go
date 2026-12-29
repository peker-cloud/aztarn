// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Alerting are the alerts and where they are sent (spec 009).
type Alerting struct {
	Engine  *alerts.Engine
	History *alerts.History
	Hub     *notify.Hub
	// Destinations and Public are those of the configuration in use.
	Destinations func() []config.AlertDestination
	Public       func() string
	// What a preview needs. Past is nil without a database.
	Past     alerts.Past
	Facts    func() *alerts.Facts
	Settings func() alerts.Settings
	Minutes  func() time.Duration // how long the statistics by minute are kept
	Zone     *time.Location
}

// Bounds of a preview (R-16).
const (
	MaxPreviewRange     = 30 * 24 * time.Hour
	DefaultPreviewRange = 7 * 24 * time.Hour
	previewMinutes      = 24 * time.Hour // up to this length it goes by minute
	previewLead         = 4 * time.Hour  // that the windows before it may need
)

// previews are the people with a preview in progress: one each.
type previews struct {
	mu sync.Mutex
	of map[access.Ref]bool
}

func (p *previews) begin(who access.Ref) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.of[who] {
		return false
	}
	if p.of == nil {
		p.of = map[access.Ref]bool{}
	}
	p.of[who] = true
	return true
}

func (p *previews) end(who access.Ref) {
	p.mu.Lock()
	delete(p.of, who)
	p.mu.Unlock()
}

// ActiveAlerts is the answer of GET /alerts/active.
type ActiveAlerts struct {
	EvaluatedAt     *time.Time `json:"evaluated_at"`     // null before the first evaluation
	HighestSeverity *string    `json:"highest_severity"` // of those that are not silenced
	Alerts          []Alert    `json:"alerts"`           // the latest first
}

// Alert is a rule that fires about one object, or that did.
type Alert struct {
	notify.Item
	State          string      `json:"state"`           // `firing`, `silenced` or `ended`
	ConditionSince time.Time   `json:"condition_since"` // before `started_at`, by the duration of the rule
	Silence        *string     `json:"silence"`         // ID of the one that covers it
	First          *AlertValue `json:"first"`
	Highest        *AlertValue `json:"highest"` // the furthest from the threshold
	Last           *AlertValue `json:"last"`
	Link           *string     `json:"link"`         // page of the web interface with what is behind `last`
	HighestLink    *string     `json:"highest_link"` // and behind `highest`
}

// AlertValue is a value of an alert.
type AlertValue struct {
	Value    float64   `json:"value"`
	Unit     *string   `json:"unit"`
	Calls    *int64    `json:"calls"`    // in which it was measured; null for the state of Aztarn
	Matching *int64    `json:"matching"` // those that the link shows
	Measured *float64  `json:"measured"` // of a comparison: the value itself
	Usual    *float64  `json:"usual"`    // and what it was compared with
	At       time.Time `json:"at"`
}

// AlertDetail is the answer of GET /alerts/{id}.
type AlertDetail struct {
	Alert
	HighestSeverity string          `json:"highest_severity"`
	Silences        []string        `json:"silences"`        // IDs of those that covered it, up to 20
	Deliveries      []AlertDelivery `json:"deliveries"`      // empty without `alerts.manage`
	MoreDeliveries  int             `json:"more_deliveries"` // that are not in the list
}

// AlertDelivery is what a destination got of an alert, or did not.
type AlertDelivery struct {
	Destination string    `json:"destination"`
	Change      int       `json:"change"`
	Event       string    `json:"event"`
	At          time.Time `json:"at"`
	Result      string    `json:"result"` // `delivered`, `refused` or `failed`
	Attempts    int       `json:"attempts"`
	Error       *string   `json:"error"`
}

// AlertRules is the answer of GET /alerts/rules.
type AlertRules struct {
	Version int64                `json:"definitions_version"` // for a change
	Rules   []EvaluatedAlertRule `json:"rules"`
}

// EvaluatedAlertRule is an alert rule, as it is in the definitions, with how
// it is now. A value that nobody set is absent and has its default.
type EvaluatedAlertRule struct {
	definitions.AlertRule
	Evaluation AlertEvaluation `json:"evaluation"`
}

// AlertEvaluation is how a rule is now.
type AlertEvaluation struct {
	State   string        `json:"state"`   // `within` only when the value is within the threshold
	Reason  *string       `json:"reason"`  // of `not_evaluated`: `memory`, `weeks`, `storage` or `missing_object`
	Basis   string        `json:"basis"`   // which calls it counts: `ended`, `started` or `now`; `state` for that of Aztarn
	From    *time.Time    `json:"from"`    // when one that is collecting evaluates
	Next    *time.Time    `json:"next"`    // when its schedule begins or ends
	Missing []string      `json:"missing"` // names of its limits that do not exist
	Weeks   int           `json:"weeks"`   // with data, of those that it compares with
	Active  int           `json:"active"`  // alerts
	Over    int           `json:"over"`    // objects beyond the limit of alerts
	Objects []AlertObject `json:"objects"` // up to 1000, only in the answer about one rule
}

// AlertObject is how a rule is for one trunk, node, tenant or group.
type AlertObject struct {
	Object notify.ItemObject `json:"object"`
	State  string            `json:"state"`
	Since  *time.Time        `json:"since"`
	Value  *AlertValue       `json:"value"` // now; null when nothing was measured
	Alert  *string           `json:"alert"` // ID
}

// AlertRuleRequest is the body of POST /alerts/rules and PUT
// /alerts/rules/{id}: a rule and the version of the definitions that was read.
type AlertRuleRequest struct {
	Version int64 `json:"definitions_version"`
	definitions.AlertRule
}

// AlertRuleChanged is the answer to a change of a rule.
type AlertRuleChanged struct {
	Version int64                  `json:"definitions_version"` // after the change
	Rule    *definitions.AlertRule `json:"rule"`                // null when it was deleted
	Ended   []EndedAlert           `json:"ended"`               // alerts that end because of the change
}

// EndedAlert names an alert.
type EndedAlert struct {
	ID     string            `json:"id"`
	Object notify.ItemObject `json:"object"`
}

// AlertPreviewRequest is the body of POST /alerts/rules/preview.
type AlertPreviewRequest struct {
	Rule definitions.AlertRule `json:"rule"` // as it would be saved
	From string                `json:"from"`
	To   string                `json:"to"`
	Last string                `json:"last"` // instead of from and to; the last 7 days by default, at most 30
	TZ   string                `json:"tz"`   // for times without an offset
}

// AlertPreview is its answer: the alerts that the rule would have had. It is
// approximate, because the statistics are by when the calls started.
type AlertPreview struct {
	From   time.Time           `json:"from"`
	To     time.Time           `json:"to"`
	Step   int                 `json:"step_s"` // of the statistics
	Basis  string              `json:"basis"`  // `started`
	Alerts []AlertPreviewAlert `json:"alerts"` // from the oldest one
	More   int                 `json:"more"`   // left out
}

// AlertPreviewAlert is an alert that there would have been.
type AlertPreviewAlert struct {
	Object    notify.ItemObject `json:"object"`
	Severity  string            `json:"severity"` // the highest that it had
	StartedAt time.Time         `json:"started_at"`
	EndedAt   *time.Time        `json:"ended_at"` // null when it still fired at the end
	Reason    *string           `json:"end_reason"`
	Highest   *AlertValue       `json:"highest"`
}

// AlertTemplates is the answer of GET /alerts/templates.
type AlertTemplates struct {
	Templates []AlertTemplate `json:"templates"`
}

// AlertTemplate is a rule that comes with the product.
type AlertTemplate struct {
	Name   string                `json:"name"`
	Title  string                `json:"title"`
	Text   string                `json:"text"`
	System bool                  `json:"system"` // about Aztarn itself: these can be enabled together
	Rule   definitions.AlertRule `json:"rule"`   // without a name
}

// AlertDestinations is the answer of GET /alerts/destinations.
type AlertDestinations struct {
	Destinations []AlertDestination `json:"destinations"`
}

// AlertDestination is where alerts are sent. The configuration has it.
type AlertDestination struct {
	Name        string     `json:"name"`
	Kind        *string    `json:"kind"`        // `alertmanager`, `zabbix` or `webhook`; null when it is not in the configuration any more
	Address     *string    `json:"address"`     // without what can be a secret
	Unencrypted bool       `json:"unencrypted"` // it crosses the network without encryption
	Tenants     []string   `json:"tenants"`     // for which it is reserved; empty for all
	Running     bool       `json:"running_signal"`
	State       string     `json:"state"` // `answers`, `silent`, `refuses`, `unknown` until something was sent, or `missing`
	Since       *time.Time `json:"since"`
	Error       *string    `json:"error"` // the last one
	ErrorAt     *time.Time `json:"error_at"`
	Queued      int        `json:"queued"`
	Dropped     uint64     `json:"dropped"`
	Rules       []string   `json:"rules"`       // names of those that use it
	NotAllowed  []string   `json:"not_allowed"` // of these, those that could send something beyond its tenants: it gets nothing of them
}

// DestinationMissing is the state of a destination that rules use and the
// configuration does not have.
const DestinationMissing = "missing"

// AlertTest is the answer of POST /alerts/destinations/{name}/test.
type AlertTest struct {
	Delivered bool    `json:"delivered"`
	Error     *string `json:"error"`
	Took      int64   `json:"took_ms"`
}

func alertEndpoints() []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	read := access.Rule{Permission: access.ViewCalls, Whole: true}
	manage := access.Rule{Permission: access.ManageAlerts, Whole: true}
	version := param{name: "definitions_version", doc: "Version of the definitions that was read.", kind: "integer"}
	return []endpoint{
		{
			method: http.MethodGet, path: "/alerts/active", doc: "The alerts that fire now, also the silenced ones. Whoever has limits sees those about their tenants, trunks and nodes.",
			rule: view, params: alertFilters, answer: ActiveAlerts{},
			serve: func(c *call) error {
				f, err := c.alertFilter()
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, c.activeAlerts(f))
			},
		},
		{
			method: http.MethodGet, path: "/alerts/{id}", doc: "An alert that fires or that ended, with its values, silences and deliveries.",
			rule: view, records: []accesslog.Action{accesslog.AlertView}, answer: AlertDetail{},
			serve: func(c *call) error {
				a, err := c.Alert(c.vars["id"])
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, c.alertDetail(a))
			},
		},
		{
			method: http.MethodGet, path: "/alerts/rules", doc: "The alert rules, with how each one is now.",
			rule: read, answer: AlertRules{},
			serve: func(c *call) error {
				list, version := c.AlertRules()
				out := AlertRules{Version: version, Rules: make([]EvaluatedAlertRule, len(list))}
				for i := range list {
					out.Rules[i] = evaluated(&list[i], false)
				}
				return c.answer(http.StatusOK, out)
			},
		},
		{
			method: http.MethodPost, path: "/alerts/rules", doc: "Adds an alert rule. The collector writes its ID. It leaves an audit record.",
			rule: manage, body: AlertRuleRequest{}, answer: AlertRuleChanged{}, status: http.StatusCreated,
			serve: func(c *call) error {
				var in AlertRuleRequest
				if err := c.body(&in); err != nil {
					return err
				}
				if in.ID != "" {
					return invalid("id is written by the collector")
				}
				return reply(c, http.StatusCreated)(c.SaveAlertRule(in.Version, in.AlertRule))
			},
		},
		{
			method: http.MethodGet, path: "/alerts/rules/{id}", doc: "An alert rule with the present value of each object.",
			rule: read, answer: EvaluatedAlertRule{},
			serve: func(c *call) error {
				list, _ := c.AlertRules()
				for i := range list {
					if list[i].ID == c.vars["id"] {
						return c.answer(http.StatusOK, evaluated(&list[i], true))
					}
				}
				return errcode.New(errcode.AlertNotFound)
			},
		},
		{
			method: http.MethodPut, path: "/alerts/rules/{id}", doc: "Replaces an alert rule. Its alerts go on when nothing that it measures changes. It leaves an audit record.",
			rule: manage, body: AlertRuleRequest{}, answer: AlertRuleChanged{},
			serve: func(c *call) error {
				var in AlertRuleRequest
				if err := c.body(&in); err != nil {
					return err
				}
				if in.ID != "" && in.ID != c.vars["id"] {
					return invalid("id is that of another rule")
				}
				in.ID = c.vars["id"]
				return reply(c, http.StatusOK)(c.SaveAlertRule(in.Version, in.AlertRule))
			},
		},
		{
			method: http.MethodDelete, path: "/alerts/rules/{id}", doc: "Deletes an alert rule and ends its alerts. It leaves an audit record.",
			rule: manage, params: []param{version}, answer: AlertRuleChanged{},
			serve: func(c *call) error {
				v, err := c.version()
				if err != nil {
					return err
				}
				return reply(c, http.StatusOK)(c.DeleteAlertRule(v, c.vars["id"]))
			},
		},
		{
			method: http.MethodPost, path: "/alerts/rules/preview", doc: "The alerts that a rule would have had, from the stored statistics. Nothing is saved or sent.",
			rule: manage, records: []accesslog.Action{accesslog.Search}, body: AlertPreviewRequest{}, answer: AlertPreview{},
			serve: func(c *call) error {
				var in AlertPreviewRequest
				if err := c.body(&in); err != nil {
					return err
				}
				p, r, err := c.PreviewAlertRule(in.Rule, query.RangeText{From: in.From, To: in.To, Last: in.Last, Zone: in.TZ})
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, preview(p, r))
			},
		},
		{
			method: http.MethodGet, path: "/alerts/templates", doc: "The rules that come with the product, to begin with. None does anything until it is saved as a rule.",
			rule: manage, answer: AlertTemplates{},
			serve: func(c *call) error {
				l := i18n.For(i18n.Fallback)
				out := AlertTemplates{}
				for _, t := range definitions.AlertTemplates() {
					out.Templates = append(out.Templates, AlertTemplate{Name: t.Name, Title: l.T(t.Title()), Text: l.T(t.Text()), System: t.System, Rule: t.Rule})
				}
				return c.answer(http.StatusOK, out)
			},
		},
		{
			method: http.MethodGet, path: "/alerts/destinations", doc: "Where alerts can be sent, and how each destination is. The configuration has them.",
			rule: manage, answer: AlertDestinations{},
			serve: func(c *call) error {
				return c.answer(http.StatusOK, AlertDestinations{Destinations: c.AlertDestinations()})
			},
		},
		{
			method: http.MethodPost, path: "/alerts/destinations/{name}/test", doc: "Sends a test to a destination and waits for its result, 10 seconds at most. It leaves an audit record.",
			rule: manage, answer: AlertTest{},
			serve: func(c *call) error {
				t, err := c.TestAlertDestination(c.vars["name"])
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, AlertTest{Delivered: t.Delivered, Error: text(t.Error), Took: t.Took.Milliseconds()})
			},
		},
	}
}

var alertFilters = []param{
	{name: "severity", doc: "`info`, `notice`, `warning` or `critical`.", many: true},
	{name: "rule", doc: "ID or name of a rule.", many: true},
	{name: "trunk", doc: "Name of a trunk.", many: true},
	{name: "node", doc: "Name of a node.", many: true},
	{name: "tenant", doc: "Name of a tenant.", many: true},
}

// alertFilter reads the filters of a list of alerts.
func (c *call) alertFilter() (alerts.Filter, error) {
	f := alerts.Filter{Severities: c.params["severity"], Rules: c.params["rule"], Trunks: c.params["trunk"], Nodes: c.params["node"], Tenants: c.params["tenant"]}
	for _, s := range f.Severities {
		if !slices.Contains(alerts.Severities, s) {
			return f, invalid("severity is not one of " + strings.Join(alerts.Severities, ", "))
		}
	}
	return f, nil
}

func (c *call) version() (int64, error) {
	n, err := strconv.ParseInt(c.params.Get("definitions_version"), 10, 64)
	if err != nil {
		return 0, invalid("definitions_version must have the version that was read")
	}
	return n, nil
}

// Alerts returns those that fire and that the caller may see, the latest
// first.
func (c *Caller) Alerts(f alerts.Filter) []alerts.Alert {
	list := slices.DeleteFunc(c.s.o.Alerts.Engine.Alerts(), func(a alerts.Alert) bool { return !a.Visible(c.scope) || !f.Match(&a) })
	for i := range list {
		list[i].Withhold(c.scope)
	}
	return list
}

// Alert returns one that fires or that ended, and records it.
func (c *Caller) Alert(id string) (*alerts.Alert, error) {
	a, err := c.alert(id)
	rec := accesslog.Record{Action: accesslog.AlertView, Object: &accesslog.Object{Alert: clip(id)}}
	if a != nil {
		rec.Object.Rule = a.Rule
	}
	if err = c.recordOutcome(rec, err); err != nil {
		return nil, err
	}
	return a, nil
}

func (c *Caller) alert(id string) (*alerts.Alert, error) {
	a, ok := c.s.o.Alerts.Engine.Alert(id)
	if !ok {
		ctx, cancel := context.WithTimeout(c.ctx, historyWithin)
		defer cancel()
		var err error
		if a, ok, err = c.s.o.Alerts.History.Find(ctx, id); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				err = errcode.New(errcode.SearchNoProgress)
			}
			return nil, err
		}
	}
	if !ok || !a.Visible(c.scope) {
		return nil, errcode.New(errcode.AlertNotFound)
	}
	a.Withhold(c.scope)
	return &a, nil
}

// WatchAlerts tells whenever the alerts can have changed, until stop is called.
func (c *Caller) WatchAlerts() (wake <-chan struct{}, stop func()) {
	return c.s.o.Alerts.Engine.Watch()
}

// AlertsEvaluated is when the rules were evaluated last; zero before.
func (c *Caller) AlertsEvaluated() time.Time {
	at, _ := c.s.o.Alerts.Engine.Evaluated()
	return at
}

func (c *Caller) activeAlerts(f alerts.Filter) *ActiveAlerts {
	list := c.Alerts(f)
	out := &ActiveAlerts{Alerts: make([]Alert, len(list)), EvaluatedAt: at(c.AlertsEvaluated()), HighestSeverity: text(alerts.Highest(list))}
	w := c.alertWriter()
	for i := range list {
		out.Alerts[i] = w.alert(&list[i])
	}
	return out
}

// alertWriter writes alerts in English, as everything of the API.
type alertWriter struct {
	texts  *notify.Texts
	public string
}

func (c *Caller) alertWriter() alertWriter {
	return alertWriter{notify.NewTexts(i18n.Fallback), c.s.o.Alerts.Public()}
}

func (w alertWriter) alert(a *alerts.Alert) Alert {
	return Alert{
		Item: notify.ItemOf(a, a.Change, "", w.texts, w.public), State: a.State, ConditionSince: a.ConditionSince.UTC(), Silence: text(a.Silence),
		First: alertValue(a.Basis, a.First), Highest: alertValue(a.Basis, a.Highest), Last: alertValue(a.Basis, a.Last), Link: text(a.Link.Path()), HighestLink: linkPath(a.HighestLink),
	}
}

func linkPath(l *alerts.Link) *string {
	if l == nil {
		return nil
	}
	return text(l.Path())
}

func alertValue(b definitions.Basis, v *alerts.Value) *AlertValue {
	if v == nil {
		return nil
	}
	out := &AlertValue{Value: v.Value, Unit: text(v.Unit), Measured: v.Measured, Usual: v.Usual, At: v.At.UTC()}
	if b != definitions.BasisState {
		out.Calls, out.Matching = &v.Calls, &v.Matching
	}
	return out
}

func alertObject(o alerts.Object) notify.ItemObject {
	return notify.ItemObject{Kind: o.Kind, Name: text(o.Name), Tenant: text(o.Tenant)}
}

func (c *Caller) alertDetail(a *alerts.Alert) *AlertDetail {
	out := &AlertDetail{Alert: c.alertWriter().alert(a), HighestSeverity: cmp.Or(a.HighestSeverity, a.Severity), Silences: append([]string{}, a.Silences...), Deliveries: []AlertDelivery{}}
	if c.ManagesAlerts() {
		out.MoreDeliveries = a.MoreDeliveries
		for _, d := range a.Deliveries {
			out.Deliveries = append(out.Deliveries, AlertDelivery{Destination: d.Destination, Change: d.Change, Event: d.Event, At: d.At.UTC(), Result: d.Result, Attempts: d.Attempts, Error: text(d.Error)})
		}
	}
	return out
}

// ManagesAlerts tells whether the caller can change the rules, and see where
// alerts are sent.
func (c *Caller) ManagesAlerts() bool { return c.scope.All() && c.who.Can(access.ManageAlerts) }

// AlertRuleNow is a rule and how it is.
type AlertRuleNow struct {
	definitions.AlertRule
	Now alerts.RuleState
}

// AlertRules returns the rules in the order of the definitions, whose version
// it also returns.
func (c *Caller) AlertRules() ([]AlertRuleNow, int64) {
	doc := c.InUse().Document()
	states := map[string]alerts.RuleState{}
	for _, s := range c.s.o.Alerts.Engine.Rules() {
		states[s.Rule] = s
	}
	out := make([]AlertRuleNow, len(doc.Alerts.Rules))
	for i := range doc.Alerts.Rules {
		r := &doc.Alerts.Rules[i]
		s, ok := states[r.ID]
		if !ok { // the definitions changed meanwhile
			s = alerts.RuleState{Rule: r.ID, State: alerts.StateDisabled}
			if r.Enabled {
				s.State = alerts.StateCollecting
			}
		}
		out[i] = AlertRuleNow{*r, s}
	}
	return out, doc.Version
}

func evaluated(r *AlertRuleNow, objects bool) EvaluatedAlertRule {
	s := &r.Now
	out := EvaluatedAlertRule{AlertRule: r.AlertRule, Evaluation: AlertEvaluation{
		State: s.State, Reason: text(s.Reason), Basis: string(r.Basis()), From: at(s.From), Next: at(s.Next), Missing: append([]string{}, s.Gone...),
		Weeks: s.Weeks, Active: s.Active, Over: s.Over, Objects: []AlertObject{},
	}}
	if objects {
		for i := range s.Objects {
			o := &s.Objects[i]
			out.Evaluation.Objects = append(out.Evaluation.Objects, AlertObject{Object: alertObject(o.Object), State: o.State, Since: at(o.Since), Value: alertValue(r.Basis(), o.Value), Alert: text(o.Alert)})
		}
	}
	return out
}

// SaveAlertRule adds a rule, or replaces the one with its ID. version is that
// of the definitions that were read.
func (c *Caller) SaveAlertRule(version int64, r definitions.AlertRule) (*AlertRuleChanged, error) {
	next := c.InUse().Document().Clone()
	i := len(next.Alerts.Rules)
	var was *definitions.AlertRule
	if r.ID == "" {
		next.Alerts.Rules = append(next.Alerts.Rules, r)
	} else {
		if i = slices.IndexFunc(next.Alerts.Rules, func(x definitions.AlertRule) bool { return x.ID == r.ID }); i < 0 {
			return nil, errcode.New(errcode.AlertNotFound)
		}
		was = new(next.Alerts.Rules[i])
		next.Alerts.Rules[i] = r
	}
	var unknown definitions.Errors
	for j, name := range r.Destinations {
		if !c.hasDestination(name) && (was == nil || !slices.Contains(was.Destinations, name)) {
			unknown = append(unknown, definitions.Error{Path: fmt.Sprintf("destinations[%d]", j), Key: i18n.Key("definitions.error.no_name"), Args: []any{name}})
		}
	}
	if len(unknown) > 0 {
		return nil, invalidRule(unknown)
	}
	return c.changeRule(version, next, was, func(d *definitions.Document) *definitions.AlertRule {
		return &d.Alerts.Rules[i]
	}, i)
}

// DeleteAlertRule deletes a rule.
func (c *Caller) DeleteAlertRule(version int64, id string) (*AlertRuleChanged, error) {
	next := c.InUse().Document().Clone()
	i := slices.IndexFunc(next.Alerts.Rules, func(x definitions.AlertRule) bool { return x.ID == id })
	if i < 0 {
		return nil, errcode.New(errcode.AlertNotFound)
	}
	was := next.Alerts.Rules[i]
	next.Alerts.Rules = slices.Delete(next.Alerts.Rules, i, i+1)
	return c.changeRule(version, next, &was, func(*definitions.Document) *definitions.AlertRule { return nil }, -1)
}

func (c *Caller) changeRule(version int64, next *definitions.Document, was *definitions.AlertRule, find func(*definitions.Document) *definitions.AlertRule, i int) (*AlertRuleChanged, error) {
	d, err := c.changeDefinitions(version, next, false, admin.ActionDefinitionsChange)
	if err != nil {
		return nil, ruleError(err, i)
	}
	out := &AlertRuleChanged{Version: d.Version, Rule: find(&d.Document), Ended: []EndedAlert{}}
	if was != nil && was.Enabled && (out.Rule == nil || !definitions.SameAlerts(was, out.Rule)) {
		for _, a := range c.Alerts(alerts.Filter{Rules: []string{was.ID}}) {
			if a.Rule == was.ID {
				out.Ended = append(out.Ended, EndedAlert{a.ID, alertObject(a.Object)})
			}
		}
	}
	return out, nil
}

// ruleError tells an error of the definitions as one of the rule in a
// position.
func ruleError(err error, i int) error {
	list, ok := errors.AsType[definitions.Errors](err)
	if !ok || len(list) == 0 {
		return err
	}
	if e := &list[0]; !slices.ContainsFunc(list, func(e definitions.Error) bool { return !e.Limit }) && strings.HasPrefix(e.Path, "alerts") {
		return errcode.Wrap(errcode.AlertRuleLimit, list, e.Args[len(e.Args)-1])
	}
	prefix := fmt.Sprintf("alerts.rules[%d].", i)
	out := slices.Clone(list)
	for j := range out {
		e := &out[j]
		path, ours := strings.CutPrefix(e.Path, prefix)
		if !ours {
			return err // of something else
		}
		if e.Path = path; path == "name" && e.Key == i18n.Key("definitions.error.repeated") {
			return errcode.Wrap(errcode.AlertRuleExists, out, e.Args[0])
		}
	}
	return invalidRule(out)
}

func invalidRule(list definitions.Errors) error {
	var paths []string
	for i := range list {
		if p := list[i].Path; len(paths) < 5 && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return errcode.Wrap(errcode.AlertRuleInvalid, list, strings.Join(paths, ", "))
}

// PreviewAlertRule tries a rule in the past, and records it.
func (c *Caller) PreviewAlertRule(r definitions.AlertRule, rt query.RangeText) (*alerts.Preview, query.Range, error) {
	a, now := c.s.o.Alerts, c.s.o.Clock.Now()
	span, err := rt.Parse(now, DefaultPreviewRange)
	if err != nil {
		return nil, span, err
	}
	if span.To.Sub(span.From) > MaxPreviewRange {
		return nil, span, errcode.New(errcode.SearchRangeTooLong, query.Days(MaxPreviewRange))
	}
	doc := *c.InUse().Document()
	r.ID, r.Name = "", cmp.Or(strings.TrimSpace(r.Name), "preview")
	doc.Alerts.Rules = []definitions.AlertRule{r}
	if err := c.s.o.Definitions.Check(doc.Version, &doc); err != nil {
		return nil, span, ruleError(err, 0)
	}
	if !alerts.CanPreview(&r) {
		return nil, span, errcode.New(errcode.AlertWithoutPreview, string(r.Basis()))
	}
	if a.Past == nil {
		return nil, span, errcode.New(errcode.APIStorageNotAvailable)
	}
	who := c.who.Ref()
	if !c.s.previews.begin(who) {
		return nil, span, errcode.New(errcode.AlertBusy)
	}
	defer c.s.previews.end(who)
	if err := c.record(accesslog.Record{Action: accesslog.Search, Object: &accesslog.Object{Rule: r.Name, From: &span.From, To: &span.To}}); err != nil {
		return nil, span, err
	}
	out, err := alerts.NewPreview(c.ctx, alerts.PreviewOptions{
		Rule: r, Set: c.InUse(), Past: a.Past, Nodes: a.Facts().Nodes, From: span.From, To: span.To, Zone: a.Zone, Settings: a.Settings(),
		Minutes: span.To.Sub(span.From) <= previewMinutes && now.Sub(span.From) <= a.Minutes()-previewLead,
	})
	if errors.Is(err, context.DeadlineExceeded) {
		err = errcode.New(errcode.SearchNoProgress)
	}
	return out, span, err
}

func preview(p *alerts.Preview, r query.Range) *AlertPreview {
	out := &AlertPreview{From: r.From, To: r.To, Step: int(p.Step / time.Second), Basis: string(definitions.BasisStarted), Alerts: make([]AlertPreviewAlert, len(p.Alerts)), More: p.More}
	for i := range p.Alerts {
		a := &p.Alerts[i]
		out.Alerts[i] = AlertPreviewAlert{Object: alertObject(a.Object), Severity: cmp.Or(a.HighestSeverity, a.Severity), StartedAt: a.StartedAt.UTC(), EndedAt: a.EndedAt, Reason: text(a.EndReason), Highest: alertValue(a.Basis, a.Highest)}
	}
	return out
}

func (c *Caller) hasDestination(name string) bool {
	return slices.ContainsFunc(c.s.o.Alerts.Destinations(), func(d config.AlertDestination) bool { return d.Name == name })
}

// AlertDestinations returns those of the configuration, and then those that
// rules use and are not there any more.
func (c *Caller) AlertDestinations() []AlertDestination {
	set := c.InUse()
	uses, beyond := map[string][]string{}, map[string][]string{}
	rules := set.Document().Alerts.Rules
	for i := range rules {
		for _, d := range rules[i].Destinations {
			uses[d] = append(uses[d], rules[i].Name)
		}
	}
	for _, d := range c.s.o.Alerts.Destinations() {
		for i := range rules {
			if r := &rules[i]; len(d.Tenants) > 0 && slices.Contains(r.Destinations, d.Name) && !set.Within(r, d.Tenants) {
				beyond[d.Name] = append(beyond[d.Name], r.Name)
			}
		}
	}
	states := map[string]notify.Status{}
	for _, s := range c.s.o.Alerts.Hub.Status() {
		states[s.Name] = s
	}
	out := []AlertDestination{}
	for _, d := range c.s.o.Alerts.Destinations() {
		s := states[d.Name]
		out = append(out, AlertDestination{
			Name: d.Name, Kind: &d.Kind, Address: text(d.Where()), Unencrypted: d.Unencrypted(), Tenants: append([]string{}, d.Tenants...), Running: d.RunningSignal,
			State: cmp.Or(s.State, notify.StateUnknown), Since: at(s.Since), Error: text(s.Error), ErrorAt: at(s.ErrorAt), Queued: s.Queued, Dropped: s.Dropped, Rules: append([]string{}, uses[d.Name]...), NotAllowed: append([]string{}, beyond[d.Name]...),
		})
		delete(uses, d.Name)
	}
	n := len(out)
	for name, list := range uses {
		out = append(out, AlertDestination{Name: name, State: DestinationMissing, Tenants: []string{}, Rules: list, NotAllowed: []string{}})
	}
	slices.SortFunc(out[n:], func(a, b AlertDestination) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// TestAlertDestination sends a test. The record is written before.
func (c *Caller) TestAlertDestination(name string) (notify.Tested, error) {
	return c.s.o.Alerts.Hub.Test(c.ctx, name, func() error { return c.s.o.Admin.Record(c.actor(), admin.ActionDestinationTest, name) })
}

// at is a time of an answer; null when there is none.
func at(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return new(t.UTC())
}
