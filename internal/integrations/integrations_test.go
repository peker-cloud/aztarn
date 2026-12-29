// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package integrations

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	agentmetrics "github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/alerts/notify/zabbix"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// exported has the labels of every series that a collector shows.
func exported() map[string][]string {
	out := map[string][]string{}
	add := func(f metrics.Family) {
		switch f.Kind {
		case metrics.KindHistogram:
			out[f.Name+"_bucket"] = append(slices.Clone(f.Labels), "le")
			fallthrough
		case metrics.KindSummary:
			out[f.Name+"_sum"], out[f.Name+"_count"] = f.Labels, f.Labels
		default:
			out[f.Name] = f.Labels
		}
	}
	for _, f := range metrics.CallFamilies() {
		add(f.Family)
	}
	for _, f := range metrics.Families {
		add(f)
	}
	for _, f := range agentmetrics.Families {
		out[agentmetrics.Prefix+f.Name] = append(slices.Clone(f.Labels), "node")
	}
	return out
}

var (
	series   = regexp.MustCompile(`\b((?:aztarn|collector)_[a-z0-9_]+)(?:\{([^}]*)\})?`)
	grouping = regexp.MustCompile(`by \(([^)]*)\)`)
	label    = regexp.MustCompile(`([a-z_]+)(?:=~|!~|!=|=)"`)
	legend   = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)
)

// Requirements: 009/FR-011
func TestDashboardsNameWhatExists(t *testing.T) {
	have := exported()
	for _, d := range dashboards {
		declared := map[string]bool{"window": true, "__rate_interval": true}
		for _, v := range d.vars {
			declared[v.name] = true
			if m := series.FindStringSubmatch(v.from); m == nil || !slices.Contains(have[m[1]], v.name) {
				t.Errorf("%s: the variable %s asks for %s", d.name, v.name, v.from)
			}
		}
		for _, r := range d.rows {
			for _, p := range r.panels {
				if p.kind != lines && p.kind != number {
					t.Errorf("%s: %s", p.title, p.kind)
				}
				for _, q := range p.queries {
					found := series.FindAllStringSubmatch(q.expr, -1)
					if len(found) == 0 {
						t.Errorf("%s names no metric", q.expr)
					}
					var by []string
					for _, g := range grouping.FindAllStringSubmatch(q.expr, -1) {
						by = strings.Split(strings.ReplaceAll(g[1], " ", ""), ",")
						for _, m := range found {
							for _, l := range by {
								if !slices.Contains(have[m[1]], l) {
									t.Errorf("%s has no label %s: %s", m[1], l, q.expr)
								}
							}
						}
					}
					for _, m := range found {
						labels, ok := have[m[1]]
						if !ok {
							t.Errorf("%s does not exist: %s", m[1], q.expr)
						}
						for _, l := range label.FindAllStringSubmatch(m[2], -1) {
							if !slices.Contains(labels, l[1]) {
								t.Errorf("%s has no label %s: %s", m[1], l[1], q.expr)
							}
						}
					}
					for _, l := range legend.FindAllStringSubmatch(q.legend, -1) {
						if !slices.Contains(by, l[1]) {
							t.Errorf("the legend %q of %s", q.legend, q.expr)
						}
					}
					for _, v := range regexp.MustCompile(`\$([a-z_]+)`).FindAllStringSubmatch(q.expr, -1) {
						if !declared[v[1]] {
							t.Errorf("%s: no variable %s", d.name, v[1])
						}
					}
					// A link needs the trunk of its series.
					if p.trunk != slices.Contains(by, "trunk") {
						t.Errorf("%s: link %t, by %v", q.expr, p.trunk, by)
					}
				}
			}
		}
	}
}

