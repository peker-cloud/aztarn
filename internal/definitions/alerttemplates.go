// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

// AlertTemplate is a rule that comes with the product. It does nothing until
// somebody enables a copy (FR-001a of 009).
type AlertTemplate struct {
	Name   string
	System bool // about Aztarn itself: these can be enabled together
	Rule   AlertRule
}

// Title and Text are the keys of its name and explanation.
func (t *AlertTemplate) Title() string { return "alert.template." + t.Name }

// Text says what it is for.
func (t *AlertTemplate) Text() string { return "alert.template." + t.Name + ".text" }

// AlertTemplates are those of contracts/rules.md of 009, in its order. Those
// about calls have starting points, because their values depend on the traffic.
func AlertTemplates() []AlertTemplate {
	value := func(name, typ string, p AlertParameters, warning, critical float64) AlertTemplate {
		return AlertTemplate{Name: name, Rule: AlertRule{Template: name, Type: typ, Parameters: p, Warning: &warning, Critical: &critical}}
	}
	metric := func(name, metric string, warning, critical float64) AlertTemplate {
		return value(name, AlertMetric, AlertParameters{Metric: metric}, warning, critical)
	}
	weeks := value("asr-weeks", AlertChangeWeeks, AlertParameters{Metric: "asr", Direction: AlertBelow}, -30, -50)
	weeks.Rule.Window = 1800
	out := []AlertTemplate{
		metric("one-way", "one_way", 3, 10),
		metric("no-media", "no_media", 3, 10),
		value("media-in-progress", AlertMediaInProgress, AlertParameters{}, 10, 50),
		metric("loss", "loss", 3, 5),
		metric("ner", "ner", 90, 80),
		value("server-responses", AlertCodes, AlertParameters{Codes: []string{"5xx"}, Share: true}, 10, 30),
		weeks,
		{Name: "no-calls", Rule: AlertRule{Template: "no-calls", Type: AlertNoCalls, Window: 900, Parameters: AlertParameters{Usual: 20}, Severity: "warning"}},
		value("destination-spike", AlertDestinationSpike, AlertParameters{Attempts: 50}, 3, 10),
	}
	for i := range AlertTypes {
		t := &AlertTypes[i]
		if t.Basis != BasisState {
			continue
		}
		r := AlertRule{Template: t.Name, Type: t.Name, Severity: "warning"}
		switch t.Name {
		case AlertStorageUnavailable, AlertStoragePaused, AlertNodeSilent:
			r.Severity = "critical"
		}
		if t.Limit != "" {
			*r.Parameters.pointer(t.Limit) = new(t.Default)
		}
		out = append(out, AlertTemplate{Name: t.Name, System: true, Rule: r})
	}
	return out
}

// AlertTemplateOf returns the one with a name, or nil.
func AlertTemplateOf(name string) *AlertTemplate {
	list := AlertTemplates()
	for i := range list {
		if list[i].Name == name {
			return &list[i]
		}
	}
	return nil
}
