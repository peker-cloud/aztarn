// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// everyAlert has a value in each field that its type takes.
const everyAlert = `{"id": "a1b2c3d4e5f60718", "name": "SRD by trunk", "template": "srd", "enabled": true, "type": "metric",
 "parameters": {"metric": "srd", "percentile": 90}, "limits": {"tenants": ["customer-a"], "trunks": ["carrier-a", "carrier-b"], "nodes": ["edge-a"], "destinations": ["mobile"]},
 "by": "trunk", "window": 600, "for": 0, "recover_after": 60, "warning": 4, "critical": 8, "minimum_calls": 30, "destinations": ["noc", "chat"],
 "schedule": [{"days": ["mon", "fri"], "from": "22:00", "to": "06:00", "zone": "Europe/Madrid"}], "reminder": 900, "note": "Call the carrier\nfirst"}`

func alertErrs(t *testing.T, rules ...string) string {
	t.Helper()
	d := &Document{}
	if err := json.Unmarshal([]byte(`{"format": 1, "alerts": {"rules": [`+strings.Join(rules, ",")+`]}}`), d); err != nil {
		t.Fatal(err)
	}
	err := Validate(d)
	var list Errors
	if err != nil && !errors.As(err, &list) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		out = append(out, strings.TrimPrefix(e.Path, "alerts.rules[0]."))
	}
	return strings.Join(out, " ")
}

// Each type with a document that is accepted, and with one that is not.
//
// Requirements: 009/FR-002, 009/FR-003
func TestAlertTypes(t *testing.T) {
	const value, state = `, "warning": 5`, ``
	valid := map[string]string{
		AlertMetric: `"parameters": {"metric": "asr"}, "critical": 40, "warning": 60, "minimum_calls": 1`, AlertAttempts: `"parameters": {"direction": "below"}` + value,
		AlertConcurrency: `"parameters": {"direction": "above"}, "by": "all"` + value, AlertCodes: `"parameters": {"codes": ["5xx", "408"], "share": true}` + value,
		AlertFindings: `"parameters": {"finding": "media.loss", "at_least": "warning"}` + value, AlertMediaInProgress: `"warning": 10, "critical": 50`,
		AlertChangeBefore:     `"parameters": {"metric": "attempts", "direction": "below"}, "warning": -30, "critical": -50`,
		AlertChangeWeeks:      `"parameters": {"metric": "codes", "codes": ["503"], "direction": "above", "weeks": 3, "minimum_weeks": 3}, "window": 1800, "warning": 100`,
		AlertDestinationSpike: `"parameters": {"attempts": 10, "weeks": 1}, "warning": 3, "limits": {"nodes": ["edge-a"]}`,
		AlertNoCalls:          `"parameters": {"usual": 5}, "severity": "critical", "window": 900`,
		AlertNodeSilent:       `"parameters": {"after": 60, "leave_out": ["edge-b"]}, "limits": {"nodes": ["edge-a"]}`,
		AlertClockOffset:      `"parameters": {"above": 250}`, AlertAgentDrops: `"window": 60`, AlertCollectorDrops: state, AlertWriteQueue: `"parameters": {"above": 90}`,
		AlertDiskSpace: `"parameters": {"below": 5}, "severity": "info"`, AlertCertificate: `"parameters": {"within": 3600}`,
	}
	invalid := map[string][2]string{
		AlertMetric:           {`"parameters": {"metric": "attempts"}` + value, "parameters.metric"},
		AlertAttempts:         {`"warning": 5`, "parameters.direction"},
		AlertConcurrency:      {`"parameters": {"direction": "above"}, "by": "destination"` + value, "by"},
		AlertCodes:            {`"warning": 5`, "parameters.codes"},
		AlertFindings:         {`"parameters": {"finding": "media.x", "at_least": "low"}` + value, "parameters.finding parameters.at_least"},
		AlertMediaInProgress:  {`"window": 300` + value, "window"},
		AlertChangeBefore:     {`"parameters": {"metric": "asr", "direction": "above", "weeks": 2}` + value, "parameters.weeks"},
		AlertChangeWeeks:      {`"parameters": {"metric": "asr", "direction": "above", "weeks": 1, "minimum_weeks": 2}, "window": 600` + value, "parameters.minimum_weeks window"},
		AlertDestinationSpike: {`"by": "trunk", "warning": 0.5`, "by warning"},
		AlertNoCalls:          {`"warning": 5`, "warning"},
		AlertNodeSilent:       {`"parameters": {"after": 59}, "by": "node"`, "parameters.after by"},
		AlertClockOffset:      {`"parameters": {"below": 250}`, "parameters.below"},
		AlertAgentDrops:       {`"window": 59`, "window"},
		AlertCollectorDrops:   {`"limits": {"nodes": ["edge-a"]}`, "limits.nodes"},
		AlertWriteQueue:       {`"parameters": {"above": 101}`, "parameters.above"},
		AlertDiskSpace:        {`"severity": "low"`, "severity"},
		AlertCertificate:      {`"parameters": {"within": 60}`, "parameters.within"},
	}
	for i := range AlertTypes {
		name := AlertTypes[i].Name
		rule := func(rest string) string {
			if rest != "" {
				rest = ", " + rest
			}
			return fmt.Sprintf(`{"name": "x", "type": %q%s}`, name, rest)
		}
		if got := alertErrs(t, rule(valid[name])); got != "" {
			t.Errorf("%s: %s", name, got)
		}
		bad, ok := invalid[name]
		if !ok {
			bad = [2]string{`"warning": 1, "minimum_calls": 5`, "minimum_calls warning"}
		}
		if got := alertErrs(t, rule(bad[0])); got != bad[1] {
			t.Errorf("%s: %q, want %q", name, got, bad[1])
		}
	}
	if len(AlertTypes) != 25 || TypeOf("x") != nil {
		t.Errorf("%d types", len(AlertTypes))
	}
}

