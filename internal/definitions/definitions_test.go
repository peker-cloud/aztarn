// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// every has a value in each field.
const every = `{"format": 1, "version": 3,
 "trunks": [
  {"name": "carrier-a", "label": "Carrier A", "priority": 10, "enabled": true, "early_media_expected": true,
   "matches": [{"network": "192.0.2.0/24", "ports": ["5060", "5070-5080"], "nodes": ["edge-a"], "header": {"name": "X-Trunk", "equals": "a"}}, {"network": "2001:db8::1"}],
   "numbers": [{"side": "both", "prefix": "0", "min_length": 9, "max_length": 11, "remove": 1, "add": "54"}]},
  {"name": "carrier-b", "enabled": false, "matches": [{"network": "198.51.100.7", "header": {"name": "User-Agent", "prefix": "B/"}}]}],
 "destinations": [{"name": "mobile", "prefixes": ["549", "555"]}],
 "numbers": [{"side": "callee", "add": "54"}],
 "profile": "ours",
 "profiles": [{"name": "ours", "base": "standard", "rules": {"media.loss": {"parameters": {"max_loss_pct": 2}}}}],
 "rules": {"media.mos": {"enabled": false}, "sdp.address-mismatch": {"parameters": {"contact": true}}},
 "overrides": [{"scope": {"trunk": "carrier-a"}, "rules": {"media.loss": {"severity": "critical", "parameters": {"source": "endpoint", "min_packets": 500}}}},
  {"scope": {"node": "edge-a"}, "rules": {"media.loss": {"severity": "info"}}}],
 "metrics": {"all": {"ner": {"warning": 95, "critical": 85, "minimum_calls": 50}, "asr": {"warning": 40}}, "trunks": {"carrier-a": {"ner": {"warning": 97}}}},
 "assistance": {"default": "metrics", "maximum": "findings", "suggestions": false},
 "correlation": {"methods": {"similarity": true}},
 "tenants": [{"name": "customer-a", "label": "Customer A", "trunks": ["carrier-a"], "nodes": ["edge-a"], "since": "2026-12-01T10:00:00Z"}],
 "alerts": {"setup_dismissed": true, "rules": [` + everyAlert + `]}}`

