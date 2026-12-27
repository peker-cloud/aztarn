// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

func mismatch(announced string, p uint16, observed string, q uint16) *agentv1.AddressMismatch {
	ep := func(ip string, port uint16) *agentv1.Endpoint {
		return &agentv1.Endpoint{Ip: netip.MustParseAddr(ip).AsSlice(), Port: uint32(port)}
	}
	return &agentv1.AddressMismatch{Announced: ep(announced, p), Observed: ep(observed, q)}
}

// The contract names each rule and each parameter that the program has, and
// no others.
//
// Requirements: 006/FR-008
func TestCatalogEqualsContract(t *testing.T) {
	b, err := os.ReadFile("../../../specs/006-quality-analytics/contracts/rules.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	table, _, _ := strings.Cut(text, "## Parameters")
	_, params, _ := strings.Cut(text, "## Parameters")
	params, _, _ = strings.Cut(params, "Durations are written")
	var ids []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z.-]+)` \\|").FindAllStringSubmatch(table, -1) {
		ids = append(ids, m[1])
	}
	want := make([]string, len(definitions.Rules))
	for i := range definitions.Rules {
		want[i] = definitions.Rules[i].ID
	}
	if !slices.Equal(ids, want) {
		t.Errorf("the contract has %v", ids)
	}
	for i := range definitions.Rules {
		for _, p := range definitions.Rules[i].Params {
			if !strings.Contains(params, "`"+p.Name+"`") {
				t.Errorf("%s: the contract does not name %s", want[i], p.Name)
			}
			if Parameters[p.Name] == "" {
				t.Errorf("%s has no text", p.Name)
			}
			for _, o := range p.Options {
				if Options[o] == "" {
					t.Errorf("option %s has no text", o)
				}
			}
		}
	}
	for _, m := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(params, -1) {
		if name := m[1]; Parameters[name] == "" && Options[name] == "" {
			t.Errorf("the contract names %s, which no rule has", name)
		}
	}
}

// Every rule and every reason has a text in both languages, without words
// that judge or that name a cause as certain.
//
// Requirements: 006/FR-008, 006/FR-013
func TestTexts(t *testing.T) {
	if len(Texts) != len(definitions.Rules) {
		t.Fatalf("%d texts", len(Texts))
	}
	keys := []string{}
	for _, x := range Texts {
		keys = append(keys, x.Name, x.What, x.Needs)
	}
	for i := range definitions.Rules {
		r := &definitions.Rules[i]
		s := SuggestionFor(r.ID, r.Version)
		if s == nil || len(s.Causes) == 0 || len(s.Checks) == 0 {
			t.Errorf("%s version %d has no suggestions", r.ID, r.Version)
			continue
		}
		keys = append(append(keys, s.Causes...), s.Checks...)
	}
	if SuggestionFor("media.one-way", 99) != nil {
		t.Error("a version without suggestions gives those of another")
	}
	for _, r := range analysis.Reasons {
		if Reasons[r] == "" {
			t.Errorf("reason %s has no text", r)
		}
		keys = append(keys, Reasons[r])
	}
	judged := regexp.MustCompile(`(?i)\b(verdict|problem|bad|good|broken|healthy|fault|root cause|because of|the cause is|veredicto|problema|malo|mala|bueno|buena|roto|causa raíz|la causa es)\b`)
	for _, lang := range []string{"en", "es"} {
		for _, k := range keys {
			s, ok := i18n.Lookup(lang, k)
			if !ok || s == "" {
				t.Errorf("%s: no %s", lang, k)
			}
			if w := judged.FindString(s); w != "" {
				t.Errorf("%s %s says %q", lang, k, w)
			}
		}
	}
}

// A rule that fails is reported so, and the others run.
//
// Requirements: 006/FR-018
func TestFailureOfOneRule(t *testing.T) {
	l := lab.New(t)
	lossy(l, 60)
	list := slices.Clone(All)
	list[0] = func(c *analysis.Call, e *analysis.Evaluation) { e.NotMet(); panic("caller 5550001") }
	list[1] = func(c *analysis.Call, e *analysis.Evaluation) { _ = c.Streams[99] }
	told := map[string]string{}
	r := analysis.Analyze(l.Rec, l.Detail, lab.Defaults(), analysis.Options{Rules: list, Failed: func(rule, why string) { told[rule] = why }})
	for i := range 2 {
		if o := r.Outcomes[i]; o.Result != analysis.ResultNotEvaluated || !slices.Equal(o.Reasons, []string{analysis.ReasonFailed}) {
			t.Errorf("outcome %+v", o)
		}
	}
	if len(r.Findings) != 1 || r.Findings[0].Rule != "media.loss" {
		t.Errorf("findings %+v", r.Findings)
	}
	if len(told) != 2 || strings.Contains(told["media.one-way"], "5550001") || !strings.Contains(told["media.none"], "out of range") {
		t.Errorf("told %v", told)
	}
}

// Findings come from the most severe to the least, and a rule can be
// disabled, for all or for a node.
//
// Requirements: 006/FR-009, 006/FR-011
func TestOrderAndDisabled(t *testing.T) {
	build := func() *lab.Lab {
		l := lab.New(t)
		caller(l, 30000)
		st := l.Detail.Flows[0].Snapshot.Stats
		st.Packets, st.Lost = st.Packets-100, 100
		return l
	}
	r := analyze(build(), nil, definitions.Conservative)
	if len(r.Findings) != 2 || r.Findings[0].Rule != "media.one-way" || r.Findings[1].Rule != "media.loss" || r.Findings[0].Severity != writeq.SeverityWarning {
		t.Errorf("findings %+v", r.Findings)
	}
	off := false
	doc := &definitions.Document{Format: 1, Overrides: []definitions.Override{{Scope: definitions.Scope{Node: "edge"}, Rules: map[string]definitions.RuleChange{"media.one-way": {Enabled: &off}}}}}
	r = analyze(build(), doc, definitions.Conservative)
	if len(r.Findings) != 1 || r.MediaClass != writeq.MediaOneWay {
		t.Errorf("findings %+v, media %s", r.Findings, r.MediaClass)
	}
}