// Requirements: 009/FR-003, 009/FR-030, 009/FR-031
func TestAlertFields(t *testing.T) {
	const rest = `"type": "metric", "parameters": {"metric": "asr"}, "warning": 50`
	list := func(n int, format string) string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf(format, i))
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	const part = `{"days": ["mon"], "from": "08:00", "to": "18:00", "zone": "UTC"}`
	for _, c := range []struct{ name, rule, want string }{
		{"every field", everyAlert, ""},
		{"type", `{"name": "x", "type": "y"}`, "type"},
		{"no name", `{` + rest + `}`, "name"},
		{"100 characters", `{"name": "` + strings.Repeat("ñ", 100) + `", ` + rest + `}`, ""},
		{"101 characters", `{"name": "` + strings.Repeat("ñ", 101) + `", ` + rest + `}`, "name"},
		{"spaces around", `{"name": " x", ` + rest + `}`, "name"},
		{"control character", `{"name": "a\tb", ` + rest + `}`, "name"},
		{"id", `{"id": "1", "name": "x", ` + rest + `}`, "id"},
		{"template", `{"template": "A b", "name": "x", ` + rest + `}`, "template"},
		{"no threshold", `{"name": "x", "type": "metric", "parameters": {"metric": "asr"}}`, "warning"},
		{"equal thresholds", `{"name": "x", "critical": 50, ` + rest + `}`, ""},
		{"below: the critical one is higher", `{"name": "x", "critical": 51, ` + rest + `}`, "critical"},
		{"above: the critical one is lower", `{"name": "x", "type": "metric", "parameters": {"metric": "loss"}, "warning": 3, "critical": 2}`, "critical"},
		{"outside its range", `{"name": "x", "type": "metric", "parameters": {"metric": "mos_p50"}, "warning": 0.9}`, "warning"},
		{"severity beside a value", `{"name": "x", "severity": "info", ` + rest + `}`, "severity"},
		{"percentile", `{"name": "x", "type": "metric", "parameters": {"metric": "jitter", "percentile": 100}, "warning": 30}`, "parameters.percentile"},
		{"percentile of a share", `{"name": "x", "type": "metric", "parameters": {"metric": "asr", "percentile": 90}, "warning": 30}`, "parameters.percentile"},
		{"window", `{"name": "x", "window": 60, ` + rest + `}`, ""},
		{"short window", `{"name": "x", "window": 59, ` + rest + `}`, "window"},
		{"long window", `{"name": "x", "window": 3601, ` + rest + `}`, "window"},
		{"durations", `{"name": "x", "for": 86401, "recover_after": -1, ` + rest + `}`, "for recover_after"},
		{"calls", `{"name": "x", "minimum_calls": 1000001, ` + rest + `}`, "minimum_calls"},
		{"calls of a number", `{"name": "x", "minimum_calls": 5, "type": "attempts", "parameters": {"direction": "above"}, "warning": 50}`, "minimum_calls"},
		{"codes", `{"name": "x", "type": "codes", "parameters": {"codes": ["7xx", "99", "503", "503"]}, "warning": 50}`, "parameters.codes[0] parameters.codes[1] parameters.codes[3]"},
		{"reminder", `{"name": "x", "reminder": 899, ` + rest + `}`, "reminder"},
		{"note", `{"name": "x", "note": "` + strings.Repeat("a", 501) + `", ` + rest + `}`, "note"},
		{"100 names", `{"name": "x", "limits": {"trunks": ` + list(100, `"t-%d"`) + `}, ` + rest + `}`, ""},
		{"101 names", `{"name": "x", "limits": {"trunks": ` + list(101, `"t-%d"`) + `}, ` + rest + `}`, "limits.trunks"},
		{"one name twice", `{"name": "x", "limits": {"nodes": ["a", "a"]}, ` + rest + `}`, "limits.nodes[1]"},
		{"17 destinations", `{"name": "x", "destinations": ` + list(17, `"d-%d"`) + `, ` + rest + `}`, "destinations"},
		{"search", `{"name": "x", "limits": {"query": "code:503 ua:softphone"}, ` + rest + `}`, ""},
		{"search and names", `{"name": "x", "limits": {"query": "code:503", "nodes": ["a"]}, ` + rest + `}`, "limits.query"},
		{"search that cannot be read", `{"name": "x", "limits": {"query": "code:"}, ` + rest + `}`, "limits.query"},
		{"search that needs what is not known yet", `{"name": "x", "limits": {"query": "group:0190b5a4-7b1c-7d2e-8f00-000000000001"}, ` + rest + `}`, "limits.query"},
		{"search of calls that started", `{"name": "x", "type": "attempts", "parameters": {"direction": "above"}, "warning": 5, "limits": {"query": "from:5550100"}}`, "limits.query"},
		{"7 parts of a week", `{"name": "x", "schedule": ` + "[" + strings.Repeat(part+",", 6) + part + "]" + `, ` + rest + `}`, ""},
		{"previous weeks of a trunk to a group", `{"name": "x", "type": "destination_spike", "warning": 3, "limits": {"trunks": ["carrier-a"]}}`, "limits"},
		{"previous weeks of a tenant on a node to a group", `{"name": "x", "type": "destination_spike", "warning": 3, "limits": {"tenants": ["customer-a"], "nodes": ["edge-a"]}}`, "limits"},
		{"no days", `{"name": "x", "schedule": [{"days": [], "from": "8:00", "to": "24:00", "zone": "Nowhere/Here"}], ` + rest + `}`, "schedule[0].days schedule[0].from schedule[0].to schedule[0].zone"},
		{"days", `{"name": "x", "schedule": [{"days": ["mon", "mon", "Mon"], "from": "08:00", "to": "08:00", "zone": "Local"}], ` + rest + `}`, "schedule[0].days[1] schedule[0].days[2] schedule[0].zone"},
	} {
		if got := alertErrs(t, c.rule); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := alertErrs(t, everyAlert, strings.Replace(everyAlert, "SRD", "srd", 1)); got != "alerts.rules[1].name alerts.rules[1].id" {
		t.Errorf("the same name and id: %q", got)
	}
	var queries []string
	for i := range 51 {
		queries = append(queries, fmt.Sprintf(`{"name": "x%d", "enabled": true, "limits": {"query": "code:503"}, %s}`, i, rest))
	}
	if got := alertErrs(t, queries...); got != "alerts.rules" {
		t.Errorf("51 searches: %q", got)
	}
	if got := alertErrs(t, queries[:50]...); got != "" {
		t.Errorf("50 searches: %q", got)
	}
}