func parse(t *testing.T, text string) *Document {
	t.Helper()
	d, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Requirements: 006/FR-009, 006/FR-027
func TestDocument(t *testing.T) {
	d := parse(t, every)
	if !reflect.DeepEqual(d, d.Clone()) {
		t.Error("a copy differs")
	}
	// Only what was set is written.
	b, err := json.Marshal(&Document{Format: Format})
	if err != nil || string(b) != `{"format":1,"version":0}` {
		t.Errorf("a document without changes: %s, %v", b, err)
	}
	next := d.Clone()
	next.Numbers, next.Rules["media.mos"] = nil, RuleChange{}
	next.Version, next.ChangedBy = 9, "somebody"
	if got := Changed(d, next); !slices.Equal(got, []Section{"numbers", "rules"}) {
		t.Errorf("changed %q", got)
	}
	empty := &Document{Format: Format, Trunks: []Trunk{}, Rules: map[string]RuleChange{}}
	if got := Changed(&Document{Format: Format}, empty); got != nil {
		t.Errorf("nothing is the same as an empty list: %q", got)
	}
	all := slices.Concat(SettingsSections, RulesSections, CorrelationSections, TenantSections, AlertSections)
	if got := Changed(&Document{}, d); !slices.Equal(got, all) || len(d.sections()) != len(all) {
		t.Errorf("sections %q", got)
	}
}

func many[T any](n int, f func(i int) T) (out []T) {
	for i := range n {
		out = append(out, f(i))
	}
	return out
}

// Every value that is not accepted is named with its path, all at once.
//
// Requirements: 006/FR-009, 006/FR-010, 006/FR-027
func TestValidate(t *testing.T) {
	match := []Match{{Network: "192.0.2.1"}}
	f := func(v float64) *float64 { return &v }
	n := func(v int) *int { return &v }
	rule := func(id string, c RuleChange) func(*Document) {
		return func(d *Document) { d.Rules = map[string]RuleChange{id: c} }
	}
	param := func(id, name string, v any) func(*Document) {
		return rule(id, RuleChange{Parameters: map[string]any{name: v}})
	}
	trunk := func(change func(*Trunk)) func(*Document) {
		return func(d *Document) {
			d.Trunks = []Trunk{{Name: "a", Matches: slices.Clone(match)}}
			change(&d.Trunks[0])
		}
	}
	number := func(r NumberRule) func(*Document) { return func(d *Document) { d.Numbers = []NumberRule{r} } }
	metric := func(name string, c MetricChange) func(*Document) {
		return func(d *Document) { d.Metrics.All = map[string]MetricChange{name: c} }
	}
	for _, c := range []struct {
		change func(*Document)
		want   string // paths; with ! when it is a limit
	}{
		{func(d *Document) { d.Format = 0 }, "format"},
		{func(d *Document) { d.Version = -1 }, "version"},
		{func(d *Document) {
			d.Trunks = []Trunk{{Name: "A"}, {Name: "other", Matches: match}, {Name: "x", Matches: match}, {Name: "x", Matches: match}, {Name: strings.Repeat("x", 65), Matches: match}, {Name: "-x", Matches: match}}
		}, "trunks[0].name trunks[0].matches trunks[1].name trunks[3].name trunks[4].name trunks[5].name"},
		{trunk(func(x *Trunk) { x.Label = strings.Repeat("ñ", 100) }), ""},
		{trunk(func(x *Trunk) { x.Label = strings.Repeat("ñ", 101) }), "trunks[0].label"},
		{trunk(func(x *Trunk) { x.Label = "a\nb" }), "trunks[0].label"},
		{trunk(func(x *Trunk) { x.Priority = n(0) }), ""},
		{trunk(func(x *Trunk) { x.Priority = n(1001) }), "trunks[0].priority"},
		{trunk(func(x *Trunk) { x.Matches = many(64, func(int) Match { return match[0] }) }), ""},
		{trunk(func(x *Trunk) { x.Matches = many(65, func(int) Match { return match[0] }) }), "!trunks[0].matches"},
		{trunk(func(x *Trunk) {
			x.Matches = []Match{{Network: "192.0.2.300"}, {Network: "host.example.com"}, {}, {Network: "192.0.2.0/33"}, {Network: "::ffff:192.0.2.0/90"}, {Network: "::ffff:192.0.2.0/120"}, {Network: "0.0.0.0/0"}}
		}), "trunks[0].matches[0].network trunks[0].matches[1].network trunks[0].matches[2].network trunks[0].matches[3].network trunks[0].matches[4].network"},
		{trunk(func(x *Trunk) {
			x.Matches[0].Ports = []string{"1", "65535", "1-65535", "0", "65536", "20-10", "a", "", "1-", "+5"}
		}), "trunks[0].matches[0].ports[3] trunks[0].matches[0].ports[4] trunks[0].matches[0].ports[5] trunks[0].matches[0].ports[6] trunks[0].matches[0].ports[7] trunks[0].matches[0].ports[8] trunks[0].matches[0].ports[9]"},
		{trunk(func(x *Trunk) {
			x.Matches[0].Ports, x.Matches[0].Nodes = many(17, func(int) string { return "5060" }), many(65, func(int) string { return "edge-a" })
		}), "!trunks[0].matches[0].ports !trunks[0].matches[0].nodes"},
		{trunk(func(x *Trunk) { x.Matches[0].Nodes = []string{"", strings.Repeat("n", 129)} }), "trunks[0].matches[0].nodes[0] trunks[0].matches[0].nodes[1]"},
		{trunk(func(x *Trunk) { x.Matches[0].Header = &HeaderMatch{Name: "a b"} }), "trunks[0].matches[0].header.name trunks[0].matches[0].header"},
		{trunk(func(x *Trunk) { x.Matches[0].Header = &HeaderMatch{Name: "To", Equals: "a", Prefix: "b"} }), "trunks[0].matches[0].header"},
		{trunk(func(x *Trunk) { x.Matches[0].Header = &HeaderMatch{Name: "To", Prefix: strings.Repeat("a", 257)} }), "trunks[0].matches[0].header"},
		{trunk(func(x *Trunk) { x.Numbers = many(51, func(int) NumberRule { return NumberRule{Side: SideBoth} }) }), "!trunks[0].numbers"},
		{func(d *Document) {
			d.Trunks = many(501, func(i int) Trunk { return Trunk{Name: "t" + strconv.Itoa(i), Matches: match} })
		}, "!trunks"},
		{func(d *Document) {
			d.Destinations = []Destination{{Name: "none", Prefixes: []string{"1"}}, {Name: "b"}, {Name: "b", Prefixes: []string{"1", "", "+1", strings.Repeat("1", 33)}}}
		}, "destinations[0].name destinations[1].prefixes destinations[2].name destinations[2].prefixes[0] destinations[2].prefixes[1] destinations[2].prefixes[2] destinations[2].prefixes[3]"},
		{func(d *Document) {
			d.Destinations = many(201, func(i int) Destination {
				return Destination{Name: "d" + strconv.Itoa(i), Prefixes: []string{strconv.Itoa(i)}}
			})
		}, "!destinations"},
		{func(d *Document) { d.Destinations = []Destination{{Name: "d", Prefixes: many(201, strconv.Itoa)}} }, "!destinations[0].prefixes"},
		{func(d *Document) { d.Numbers = many(101, func(int) NumberRule { return NumberRule{Side: SideBoth} }) }, "!numbers"},
		{number(NumberRule{Side: SideCaller, Prefix: strings.Repeat("1", 32), MinLength: 1, MaxLength: 32, Remove: 16, Add: strings.Repeat("1", 16)}), ""},
		{number(NumberRule{Side: "x", Prefix: "+1", MinLength: 33, MaxLength: 33, Remove: 17, Add: "+"}), "numbers[0].side numbers[0].prefix numbers[0].min_length numbers[0].max_length numbers[0].remove numbers[0].add"},
		{number(NumberRule{Side: SideBoth, MinLength: 5, MaxLength: 4, Remove: -1}), "numbers[0].max_length numbers[0].remove"},
		{func(d *Document) { d.Profile = "strict" }, ""},
		{func(d *Document) { d.Profile = "ours" }, "profile"},
		// Those of the product cannot be edited.
		{func(d *Document) {
			d.Profiles = []Profile{{Name: "strict", Base: "strict"}, {Name: "ours", Base: "theirs"}, {Name: "ours", Base: "strict", Rules: map[string]RuleChange{"x": {}}}}
		}, "profiles[0].name profiles[1].base profiles[2].name profiles[2].rules.x"},
		{func(d *Document) {
			d.Profiles = many(21, func(i int) Profile { return Profile{Name: "p" + strconv.Itoa(i), Base: Strict} })
		}, "!profiles"},
		{rule("media.loss", RuleChange{Severity: "high", Parameters: map[string]any{"max": 1.0}}), "rules.media.loss.severity rules.media.loss.parameters.max"},
		{param("media.loss", "max_loss_pct", 0.01), ""},
		{param("media.loss", "max_loss_pct", 0.009), "rules.media.loss.parameters.max_loss_pct"},
		{param("media.loss", "max_loss_pct", "3"), "rules.media.loss.parameters.max_loss_pct"},
		{param("media.loss", "min_packets", 1.5), "rules.media.loss.parameters.min_packets"},
		{param("media.loss", "source", "both"), "rules.media.loss.parameters.source"},
		{param("sdp.address-mismatch", "contact", 1.0), "rules.sdp.address-mismatch.parameters.contact"},
		{func(d *Document) {
			d.Overrides = []Override{{}, {Scope: Scope{Node: "a", Trunk: "b"}}, {Scope: Scope{Trunk: "gone"}}, {Scope: Scope{Node: "a"}}, {Scope: Scope{Node: "a"}, Rules: map[string]RuleChange{"x": {}}}, {Scope: Scope{Node: strings.Repeat("n", 129)}}}
		}, "overrides[0].scope overrides[1].scope overrides[2].scope.trunk overrides[4].scope overrides[4].rules.x overrides[5].scope.node"},
		{func(d *Document) {
			d.Overrides = many(1001, func(i int) Override { return Override{Scope: Scope{Node: strconv.Itoa(i)}} })
		}, "!overrides"},
		{metric("ner", MetricChange{Warning: f(100), Critical: f(0), MinimumCalls: n(1)}), ""},
		{metric("ner", MetricChange{Warning: f(101), MinimumCalls: n(0)}), "metrics.all.ner.warning metrics.all.ner.minimum_calls"},
		{metric("ner", MetricChange{Warning: f(70)}), "metrics.all.ner.critical"}, // the default of the other is 80
		{metric("srd_p95", MetricChange{Critical: f(5)}), "metrics.all.srd_p95.critical"},
		{metric("asr", MetricChange{Critical: f(50)}), ""},
		{metric("x", MetricChange{}), "metrics.all.x"},
		{func(d *Document) {
			d.Metrics.Trunks = map[string]map[string]MetricChange{"gone": {"ner": {Critical: f(95)}}}
		}, "metrics.trunks.gone metrics.trunks.gone.ner.critical"},
		{func(d *Document) { d.Assistance = Assistance{Default: "all", Maximum: "x"} }, "assistance.default"},
		{func(d *Document) { d.Assistance = Assistance{Maximum: "x"} }, "assistance.maximum"},
		{func(d *Document) { d.Assistance = Assistance{Default: LevelSuggestions, Maximum: LevelMetrics} }, "assistance.default"},
		{func(d *Document) { d.Assistance = Assistance{Maximum: LevelOff} }, ""}, // the default follows it
	} {
		d := &Document{Format: Format}
		c.change(d)
		err := Validate(d)
		var list Errors
		errors.As(err, &list)
		var got []string
		code := errcode.DefinitionsLimit
		for i := range list {
			p := list[i].Path
			if list[i].Limit {
				p = "!" + p
			} else {
				code = errcode.DefinitionsInvalid
			}
			got = append(got, p)
			for _, lang := range []string{"en", "es"} {
				if s := list[i].Localized(i18n.For(lang)); s == "" || strings.Contains(s, "definitions.") || strings.Contains(s, "%!") {
					t.Errorf("%s in %s: %q", p, lang, s)
				}
			}
		}
		if strings.Join(got, " ") != c.want || len(list) > 0 != (err != nil) || err != nil && !errcode.Is(err, code) {
			t.Errorf("%v\nwant %s", err, c.want)
		}
	}
}

// Requirements: 006/FR-027
func TestParseRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "[]": "", "{": "", `{"format": 1} {}`: "", `{"format": 1, "trunk": []}`: "trunk",
		`{"format": 1, "trunks": [{"priority": "high"}]}`: "priority",
		`{"format": 1, "profile": "x"}`:                   "profile",
	} {
		if _, err := Parse([]byte(text)); !errcode.Is(err, errcode.DefinitionsInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	big := `{"format": 1, "changed_by": "` + strings.Repeat("a", MaxBytes) + `"}`
	if _, err := Parse([]byte(big)); !errcode.Is(err, errcode.DefinitionsLimit) {
		t.Error("over 1.5 MiB")
	}
}

// Requirements: 006/FR-009, 006/FR-010, 006/FR-042, 008/FR-021
func TestEffectiveValues(t *testing.T) {
	loss, mos, contact := RuleIndex("media.loss"), RuleIndex("media.mos"), RuleIndex("sdp.address-mismatch")
	show := func(s Settings) string {
		out := fmt.Sprintf("%v/%s %s/%s", s.Enabled, s.EnabledOrigin.Kind, s.Severity.Value, s.Severity.Origin.Kind)
		for _, p := range s.Params {
			if p.Origin.Kind != "" {
				out += fmt.Sprintf(" %v/%s", p.Value, strings.TrimSpace(p.Origin.Kind+" "+p.Origin.Name))
			}
		}
		return out
	}
	s := Compile(&Document{Format: Format})
	if s.Profile() != Conservative || s.Ref() != "conservative@0" {
		t.Errorf("profile %s, %s", s.Profile(), s.Ref())
	}
	if got := show(s.Rule(loss, Of{})); got != "true/default info/default 3/default conservative 2/default conservative 250/default conservative" {
		t.Error(got)
	}
	d := parse(t, every)
	d.Overrides = append(d.Overrides, Override{Scope: Scope{Trunk: "carrier-b"}, Rules: map[string]RuleChange{"media.loss": {Parameters: map[string]any{"min_packets": 900.0}}}})
	s = Compile(d)
	for _, c := range []struct {
		rule          int
		node, in, out string
		want          string
	}{
		{loss, "", "", "", "true/default warning/default 2/profile ours 2/default standard 250/default standard"},
		{loss, "edge-a", "", "", "true/default info/node 2/profile ours 2/default standard 250/default standard"},
		{loss, "edge-a", "carrier-a", "", "true/default critical/trunk 2/profile ours 1/trunk carrier-a 500/trunk carrier-a"},
		{loss, "edge-a", "carrier-a", "carrier-b", "true/default critical/trunk 2/profile ours 1/trunk carrier-a 900/trunk carrier-b"},
		{loss, "edge-a", "carrier-b", "carrier-a", "true/default critical/trunk 2/profile ours 1/trunk carrier-a 500/trunk carrier-a"},
		{mos, "edge-a", "carrier-a", "carrier-a", "false/installation warning/default 3.6/default standard 2/default standard"},
		{contact, "", "", "", "true/default notice/default 1/installation"},
	} {
		if got := show(s.Rule(c.rule, Of{Node: c.node, Trunk: c.in, TrunkOut: c.out})); got != c.want {
			t.Errorf("%s of %q, %q, %q: %s\nwant %s", Rules[c.rule].ID, c.node, c.in, c.out, got, c.want)
		}
	}
	// Requirements of 008: a tenant wins over the installation, and a node and
	// a trunk over it.
	d = d.Clone()
	d.Tenants = []Tenant{{Name: "customer-a"}, {Name: "customer-b"}}
	least := func(n float64) map[string]RuleChange {
		return map[string]RuleChange{"media.loss": {Parameters: map[string]any{"min_packets": n}}}
	}
	off := false
	d.Overrides = append(d.Overrides, Override{Scope: Scope{Tenant: "customer-a"}, Rules: least(700)}, Override{Scope: Scope{Tenant: "customer-b"}, Rules: map[string]RuleChange{"media.loss": {Enabled: &off, Severity: "notice"}}})
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
	of := Compile(d)
	for _, c := range []struct {
		of   Of
		want string
	}{
		{Of{Tenant: "customer-a"}, "true/default warning/default 2/profile ours 2/default standard 700/tenant customer-a"},
		{Of{Tenant: "customer-a", TenantOut: "customer-b"}, "false/tenant notice/tenant 2/profile ours 2/default standard 700/tenant customer-a"},
		{Of{Tenant: "customer-b", Node: "edge-a"}, "false/tenant info/node 2/profile ours 2/default standard 250/default standard"},
		{Of{Tenant: "customer-a", Trunk: "carrier-a"}, "true/default critical/trunk 2/profile ours 1/trunk carrier-a 500/trunk carrier-a"},
		{Of{Tenant: "gone"}, show(s.Rule(loss, Of{}))},
	} {
		if got := show(of.Rule(loss, c.of)); got != c.want {
			t.Errorf("%+v: %s\nwant %s", c.of, got, c.want)
		}
	}
	for _, x := range []Scope{{Tenant: "gone"}, {Tenant: "customer-a"}, {Tenant: "customer-a", Trunk: "carrier-a"}, {Tenant: "customer-a", Node: "edge-a"}} {
		bad := d.Clone()
		if bad.Overrides = append(bad.Overrides, Override{Scope: x, Rules: least(1)}); Validate(bad) == nil {
			t.Errorf("accepted: %+v", x)
		}
	}
	other, ok := s.WithProfile(Strict)
	if !ok || other.Ref() != "strict@3" || show(other.Rule(loss, Of{})) != "true/default warning/default 1/default strict 2/default strict 250/default strict" || s.Profile() != "ours" {
		t.Errorf("another profile: %s", show(other.Rule(loss, Of{})))
	}
	if _, ok := s.WithProfile("gone"); ok || !slices.Equal(s.Profiles(), []string{Conservative, Standard, Strict, "ours"}) {
		t.Errorf("profiles %q", s.Profiles())
	}
	if n := testing.AllocsPerRun(100, func() { s.Rule(loss, Of{Node: "edge-a", Trunk: "carrier-a", TrunkOut: "carrier-b"}) }); n != 0 {
		t.Errorf("%v allocations for each rule of a call", n)
	}

	ner, asr := MetricIndex("ner"), MetricIndex("asr")
	if x := s.Metric(ner, ""); *x.Warning.Value != 95 || !x.Warning.Origin.Set() || *x.Critical.Value != 85 || x.MinimumCalls != 50 {
		t.Errorf("ner: %+v", x)
	}
	if x := s.Metric(ner, "carrier-a"); *x.Warning.Value != 97 || x.Warning.Origin != (Origin{FromTrunk, "carrier-a"}) || *x.Critical.Value != 85 {
		t.Errorf("ner of a trunk: %+v", x)
	}
	if x := s.Metric(asr, "carrier-b"); *x.Warning.Value != 40 || x.Critical.Value != nil || x.MinimumCalls != MinimumCalls {
		t.Errorf("asr: %+v", x)
	}
	if x := s.Assistance(); x != (AssistanceInUse{LevelMetrics, LevelFindings, false}) {
		t.Errorf("assistance: %+v", x)
	}
	if x := Compile(&Document{}).Assistance(); x != (AssistanceInUse{LevelFindings, LevelSuggestions, true}) {
		t.Errorf("assistance of the product: %+v", x)
	}
}

// Confirming writes the values in use, which then have color, and changes
// none of them.
//
// Requirements: 006/FR-009, 006/FR-034
func TestConfirm(t *testing.T) {
	s := Compile(parse(t, every))
	var rules, metrics []int
	for i := range Rules {
		rules = append(rules, i)
	}
	for i := range ViewMetrics {
		metrics = append(metrics, i)
	}
	d := s.Confirm(rules, metrics)
	if err := Validate(d); err != nil {
		t.Fatal(err)
	}
	after := Compile(d)
	for i := range Rules {
		for _, scope := range []Of{{}, {Node: "edge-a", Trunk: "carrier-a"}} {
			a, b := s.Rule(i, scope), after.Rule(i, scope)
			for j := range Rules[i].Params {
				if a.Params[j].Value != b.Params[j].Value || !b.Params[j].Origin.Set() {
					t.Errorf("%s %s: %+v, before %+v", Rules[i].ID, Rules[i].Params[j].Name, b.Params[j], a.Params[j])
				}
			}
			if a.Enabled != b.Enabled || a.Severity.Value != b.Severity.Value || !b.Severity.Origin.Set() {
				t.Errorf("%s: %+v, before %+v", Rules[i].ID, b, a)
			}
		}
	}
	for i := range ViewMetrics {
		a, b := s.Metric(i, "carrier-a"), after.Metric(i, "carrier-a")
		if !reflect.DeepEqual(a.Warning.Value, b.Warning.Value) || !reflect.DeepEqual(a.Critical.Value, b.Critical.Value) || a.Warning.Value != nil && !b.Warning.Origin.Set() {
			t.Errorf("%s: %+v, before %+v", ViewMetrics[i].Name, b, a)
		}
	}
	if s.Document().Rules["media.loss"].Severity != "" {
		t.Error("the document in use was changed")
	}
	one := Compile(&Document{Format: Format}).Confirm([]int{RuleIndex("session.srd")}, nil)
	if b, _ := json.Marshal(one); string(b) != `{"format":1,"version":0,"rules":{"session.srd":{"severity":"info","parameters":{"max_srd":8}}}}` {
		t.Errorf("one rule: %s", b)
	}
}

// private is a directory that only its owner reads, as that of the state is.
func private(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func store(t *testing.T, content string) (s *Store, dir string) {
	t.Helper()
	dir = private(t)
	if content != "" {
		if err := os.WriteFile(filepath.Join(dir, state.FileDefinitions), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return reopen(t, dir), dir
}

func reopen(t *testing.T, dir string) *Store {
	t.Helper()
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Open(st, clock.NewFake(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)))
}

// Requirements: 006/FR-016, 006/FR-027, 006/FR-041
func TestChange(t *testing.T) {
	s, dir := store(t, "")
	if s.Unreadable() != nil || s.Current().Ref() != "conservative@0" {
		t.Fatalf("without a file: %v", s.Unreadable())
	}
	var records []string
	record := func(before, after *Document) error {
		records = append(records, fmt.Sprintf("%d %s to %d %s", before.Version, before.Profile, after.Version, after.Profile))
		return nil
	}
	first := &Document{Format: Format, Profile: Strict}
	set, err := s.Change(0, "admin", first, record)
	if err != nil || set.Ref() != "strict@1" || s.Current() != set || set.Document().ChangedBy != "admin" || set.Document().ChangedAt == nil {
		t.Fatalf("%v %+v", err, set)
	}
	first.Profile = Standard // is the caller's
	if s.Current().Document().Profile != Strict {
		t.Error("the document in use can be changed from outside")
	}
	// Somebody else began from the version before.
	if _, err := s.Change(0, "other", first, record); !errcode.Is(err, errcode.DefinitionsChanged) {
		t.Errorf("an old version: %v", err)
	}
	if _, err := s.Change(1, "admin", &Document{Format: Format, Profile: "gone"}, record); !errcode.Is(err, errcode.DefinitionsInvalid) {
		t.Errorf("not valid: %v", err)
	}
	if set, err := s.Change(1, "admin", &Document{Format: Format, Profile: Strict}, record); err != nil || set.Ref() != "strict@1" {
		t.Errorf("without a change: %v %s", err, set.Ref())
	}
	// Without its record, a change is not made.
	if _, err := s.Change(1, "admin", first, func(_, _ *Document) error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Errorf("no record: %v", err)
	}
	if s.Current().Ref() != "strict@1" || !slices.Equal(records, []string{"0  to 1 strict"}) {
		t.Errorf("%s, records %q", s.Current().Ref(), records)
	}
	if again := reopen(t, dir); again.Current().Ref() != "strict@1" || again.Current().Document().ChangedBy != "admin" {
		t.Errorf("after a restart: %s", again.Current().Ref())
	}

	// A stop between the temporary file and its new name.
	if err := os.WriteFile(filepath.Join(dir, ".tmp-"+state.FileDefinitions+"-1"), []byte(`{"format": 1, "version": 2`), 0o600); err != nil {
		t.Fatal(err)
	}
	if again := reopen(t, dir); again.Unreadable() != nil || again.Current().Ref() != "strict@1" {
		t.Errorf("after an interrupted change: %v, %s", again.Unreadable(), again.Current().Ref())
	}
	if list, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(list) != 0 {
		t.Errorf("left over: %q", list)
	}
	// One that cannot be written changes nothing.
	if err := os.Remove(filepath.Join(dir, state.FileDefinitions)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Change(1, "admin", first, record); err == nil || s.Current().Ref() != "strict@1" {
		t.Errorf("not written: %v, %s", err, s.Current().Ref())
	}
}

// Requirements: 006/FR-027, 006/FR-042
func TestUnreadableFile(t *testing.T) {
	for name, content := range map[string]string{
		"damaged":       `{"format": 1, "versi`,
		"newer":         `{"format": 2, "version": 4, "things": []}`,
		"not valid":     `{"format": 1, "version": 4, "profile": "gone"}`,
		"zeros":         strings.Repeat("\x00", 100),
		"another field": `{"format": 1, "version": 4, "more": 1}`,
	} {
		s, dir := store(t, content)
		if s.Unreadable() == nil || s.Current().Ref() != "conservative@0" {
			t.Errorf("%s: %v, %s", name, s.Unreadable(), s.Current().Ref())
		}
		_, err := s.Change(0, "admin", &Document{Format: Format, Profile: Strict}, func(_, _ *Document) error { return nil })
		if !errcode.Is(err, errcode.DefinitionsUnreadable) {
			t.Errorf("%s: a change: %v", name, err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, state.FileDefinitions)); err != nil || string(b) != content {
			t.Errorf("%s: the file was changed: %q, %v", name, b, err)
		}
	}
}

// The catalog is the one of contracts/rules.md.
//
// Requirements: 006/FR-010, 006/FR-042
func TestDefaultsOfTheContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "specs", "006-quality-analytics", "contracts", "rules.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(b), "\r", "")
	names := regexp.MustCompile("`([^`]+)`")
	numbers := regexp.MustCompile(`\d+(?:,\d{3})*(?:\.\d+)?`)
	read := func(s string) (out []float64) {
		for _, x := range numbers.FindAllString(s, -1) {
			f, err := strconv.ParseFloat(strings.ReplaceAll(x, ",", ""), 64)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, f)
		}
		return out
	}
	rows := func(heading string) (out [][]string) {
		_, part, ok := strings.Cut("\n"+text, "\n"+heading+"\n")
		if !ok {
			t.Fatalf("no part %q", heading)
		}
		part, _, _ = strings.Cut(part, "\n## ")
		for l := range strings.Lines(part) {
			if strings.HasPrefix(l, "|") && !strings.HasPrefix(l, "|---") {
				cells := strings.Split(strings.Trim(strings.TrimSpace(l), "|"), "|")
				for i := range cells {
					cells[i] = strings.TrimSpace(cells[i])
				}
				out = append(out, cells)
			}
		}
		return out[1:]
	}

	table := rows("# Contract: Analysis Rules and Profiles")
	if len(table) != len(Rules) {
		t.Fatalf("%d rules in the contract, %d in the catalog", len(table), len(Rules))
	}
	for i, row := range table {
		r := &Rules[i]
		if row[0] != "`"+r.ID+"`" || r.Version < 1 || len(r.Params) > MaxParams {
			t.Fatalf("%s: the contract has %s", r.ID, row[0])
		}
		for p := range ProductProfiles {
			cell := row[2+p]
			severity, _, _ := strings.Cut(cell, ",")
			if s, ok := writeq.ParseSeverity(strings.ToLower(severity)); !ok || s != r.Severity[p] {
				t.Errorf("%s, %s: %s, the contract has %s", r.ID, ProductProfiles[p], r.Severity[p], cell)
			}
			if v := read(cell); len(v) == 1 && v[0] != r.Params[0].Default[p] {
				t.Errorf("%s, %s: %v, the contract has %s", r.ID, ProductProfiles[p], r.Params[0].Default[p], cell)
			}
		}
	}

	// The parameters: a row for one or several rules, each `name` with its
	// default in brackets, and their ranges.
	want := map[string][]string{}
	var ids []string
	for _, row := range rows("## Parameters") {
		if row[0] != "" {
			ids = nil
			for _, m := range names.FindAllStringSubmatch(row[0], -1) {
				ids = append(ids, m[1])
			}
		}
		for _, id := range ids {
			r := &Rules[RuleIndex(id)]
			var limits []float64
			for part := range strings.SplitSeq(row[2], ";") {
				v := read(part)
				if strings.Contains(part, "min") && len(v) == 2 {
					v[1] *= 60
				}
				limits = append(limits, v...)
			}
			for part := range strings.SplitSeq(row[1], ";") {
				m := names.FindStringSubmatch(part)
				j := r.ParamIndex(m[1])
				if j < 0 {
					t.Errorf("%s has no %s", id, m[1])
					continue
				}
				p := &r.Params[j]
				want[id] = append(want[id], p.Name)
				if _, d, ok := strings.Cut(part, "("); ok {
					d, _, _ = strings.Cut(d, ")")
					got := strings.Trim(fmt.Sprint(p.Write(p.Default[0])), "`")
					if strings.TrimSuffix(strings.Trim(d, "`"), " s") != got {
						t.Errorf("%s %s: %s, the contract has %s", id, p.Name, got, d)
					}
				}
				if (p.Kind == Number || p.Kind == Count) && len(limits) >= 2 {
					if p.Min != limits[0] || p.Max != limits[1] {
						t.Errorf("%s %s: %v to %v, the contract has %v", id, p.Name, p.Min, p.Max, limits)
					}
					limits = limits[2:]
				}
			}
		}
	}
	for i := range Rules {
		var got []string
		for _, p := range Rules[i].Params {
			got = append(got, p.Name)
		}
		if !slices.Equal(got, want[Rules[i].ID]) {
			t.Errorf("%s: %q, the contract has %q", Rules[i].ID, got, want[Rules[i].ID])
		}
	}

	seen := 0
	for _, row := range rows("## Thresholds of the views") {
		for _, m := range names.FindAllStringSubmatch(row[0], -1) {
			i := MetricIndex(m[1])
			if i < 0 {
				t.Errorf("no metric %s", m[1])
				continue
			}
			seen++
			x := &ViewMetrics[i]
			first, second := read(row[1]), read(row[2])
			if len(first) == 0 {
				if x.First != nil || x.Second != nil {
					t.Errorf("%s has a default", x.Name)
				}
				continue
			}
			if *x.First != first[0] || *x.Second != second[0] || x.Under != strings.HasPrefix(row[1], "under") {
				t.Errorf("%s: %v, %v, the contract has %v", x.Name, *x.First, *x.Second, row)
			}
		}
	}
	if seen != len(ViewMetrics) {
		t.Errorf("%d metrics in the contract, %d in the catalog", seen, len(ViewMetrics))
	}
}

// Any bytes give a document that can be used, or an error.
//
// Requirements: 006/FR-027
func FuzzDefinitions(f *testing.F) {
	f.Add([]byte(every))
	f.Add([]byte(`{"format": 1}`))
	f.Add([]byte(`{"format": 1, "rules": {"media.loss": {"parameters": {"max_loss_pct": 1e999}}}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Parse(b)
		if err != nil {
			if !errcode.Is(err, errcode.DefinitionsInvalid) && !errcode.Is(err, errcode.DefinitionsLimit) {
				t.Fatal(err)
			}
			return
		}
		s := Compile(d)
		var rules, metrics []int
		for i := range Rules {
			rules = append(rules, i)
			for _, o := range append(d.Overrides, Override{}) {
				x := s.Rule(i, Of{Tenant: o.Scope.Tenant, Node: o.Scope.Node, Trunk: o.Scope.Trunk})
				for j, p := range Rules[i].Params {
					if v := x.Params[j].Value; v < p.Min || v > p.Max {
						t.Fatalf("%s %s is %v", Rules[i].ID, p.Name, v)
					}
				}
			}
		}
		for i := range ViewMetrics {
			metrics = append(metrics, i)
			s.Metric(i, "")
		}
		if err := Validate(s.Confirm(rules, metrics)); err != nil && !errcode.Is(err, errcode.DefinitionsLimit) {
			t.Fatal(err)
		}
	})
}

// Requirements: 006/FR-009
func TestReset(t *testing.T) {
	for name, c := range map[string]struct {
		content string
		version int64
		kept    bool
	}{
		"readable":        {`{"format": 1, "version": 6, "profile": "strict"}`, 7, false},
		"not valid":       {`{"format": 1, "version": 4, "profile": "gone"}`, 5, true},
		"newer":           {`{"format": 2, "version": 41, "things": []}`, 42, true},
		"without version": {strings.Repeat("\x00", 100), 1, true},
	} {
		s, dir := store(t, c.content)
		var told []int64
		s.Watch(func(x *Set) { told = append(told, x.Document().Version) })
		refuse := errors.New("no record")
		if _, _, err := s.Reset("admin", func(_, _ *Document) error { return refuse }); !errors.Is(err, refuse) {
			t.Errorf("%s: %v", name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, state.FileDefinitions)); string(b) != c.content {
			t.Errorf("%s: changed without a record", name)
		}
		set, kept, err := s.Reset("admin", func(_, after *Document) error {
			if after.Version != c.version {
				t.Errorf("%s: recorded version %d", name, after.Version)
			}
			return nil
		})
		if err != nil || set.Document().Version != c.version || set.Profile() != Conservative || (kept != "") != c.kept || s.Unreadable() != nil || told[len(told)-1] != c.version {
			t.Fatalf("%s: %+v %q %v %v", name, set, kept, err, told)
		}
		if c.kept {
			if b, err := os.ReadFile(filepath.Join(dir, kept)); err != nil || string(b) != c.content {
				t.Errorf("%s: kept %q, %v", name, b, err)
			}
		}
		if again := reopen(t, dir); again.Unreadable() != nil || again.Current().Document().Version != c.version {
			t.Errorf("%s: after a restart %v", name, again.Unreadable())
		}
		if _, err := s.Change(c.version, "admin", &Document{Format: Format, Profile: Strict}, func(_, _ *Document) error { return nil }); err != nil {
			t.Errorf("%s: a change after it: %v", name, err)
		}
	}
	s, _ := store(t, "")
	if set, kept, err := s.Reset("admin", func(_, _ *Document) error { t.Error("recorded"); return nil }); err != nil || kept != "" || set.Document().Version != 0 {
		t.Errorf("nothing to reset: %v %q %v", set, kept, err)
	}
}

// Requirements: 006/FR-009
func TestDifferences(t *testing.T) {
	a := parse(t, `{"format": 1, "version": 1, "profile": "standard", "rules": {"media.loss": {"severity": "info", "parameters": {"max_loss_pct": 2}}},
		"trunks": [{"name": "a", "matches": [{"network": "192.0.2.1"}]}, {"name": "b", "matches": [{"network": "192.0.2.2"}]}]}`)
	b := parse(t, `{"format": 1, "version": 9, "changed_by": "x", "rules": {"media.loss": {"parameters": {"max_loss_pct": 2.5}}},
		"trunks": [{"name": "b", "matches": [{"network": "192.0.2.3"}]}]}`)
	var got []string
	for _, d := range Differences(a, b) {
		got = append(got, d.Path+": "+d.Before+" -> "+d.After)
	}
	want := []string{
		`profile: "standard" -> `, "rules.media.loss.parameters.max_loss_pct: 2 -> 2.5", `rules.media.loss.severity: "info" -> `,
		`trunks[a].matches[0].network: "192.0.2.1" -> `, `trunks[a].name: "a" -> `, `trunks[b].matches[0].network: "192.0.2.2" -> "192.0.2.3"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if d := Differences(a, a.Clone()); len(d) != 0 {
		t.Errorf("%v", d)
	}
}
