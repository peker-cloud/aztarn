// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Every template is a rule that can be enabled as it is, with a name and an
// explanation in both languages, and none is there in a new installation.
//
// Requirements: 009/FR-001a, 009/FR-032
func TestAlertTemplates(t *testing.T) {
	d := &Document{Format: Format}
	names := map[string]bool{}
	system := 0
	for _, x := range AlertTemplates() {
		for _, lang := range i18n.Languages {
			for _, key := range []string{x.Title(), x.Text()} {
				if s := i18n.For(lang).T(key); s == "" || s == key {
					t.Errorf("%s in %s: %q", key, lang, s)
				}
			}
		}
		r := x.Rule
		if r.Name = i18n.For("en").T(x.Title()); names[r.Name] || r.Enabled || r.Template != x.Name || len(r.Destinations) > 0 {
			t.Errorf("%+v", r)
		}
		names[r.Name], r.Enabled = true, true
		d.Alerts.Rules = append(d.Alerts.Rules, r)
		if x.System {
			system++
		}
	}
	if err := Validate(d); err != nil {
		t.Error(err)
	}
	if system != 15 || len(names) != 24 || AlertTemplateOf("one-way") == nil || AlertTemplateOf("x") != nil {
		t.Errorf("%d templates, %d of the system", len(names), system)
	}
	if len((&Document{}).Alerts.Rules) != 0 {
		t.Error("a new installation has rules")
	}
}