// Requirements: 009/FR-003
func TestAlertDefaults(t *testing.T) {
	for text, want := range map[string]string{
		`{"type": "metric", "parameters": {"metric": "srd"}}`:                                     "5m0s 5m0s 5m0s 50 trunk ended s false",
		`{"type": "attempts", "parameters": {"direction": "below"}, "for": 0}`:                    "5m0s 0s 5m0s 0 trunk started  true",
		`{"type": "codes", "parameters": {"codes": ["503"], "share": true}}`:                      "5m0s 5m0s 5m0s 50 trunk ended % false",
		`{"type": "change_weeks", "parameters": {"metric": "attempts", "direction": "below"}}`:    "15m0s 5m0s 5m0s 50 trunk started % true",
		`{"type": "destination_spike"}`:                                                           "15m0s 5m0s 5m0s 0 destination started x false",
		`{"type": "concurrency", "parameters": {"direction": "above"}, "by": "all", "window": 0}`: "5m0s 5m0s 5m0s 0 all now  false",
		`{"type": "disk_space"}`: "5m0s 5m0s 5m0s 0  state  false",
	} {
		r := &AlertRule{}
		if err := json.Unmarshal([]byte(text), r); err != nil {
			t.Fatal(err)
		}
		m, _ := r.Threshold()
		if got := fmt.Sprintf("%v %v %v %d %s %s %s %v", r.WindowTime(), r.ForTime(), r.RecoverTime(), r.Calls(), r.Division(), r.Basis(), m.Unit, m.Under); got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
	r := &AlertRule{Type: AlertDiskSpace}
	if r.LimitInUse() != 15 || r.AlertSeverity() != "warning" {
		t.Error(r.LimitInUse(), r.AlertSeverity())
	}
	if w, least := (&AlertParameters{Weeks: 1}).WeeksInUse(); w != 1 || least != 1 {
		t.Error(w, least)
	}
}

// Requirements: 009/FR-003, 009/FR-012
func TestSameAlerts(t *testing.T) {
	r := parse(t, every).Alerts.Rules[0]
	for name, c := range map[string]struct {
		change func(*AlertRule)
		same   bool
	}{
		"name":     {func(r *AlertRule) { r.Name, r.Note = "other", "" }, true},
		"who":      {func(r *AlertRule) { r.Destinations, r.Reminder = nil, 0 }, true},
		"end":      {func(r *AlertRule) { r.Schedule = []AlertSchedule{r.Schedule[0]}; r.Schedule[0].To = "07:00" }, true},
		"begin":    {func(r *AlertRule) { r.Schedule = []AlertSchedule{r.Schedule[0]}; r.Schedule[0].From = "21:00" }, false},
		"value":    {func(r *AlertRule) { r.Warning = new(4.5) }, false},
		"duration": {func(r *AlertRule) { r.For = new(60) }, false},
		"limits":   {func(r *AlertRule) { r.Limits.Trunks = r.Limits.Trunks[:1] }, false},
		"disabled": {func(r *AlertRule) { r.Enabled = false }, false},
	} {
		next := r
		c.change(&next)
		if SameAlerts(&r, &next) != c.same {
			t.Errorf("%s: want %v", name, c.same)
		}
	}
	if r.Schedule[0].To != "06:00" {
		t.Error("the rule changed")
	}
	// A form writes the defaults, and the rule is the same.
	bare, written := AlertRule{Type: AlertMetric, Parameters: AlertParameters{Metric: "jitter"}, Warning: new(8000.0)}, AlertRule{
		Type: AlertMetric, Parameters: AlertParameters{Metric: "jitter", Percentile: 95}, By: ByTrunk, Warning: new(8000.0), Window: 300, For: new(DefaultAlertFor), RecoverAfter: new(DefaultAlertFor), MinimumCalls: DefaultMinimumCalls,
	}
	if !SameAlerts(&bare, &written) {
		t.Error("the defaults make another rule")
	}
	silent, after := AlertRule{Type: AlertNodeSilent}, TypeOf(AlertNodeSilent).Default
	if !SameAlerts(&silent, &AlertRule{Type: AlertNodeSilent, Severity: "warning", Parameters: AlertParameters{After: &after}}) || silent.Parameters.After != nil {
		t.Error("the defaults of a condition make another rule")
	}
}

func alertStore(t *testing.T) *Store {
	t.Helper()
	st, err := state.Open(private(t))
	if err != nil {
		t.Fatal(err)
	}
	return Open(st, clock.NewFake(time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)))
}

