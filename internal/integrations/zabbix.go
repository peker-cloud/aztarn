// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package integrations

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/peker-cloud/aztarn/internal/alerts/notify/zabbix"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// templateName is that of the template and of its group, which triggers name.
const templateName = "Aztarn"

// allowed is the macro with the addresses that values are taken from. Zabbix
// 8.0 takes them only from its own server unless an item says another thing,
// and the versions before from everywhere. With the macro all do the first.
const (
	allowed = "{$AZTARN.HOSTS}"
	itself  = "127.0.0.1,::1"
)

// The parts of a template that are used here, in the format of Zabbix 6.0.
type (
	zItem struct {
		UUID        string     `yaml:"uuid"`
		Name        string     `yaml:"name"`
		Type        string     `yaml:"type"`
		Key         string     `yaml:"key"`
		Delay       string     `yaml:"delay"`
		History     string     `yaml:"history,omitempty"`
		Trends      string     `yaml:"trends,omitempty"`
		ValueType   string     `yaml:"value_type,omitempty"`
		Units       string     `yaml:"units,omitempty"`
		Description string     `yaml:"description,omitempty"`
		ValueMap    *zName     `yaml:"valuemap,omitempty"`
		Tags        []zTag     `yaml:"tags,omitempty"`
		Triggers    []zTrigger `yaml:"triggers,omitempty"`
		Allowed     string     `yaml:"allowed_hosts"`
	}
	zMacro struct {
		Macro       string `yaml:"macro"`
		Value       string `yaml:"value"`
		Description string `yaml:"description"`
	}
	zTrigger struct {
		UUID        string `yaml:"uuid"`
		Expression  string `yaml:"expression"`
		Name        string `yaml:"name"`
		OpData      string `yaml:"opdata,omitempty"`
		Status      string `yaml:"status,omitempty"`
		Priority    string `yaml:"priority"`
		Description string `yaml:"description,omitempty"`
	}
	zDiscovery struct {
		UUID        string     `yaml:"uuid"`
		Name        string     `yaml:"name"`
		Type        string     `yaml:"type"`
		Key         string     `yaml:"key"`
		Delay       string     `yaml:"delay"`
		Lifetime    string     `yaml:"lifetime"`
		Description string     `yaml:"description,omitempty"`
		Allowed     string     `yaml:"allowed_hosts"`
		Items       []zItem    `yaml:"item_prototypes"`
		Triggers    []zTrigger `yaml:"trigger_prototypes"`
	}
	zName struct {
		Name string `yaml:"name"`
	}
	zTag struct {
		Tag   string `yaml:"tag"`
		Value string `yaml:"value"`
	}
	zGroup struct {
		UUID string `yaml:"uuid"`
		Name string `yaml:"name"`
	}
	zMapping struct {
		Value    string `yaml:"value"`
		NewValue string `yaml:"newvalue"`
	}
	zValueMap struct {
		UUID     string     `yaml:"uuid"`
		Name     string     `yaml:"name"`
		Mappings []zMapping `yaml:"mappings"`
	}
	zTemplate struct {
		UUID        string       `yaml:"uuid"`
		Template    string       `yaml:"template"`
		Name        string       `yaml:"name"`
		Description string       `yaml:"description"`
		Groups      []zName      `yaml:"groups"`
		Items       []zItem      `yaml:"items"`
		Discoveries []zDiscovery `yaml:"discovery_rules"`
		Macros      []zMacro     `yaml:"macros"`
		ValueMaps   []zValueMap  `yaml:"valuemaps"`
	}
	zExport struct {
		Version   string      `yaml:"version"`
		Groups    []zGroup    `yaml:"groups"`
		Templates []zTemplate `yaml:"templates"`
		Triggers  []zTrigger  `yaml:"triggers"`
	}
)

// id is the UUID of a part, which stays the same in every version and
// language: with another one, an import would replace the part with its
// history.
func id(of string) string {
	b := sha256.Sum256([]byte("aztarn zabbix " + of))
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80 // version 4, the only one that Zabbix takes
	return hex.EncodeToString(b[:16])
}

// severities of Aztarn as numbers, and their priority in Zabbix.
var severities = []struct{ text, priority string }{
	{i18n.Key("integration.zabbix.none"), ""}, {i18n.Key("ui.severity.info"), "INFO"}, {i18n.Key("ui.severity.notice"), "WARNING"}, {i18n.Key("ui.severity.warning"), "AVERAGE"}, {i18n.Key("ui.severity.critical"), "HIGH"},
}

const (
	kindFloat  = "FLOAT"
	kindNumber = "" // UNSIGNED, which is not written because it is the default
	kindText   = "TEXT"
	kindChar   = "CHAR"
)

// zValue is what an item has: the end of its key, for those of a trunk or node.
type zValue struct {
	end, name, kind, units string
	severity               bool
}