// Requirements: 009/FR-011, 009/FR-026
func TestDashboardsWithoutColorsNorPlugins(t *testing.T) {
	for _, f := range Files() {
		if f.Type != "application/json" {
			continue
		}
		b, err := f.Render(i18n.For("en"), "https://aztarn.example.com")
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			UID    string
			Panels []struct {
				Type        string
				Title       string
				GridPos     struct{ X, Y, W, H int }
				FieldConfig struct {
					Defaults struct {
						Thresholds struct{ Steps []map[string]any }
						Links      []struct{ URL string }
						Decimals   *int
					}
					Overrides []struct {
						Matcher    struct{ Options string }
						Properties []struct{ Value struct{ FixedColor string } }
					}
				}
			}
			Templating struct {
				List []struct {
					Name  string
					Query any
				}
			}
			Requires []any `json:"__requires"`
		}
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		if d.Requires != nil || !strings.HasPrefix(d.UID, "aztarn-") {
			t.Errorf("%s: %+v", f.Name, d)
		}
		if v := d.Templating.List[len(d.Templating.List)-1]; v.Name != "aztarn_url" || v.Query != "https://aztarn.example.com" {
			t.Errorf("%s: address %+v", f.Name, v)
		}
		taken := map[[2]int]string{}
		for _, p := range d.Panels {
			for x := p.GridPos.X; x < p.GridPos.X+p.GridPos.W; x++ {
				for y := p.GridPos.Y; y < p.GridPos.Y+p.GridPos.H; y++ {
					if o, ok := taken[[2]int{x, y}]; ok || x >= 24 {
						t.Fatalf("%s: %s over %s", f.Name, p.Title, o)
					}
					taken[[2]int{x, y}] = p.Title
				}
			}
			if s := p.FieldConfig.Defaults.Thresholds.Steps; p.Type != "row" && (len(s) != 1 || s[0]["color"] != "text") {
				t.Errorf("%s: %s has thresholds %v", f.Name, p.Title, s)
			}
			// Only codes of errors are red, and what is counted is whole.
			byResult := p.Title == i18n.For("en").T("integration.panel.results")
			if o := p.FieldConfig.Overrides; (len(o) == 6) != byResult || byResult && (p.FieldConfig.Defaults.Decimals == nil || *p.FieldConfig.Defaults.Decimals != 0) {
				t.Errorf("%s: %s has the colors %+v", f.Name, p.Title, o)
			}
			for _, o := range p.FieldConfig.Overrides {
				if red := strings.Contains(o.Properties[0].Value.FixedColor, "red"); red != strings.Contains("/4xx$/ /5xx$/ /6xx$/", o.Matcher.Options) {
					t.Errorf("%s is %s", o.Matcher.Options, o.Properties[0].Value.FixedColor)
				}
			}
			for _, l := range p.FieldConfig.Defaults.Links {
				for _, part := range []string{"${aztarn_url}/search?", "trunk", "${__from:date:iso}", "${__to:date:iso}"} {
					if !strings.Contains(l.URL, part) {
						t.Errorf("%s: %s", p.Title, l.URL)
					}
				}
			}
		}
	}
}

// Requirements: 009/FR-006
func TestTemplateHasTheKeysThatAreSent(t *testing.T) {
	f, _ := Find("zabbix-template.yaml")
	texts := map[string][]byte{}
	for _, lang := range i18n.Languages {
		b, err := f.Render(i18n.For(lang), "")
		if err != nil {
			t.Fatal(err)
		}
		texts[lang] = b
	}
	var x struct {
		Export zExport `yaml:"zabbix_export"`
	}
	if err := yaml.Unmarshal(texts["en"], &x); err != nil {
		t.Fatal(err)
	}
	z := x.Export.Templates[0]
	ids := map[string]string{}
	unique := func(id, of string) {
		if o, ok := ids[id]; ok || len(id) != 32 || id[12] != '4' || !strings.ContainsRune("89ab", rune(id[16])) {
			t.Errorf("%s has the id %s (%s)", of, id, o)
		}
		if ids[id] = of; !bytes.Contains(texts["es"], []byte(id)) {
			t.Errorf("%s has another id in Spanish", of)
		}
	}
	var keys []string
	named := regexp.MustCompile(`/Aztarn/(aztarn[^)]*?)(?:\)|,5m\))`)
	triggers := func(list []zTrigger, own []string) {
		for _, x := range list {
			unique(x.UUID, x.Name)
			for _, m := range named.FindAllStringSubmatch(x.Expression, -1) {
				if !slices.Contains(own, m[1]) {
					t.Errorf("%s reads %s", x.Name, m[1])
				}
			}
			if off := x.Status == "DISABLED"; off != strings.Contains(x.Expression, zabbix.KeyRunning) {
				t.Errorf("%s: disabled %t", x.Name, off)
			}
		}
	}
	items := func(list []zItem) (own []string) {
		for _, it := range list {
			unique(it.UUID, it.Key)
			own = append(own, it.Key)
			if it.Type != "TRAP" {
				t.Errorf("%s: %s", it.Key, it.Type)
			}
		}
		for _, it := range list {
			triggers(it.Triggers, own)
		}
		keys = append(keys, own...)
		return own
	}
	triggers(x.Export.Triggers, items(z.Items))
	for _, d := range z.Discoveries {
		unique(d.UUID, d.Key)
		keys = append(keys, d.Key)
		triggers(d.Triggers, items(d.Items))
	}
	want := []string{zabbix.KeyTrunks, zabbix.KeyNodes, zabbix.KeySeverity, zabbix.KeyAlert, zabbix.KeyAlerts, zabbix.KeyRunning, zabbix.KeyTest}
	for _, n := range zabbix.TrunkItems {
		want = append(want, zabbix.TrunkKey(n, zabbix.MacroTrunk))
	}
	for _, n := range zabbix.NodeItems {
		want = append(want, zabbix.NodeKey(n, zabbix.MacroNode))
	}
	slices.Sort(keys)
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Errorf("keys %v\nwant %v", keys, want)
	}
}

// The files of the repository are what a download gives without an address.
//
// Requirements: 009/FR-006, 009/FR-011
func TestFilesOfTheRepository(t *testing.T) {
	for _, f := range Files() {
		for _, lang := range i18n.Languages {
			b, err := f.Render(i18n.For(lang), "")
			if err != nil {
				t.Fatal(err)
			}
			have, err := os.ReadFile(filepath.Join("files", lang, f.Name))
			if err != nil || !bytes.Equal(have, b) {
				t.Errorf("%s/%s: %v; run go run ./tools/docgen", lang, f.Name, err)
			}
		}
	}
	if _, ok := Find("../secret"); ok {
		t.Error("found")
	}
}