func noRecord(_, _ *Document) error { return nil }

// Many long rules reach the limit of their section, and the rest of the
// document can still be changed.
//
// Requirements: 009/FR-003, 009/FR-016, 009/FR-027
func TestAlertRulesLeaveRoom(t *testing.T) {
	s := alertStore(t)
	next := s.Current().Document().Clone()
	add := func(n int) {
		for range n {
			next.Alerts.Rules = append(next.Alerts.Rules, AlertRule{Name: fmt.Sprintf("rule %d", len(next.Alerts.Rules)), Type: AlertDiskSpace, Note: strings.Repeat("a", 500)})
		}
	}
	add(MaxAlertRules)
	set, err := s.Change(0, "somebody", next, noRecord)
	if err != nil {
		t.Fatal(err)
	}
	next = set.Document().Clone()
	add(1)
	if err := s.Check(1, next); !errcode.Is(err, errcode.DefinitionsLimit) {
		t.Errorf("501 rules: %v", err)
	}
	next.Alerts.Rules = next.Alerts.Rules[:MaxAlertRules]
	for i := range next.Alerts.Rules {
		next.Alerts.Rules[i].Note = strings.Repeat("ñ", 500)
	}
	if err := s.Check(1, next); !errcode.Is(err, errcode.DefinitionsLimit) || !strings.Contains(err.Error(), "512") {
		t.Errorf("long rules: %v", err)
	}
	next = set.Document().Clone()
	next.Trunks = []Trunk{{Name: "carrier-a", Matches: []Match{{Network: "192.0.2.1"}}}}
	if _, err := s.Change(1, "somebody", next, noRecord); err != nil {
		t.Errorf("a trunk beside the rules: %v", err)
	}
}