var (
	trunkValues = []zValue{
		{"attempts", i18n.Key("integration.zabbix.attempts"), kindNumber, "", false},
		{"in_progress", i18n.Key("integration.zabbix.in_progress"), kindNumber, "", false},
		{"asr", i18n.Key("integration.zabbix.asr"), kindFloat, "%", false},
		{"ner", i18n.Key("integration.zabbix.ner"), kindFloat, "%", false},
		{"one_way", i18n.Key("integration.zabbix.one_way"), kindFloat, "%", false},
		{"severity", i18n.Key("integration.zabbix.severity"), kindNumber, "", true},
		{"alert", i18n.Key("integration.zabbix.alert"), kindText, "", false},
	}
	nodeValues = []zValue{
		{"state", i18n.Key("integration.zabbix.state"), kindChar, "", false},
		{"silent_s", i18n.Key("integration.zabbix.silent"), kindNumber, "s", false},
		{"severity", i18n.Key("integration.zabbix.severity"), kindNumber, "", true},
		{"alert", i18n.Key("integration.zabbix.alert"), kindText, "", false},
	}
	otherValues = []zValue{
		{zabbix.KeyAlerts, i18n.Key("integration.zabbix.alerts"), kindNumber, "", false},
		{zabbix.KeySeverity, i18n.Key("integration.zabbix.severity"), kindNumber, "", true},
		{zabbix.KeyAlert, i18n.Key("integration.zabbix.alert"), kindText, "", false},
		{zabbix.KeyTest, i18n.Key("integration.zabbix.test"), kindText, "", false},
	}
)

// template is that of Zabbix, for one host (R-11 of 009). Its triggers read
// the highest severity, so the thresholds are only in Aztarn.
func template(l i18n.Localizer, _ string) ([]byte, error) {
	const mapped = "Aztarn severity"
	item := func(v zValue, key, prefix string, tags ...zTag) zItem {
		it := zItem{UUID: id("item " + key), Name: prefix + l.T(v.name), Type: "TRAP", Key: key, Delay: "0", ValueType: v.kind, Units: v.units, Tags: tags, Allowed: allowed}
		if v.kind == kindText || v.kind == kindChar {
			it.Trends = "0"
		}
		if v.severity {
			it.ValueMap = &zName{mapped}
		}
		return it
	}
	// One for each severity, of which at most one is active.
	triggers := func(severity, alert, name string) (out []zTrigger) {
		for i, s := range severities[1:] {
			n := strconv.Itoa(i + 1)
			out = append(out, zTrigger{
				UUID: id("trigger " + severity + " " + n), Expression: "last(/" + templateName + "/" + severity + ")=" + n + " and length(last(/" + templateName + "/" + alert + "))>=0",
				Name: name + " (" + l.T(s.text) + ")", OpData: "{ITEM.LASTVALUE2}", Priority: s.priority,
			})
		}
		return out
	}
	discovery := func(key, macro, name, trigger, tag string, values []zValue, keyOf func(string, string) string, tags ...zTag) zDiscovery {
		d := zDiscovery{UUID: id("discovery " + key), Name: l.T(name), Type: "TRAP", Key: key, Delay: "0", Lifetime: "30d", Allowed: allowed}
		tags = append([]zTag{{tag, macro}}, tags...)
		for _, v := range values {
			d.Items = append(d.Items, item(v, keyOf(v.end, macro), macro+": ", tags...))
		}
		d.Triggers = triggers(keyOf("severity", macro), keyOf("alert", macro), l.T(trigger, macro))
		return d
	}
	t := zTemplate{UUID: id("template"), Template: templateName, Name: templateName, Description: l.T("integration.zabbix.about"), Groups: []zName{{"Templates/" + templateName}}}
	t.Macros = []zMacro{{allowed, itself, l.T("integration.zabbix.hosts")}}
	for _, v := range otherValues {
		t.Items = append(t.Items, item(v, v.end, "", zTag{"aztarn", "installation"}))
	}
	running := item(zValue{name: i18n.Key("integration.zabbix.running")}, zabbix.KeyRunning, "", zTag{"aztarn", "installation"})
	running.Triggers = []zTrigger{{
		UUID: id("trigger running"), Expression: "nodata(/" + templateName + "/" + zabbix.KeyRunning + ",5m)=1", Name: l.T("integration.zabbix.silent_aztarn"),
		Status: "DISABLED", Priority: "HIGH", Description: l.T("integration.zabbix.silent_aztarn.text"),
	}}
	t.Items = append(t.Items, running)
	t.Discoveries = []zDiscovery{
		discovery(zabbix.KeyTrunks, zabbix.MacroTrunk, i18n.Key("integration.zabbix.trunks"), i18n.Key("integration.zabbix.on_trunk"), "trunk", trunkValues, zabbix.TrunkKey, zTag{"tenant", zabbix.MacroTenant}),
		discovery(zabbix.KeyNodes, zabbix.MacroNode, i18n.Key("integration.zabbix.nodes"), i18n.Key("integration.zabbix.on_node"), "node", nodeValues, zabbix.NodeKey),
	}
	m := zValueMap{UUID: id("severities"), Name: mapped}
	for i, s := range severities {
		m.Mappings = append(m.Mappings, zMapping{strconv.Itoa(i), l.T(s.text)})
	}
	t.ValueMaps = []zValueMap{m}
	var b bytes.Buffer
	y := yaml.NewEncoder(&b)
	y.SetIndent(2)
	err := y.Encode(map[string]zExport{"zabbix_export": {
		Version: "6.0", Groups: []zGroup{{id("group"), "Templates/" + templateName}}, Templates: []zTemplate{t},
		Triggers: triggers(zabbix.KeySeverity, zabbix.KeyAlert, l.T("integration.zabbix.on_aztarn")),
	}})
	return b.Bytes(), err
}