// Requirements: 009/FR-003, 009/FR-013, 009/FR-016
func TestAlertRuleChanges(t *testing.T) {
	s := alertStore(t)
	d := s.Current().Document().Clone()
	d.Trunks = []Trunk{{Name: "carrier-a", Matches: []Match{{Network: "192.0.2.1"}}}}
	d.Tenants, d.Destinations = []Tenant{{Name: "customer-a"}}, []Destination{{Name: "mobile", Prefixes: []string{"549"}}}
	r := AlertRule{Name: "One way", Type: AlertMetric, Parameters: AlertParameters{Metric: "one_way"}, Warning: new(3.0), Limits: AlertLimits{Trunks: []string{"carrier-a"}}}
	d.Alerts.Rules = []AlertRule{r}
	set, err := s.Change(0, "somebody", d, noRecord)
	if err != nil {
		t.Fatal(err)
	}
	id := set.Document().Alerts.Rules[0].ID
	if len(id) != 16 || set.Document().AlertRule(id) == nil || set.Document().AlertRule("") != nil {
		t.Errorf("id %q", id)
	}
	if got := set.Document().RulesUsing(ByTrunk, "carrier-a"); !slices.Equal(got, []string{"One way"}) || set.Document().RulesUsing(ByNode, "carrier-a") != nil {
		t.Errorf("rules of the trunk: %q", got)
	}

	// What the audit has.
	next := set.Document().Clone()
	next.Alerts.Rules[0].Enabled, next.Alerts.Rules[0].Warning = true, new(5.0)
	var lines []string
	if _, err := s.Change(1, "somebody", next, func(a, b *Document) error {
		for _, x := range Differences(a, b) {
			lines = append(lines, x.Path+": "+x.Before+" -> "+x.After)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"alerts.rules[One way].enabled:  -> true", "alerts.rules[One way].warning: 3 -> 5"}; !slices.Equal(lines, want) {
		t.Errorf("%q", lines)
	}
	// Somebody else, from the version before.
	if _, err := s.Change(1, "other", next, noRecord); !errcode.Is(err, errcode.DefinitionsChanged) {
		t.Error(err)
	}
	if _, err := s.Change(2, "other", set.Document(), func(_, _ *Document) error { return errors.New("no record") }); err == nil || s.Current().Document().Version != 2 {
		t.Error("a change without its record")
	}

	// Names that do not exist are refused in what is new. The trunk of a rule
	// can be deleted.
	next = s.Current().Document().Clone()
	next.Trunks = nil
	set, err = s.Change(2, "somebody", next, noRecord)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []AlertLimits{{Trunks: []string{"carrier-b"}}, {Tenants: []string{"b"}}, {Destinations: []string{"b"}}, {Trunks: []string{"carrier-a", "carrier-b"}}} {
		next = set.Document().Clone()
		next.Alerts.Rules[0].Limits = l
		if err := s.Check(3, next); !errcode.Is(err, errcode.DefinitionsInvalid) || !strings.Contains(err.Error(), "limits.") {
			t.Errorf("%+v: %v", l, err)
		}
	}
}

// Requirements: 009/FR-003
func FuzzAlertRules(f *testing.F) {
	f.Add(everyAlert)
	f.Add(`{"name": "x", "type": "change_weeks", "parameters": {"metric": "codes", "codes": ["5xx"], "direction": "above"}, "warning": 5}`)
	f.Add(`{"name": "x", "type": "codes", "limits": {"query": "from:555* OR code:>400"}}`)
	f.Fuzz(func(t *testing.T, rule string) {
		d, err := Parse([]byte(`{"format": 1, "alerts": {"rules": [` + rule + `]}}`))
		if err != nil {
			return
		}
		for i := range d.Alerts.Rules {
			r := &d.Alerts.Rules[i]
			if TypeOf(r.Type) == nil || r.WindowTime() < time.Minute || r.WindowTime() > time.Hour || r.ForTime() < 0 || !SameAlerts(r, r) {
				t.Errorf("%+v", r)
			}
			if m, ok := r.Threshold(); ok != TypeOf(r.Type).Value || ok && r.Warning != nil && (*r.Warning < m.Min || *r.Warning > m.Max) {
				t.Errorf("threshold of %+v: %+v %v", r, m, ok)
			}
		}
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := Parse(b); err != nil || len(Changed(d, again)) > 0 {
			t.Errorf("it does not read back: %v", err)
		}
	})
}

// Requirements: 009/FR-016
func TestAlertRulesThatLoseAnObject(t *testing.T) {
	d := &Document{
		Trunks:       []Trunk{{Name: "carrier-a"}, {Name: "carrier-b"}},
		Tenants:      []Tenant{{Name: "customer-a"}},
		Destinations: []Destination{{Name: "mobile"}},
		Alerts: Alerts{Rules: []AlertRule{
			{Name: "Several", Limits: AlertLimits{Trunks: []string{"carrier-a", "carrier-b"}, Destinations: []string{"mobile"}}},
			{Name: "One trunk", Limits: AlertLimits{Trunks: []string{"carrier-b"}}},
			{Name: "A customer", Limits: AlertLimits{Tenants: []string{"customer-a"}}},
			{Name: "Everything"},
		}},
	}
	for _, c := range []struct {
		name   string
		change func(*Document)
		want   []string
	}{
		{"nothing", func(*Document) {}, nil},
		{"a trunk more", func(x *Document) { x.Trunks = append(x.Trunks, Trunk{Name: "carrier-c"}) }, nil},
		{"a trunk", func(x *Document) { x.Trunks = x.Trunks[1:] }, []string{"Several"}},
		{"a trunk and its rule", func(x *Document) { x.Trunks, x.Alerts.Rules = x.Trunks[1:], x.Alerts.Rules[1:] }, nil},
		{"a trunk and a group of the same rule", func(x *Document) { x.Trunks, x.Destinations = x.Trunks[1:], nil }, []string{"Several"}},
		{"all", func(x *Document) { x.Trunks, x.Tenants, x.Destinations = nil, nil, nil }, []string{"A customer", "One trunk", "Several"}},
	} {
		next := d.Clone()
		c.change(next)
		if got := d.RulesLosing(next); !slices.Equal(got, c.want) {
			t.Errorf("without %s: %q, want %q", c.name, got, c.want)
		}
	}
}
