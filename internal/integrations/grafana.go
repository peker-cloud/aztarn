// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package integrations

import (
	"encoding/json"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// dashboard is one of Grafana, as data. Nothing in it has a color by its
// value: whoever imports it sets their thresholds.
type dashboard struct {
	name  string
	title string // key
	text  string // key
	vars  []variable
	rows  []row
}

type row struct {
	title  string // key
	panels []panel
}

// Kinds of panels, which Grafana has without plugins.
const (
	lines  = "timeseries"
	number = "stat"
)

// Units, as Grafana names them.
const (
	unitNumber    = "short" // of things that are counted
	unitScore     = "none"
	unitPercent   = "percent"
	unitSeconds   = "s"
	unitMS        = "ms"
	unitBytes     = "bytes"
	unitPerSecond = "cps"
	unitPackets   = "pps"
)

type panel struct {
	kind    string
	title   string // key
	unit    string
	queries []promQL
	trunk   bool // its series are of a trunk: they lead to its calls
	wide    int  // of 24
}

type promQL struct {
	expr   string
	legend string // of Grafana, or a key
}

type variable struct{ name, label, from string }

// Variables of the dashboards.
var (
	trunkVar  = variable{"trunk", i18n.Key("integration.var.trunk"), "label_values(aztarn_trunk_attempts_total, trunk)"}
	tenantVar = variable{"tenant", i18n.Key("integration.var.tenant"), "label_values(aztarn_tenant_attempts_total, tenant)"}
	nodeVar   = variable{"node", i18n.Key("integration.var.node"), "label_values(aztarn_node_attempts_total, node)"}
)

// results is the title of the panels by result.
var results = i18n.Key("integration.panel.results")

// resultColors are red only for the codes of errors, as on the pages. The
// palette of Grafana would give red to any.
var resultColors = []struct{ result, color string }{
	{"answered", "blue"}, {"3xx", "purple"}, {"4xx", "light-red"}, {"5xx", "red"}, {"6xx", "dark-red"}, {"none", "#8e8e8e"},
}

const (
	trunks = `trunk=~"$trunk"`
	nodes  = `node=~"$node"`
)

// grew is how much a counter grew in the window of the dashboard, by these
// labels.
func grew(metric, labels, by string) string {
	return "sum" + by + "(increase(" + metric + "{" + labels + "}[$window]))"
}

// share is a percentage of two counters.
func share(part, partLabels, of, labels, by string) string {
	return "100 * " + grew(part, partLabels, by) + " / " + grew(of, labels, by)
}

const byTrunk = " by (trunk) "

// trunkShare is a share of the calls of each trunk.
func trunkShare(part, of string) []promQL {
	return []promQL{{share("aztarn_trunk_"+part, trunks, "aztarn_trunk_"+of, trunks, byTrunk), "{{trunk}}"}}
}

func quantile(q, metric, labels string) string {
	return "histogram_quantile(" + q + ", sum by (trunk, le) (increase(" + metric + "_bucket{" + labels + "}[$window])))"
}

var dashboards = []dashboard{
	{
		name: "traffic", title: i18n.Key("integration.traffic"), text: i18n.Key("integration.traffic.text"), vars: []variable{trunkVar, tenantVar, nodeVar},
		rows: []row{
			{i18n.Key("integration.row.all"), []panel{
				{kind: number, title: i18n.Key("integration.panel.in_progress"), unit: unitNumber, wide: 6, queries: []promQL{{"sum(aztarn_calls_in_progress)", ""}}},
				{kind: number, title: i18n.Key("integration.panel.attempts"), unit: unitNumber, wide: 6, queries: []promQL{{grew("aztarn_calls_attempts_total", "", ""), ""}}},
				{kind: number, title: i18n.Key("integration.panel.asr"), unit: unitPercent, wide: 6, queries: []promQL{{share("aztarn_calls_ended_total", `result="answered"`, "aztarn_calls_ended_total", "", ""), ""}}},
				{kind: number, title: i18n.Key("integration.panel.ner"), unit: unitPercent, wide: 6, queries: []promQL{{share("aztarn_calls_effective_total", "", "aztarn_calls_ended_total", "", ""), ""}}},
				{kind: lines, title: i18n.Key("integration.panel.attempts"), unit: unitNumber, wide: 12, queries: []promQL{{grew("aztarn_calls_attempts_total", "", ""), i18n.Key("integration.panel.attempts")}}},
				{kind: lines, title: results, unit: unitNumber, wide: 12, queries: []promQL{{grew("aztarn_calls_ended_total", "", " by (result) "), "{{result}}"}}},
			}},
			{i18n.Key("integration.row.trunks"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.in_progress"), unit: unitNumber, wide: 12, trunk: true, queries: []promQL{{"sum by (trunk) (aztarn_trunk_in_progress{" + trunks + "})", "{{trunk}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.attempts"), unit: unitNumber, wide: 12, trunk: true, queries: []promQL{{grew("aztarn_trunk_attempts_total", trunks, byTrunk), "{{trunk}}"}}},
			}},
			{i18n.Key("integration.row.tenants"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.in_progress"), unit: unitNumber, wide: 12, queries: []promQL{{`sum by (tenant) (aztarn_tenant_in_progress{tenant=~"$tenant"})`, "{{tenant}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.attempts"), unit: unitNumber, wide: 12, queries: []promQL{{grew("aztarn_tenant_attempts_total", `tenant=~"$tenant"`, " by (tenant) "), "{{tenant}}"}}},
			}},
			{i18n.Key("integration.row.nodes"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.in_progress"), unit: unitNumber, wide: 12, queries: []promQL{{"sum by (node) (aztarn_node_in_progress{" + nodes + "})", "{{node}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.attempts"), unit: unitNumber, wide: 12, queries: []promQL{{grew("aztarn_node_attempts_total", nodes, " by (node) "), "{{node}}"}}},
			}},
		},
	},
	{
		name: "quality", title: i18n.Key("integration.quality"), text: i18n.Key("integration.quality.text"), vars: []variable{trunkVar},
		rows: []row{
			{i18n.Key("integration.row.results"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.asr"), unit: unitPercent, wide: 12, trunk: true, queries: []promQL{{share("aztarn_trunk_ended_total", trunks+`,result="answered"`, "aztarn_trunk_ended_total", trunks, byTrunk), "{{trunk}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.ner"), unit: unitPercent, wide: 12, trunk: true, queries: trunkShare("effective_total", "ended_total")},
				{kind: lines, title: results, unit: unitNumber, wide: 12, trunk: true, queries: []promQL{{grew("aztarn_trunk_ended_total", trunks, " by (trunk, result) "), "{{trunk}} {{result}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.attempts"), unit: unitNumber, wide: 12, trunk: true, queries: []promQL{{grew("aztarn_trunk_attempts_total", trunks, " by (trunk, direction) "), "{{trunk}} {{direction}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.srd"), unit: unitSeconds, wide: 12, trunk: true, queries: []promQL{
					{quantile("0.5", "aztarn_trunk_srd_seconds", trunks), "{{trunk}} p50"}, {quantile("0.9", "aztarn_trunk_srd_seconds", trunks), "{{trunk}} p90"},
				}},
				{kind: lines, title: i18n.Key("integration.panel.acd"), unit: unitSeconds, wide: 12, trunk: true, queries: []promQL{{grew("aztarn_trunk_duration_seconds_sum", trunks, byTrunk) + " / " + grew("aztarn_trunk_duration_seconds_count", trunks, byTrunk), "{{trunk}}"}}},
			}},
			{i18n.Key("integration.row.media"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.one_way"), unit: unitPercent, wide: 12, trunk: true, queries: trunkShare("one_way_total", "media_known_total")},
				{kind: lines, title: i18n.Key("integration.panel.no_media"), unit: unitPercent, wide: 12, trunk: true, queries: trunkShare("no_media_total", "media_known_total")},
				{kind: lines, title: i18n.Key("integration.panel.loss"), unit: unitPercent, wide: 8, trunk: true, queries: trunkShare("packets_lost_total", "packets_expected_total")},
				{kind: lines, title: i18n.Key("integration.panel.jitter"), unit: unitMS, wide: 8, trunk: true, queries: []promQL{{"1000 * " + grew("aztarn_trunk_jitter_seconds_sum", trunks, byTrunk) + " / " + grew("aztarn_trunk_jitter_seconds_count", trunks, byTrunk), "{{trunk}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.mos"), unit: unitScore, wide: 8, trunk: true, queries: []promQL{{grew("aztarn_trunk_mos_sum", trunks, byTrunk) + " / " + grew("aztarn_trunk_mos_count", trunks, byTrunk), "{{trunk}}"}}},
			}},
		},
	},
	{
		name: "reception", title: i18n.Key("integration.reception"), text: i18n.Key("integration.reception.text"),
		rows: []row{
			{i18n.Key("integration.row.reception"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.items"), unit: unitPerSecond, wide: 12, queries: []promQL{{"sum by (kind, source) (rate(collector_ingest_items_total[$__rate_interval]))", "{{kind}} {{source}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.dropped"), unit: unitPerSecond, wide: 12, queries: []promQL{
					{"sum by (reason) (rate(collector_drops_total[$__rate_interval]))", "{{reason}}"}, {"sum by (reason) (rate(collector_hep_refused_total[$__rate_interval]))", "HEP {{reason}}"},
				}},
				{kind: lines, title: i18n.Key("integration.panel.connected"), unit: unitNumber, wide: 12, queries: []promQL{{"sum(collector_agents_connected)", i18n.Key("integration.panel.connected")}}},
				{kind: lines, title: i18n.Key("integration.panel.active"), unit: unitNumber, wide: 12, queries: []promQL{{"sum(collector_active_calls)", i18n.Key("integration.panel.active")}}},
			}},
			{i18n.Key("integration.row.storage"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.queue"), unit: unitBytes, wide: 8, queries: []promQL{{"sum(collector_write_queue_bytes)", i18n.Key("integration.panel.queue")}}},
				{kind: lines, title: i18n.Key("integration.panel.write"), unit: unitSeconds, wide: 8, queries: []promQL{{"histogram_quantile(0.9, sum by (le, result) (rate(collector_write_seconds_bucket[$__rate_interval])))", "p90 {{result}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.free"), unit: unitPercent, wide: 8, queries: []promQL{{"100 * min(collector_storage_free_ratio)", i18n.Key("integration.panel.free")}}},
				{kind: lines, title: i18n.Key("integration.panel.stored"), unit: unitBytes, wide: 12, queries: []promQL{{"sum by (type) (collector_storage_bytes)", "{{type}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.paused"), unit: unitNumber, wide: 12, queries: []promQL{{"max(collector_storage_paused)", i18n.Key("integration.panel.paused")}}},
			}},
			{i18n.Key("integration.row.process"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.cpu"), unit: unitPercent, wide: 8, queries: []promQL{{"100 * sum(rate(collector_process_cpu_seconds_total[$__rate_interval]))", i18n.Key("integration.panel.cpu")}}},
				{kind: lines, title: i18n.Key("integration.panel.memory"), unit: unitBytes, wide: 8, queries: []promQL{{"sum(collector_process_resident_bytes)", i18n.Key("integration.panel.memory")}}},
				{kind: lines, title: i18n.Key("integration.panel.alerts"), unit: unitNumber, wide: 8, queries: []promQL{{`sum by (severity) (collector_alerts_active{silenced="false"})`, "{{severity}}"}}},
			}},
		},
	},
	{
		name: "nodes", title: i18n.Key("integration.nodes"), text: i18n.Key("integration.nodes.text"), vars: []variable{nodeVar},
		rows: []row{
			{i18n.Key("integration.row.capture"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.packets"), unit: unitPackets, wide: 12, queries: []promQL{{"sum by (node, type) (aztarn_agent_packets_per_second{" + nodes + "})", "{{node}} {{type}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.dropped"), unit: unitPerSecond, wide: 12, queries: []promQL{
					{"sum by (node, reason) (rate(aztarn_agent_drops_total{" + nodes + "}[$__rate_interval]))", "{{node}} {{reason}}"},
					{"sum by (node, interface) (rate(aztarn_agent_kernel_drops_total{" + nodes + "}[$__rate_interval]))", "{{node}} {{interface}}"},
				}},
				{kind: lines, title: i18n.Key("integration.panel.dialogs"), unit: unitNumber, wide: 12, queries: []promQL{{"sum by (node) (aztarn_agent_dialogs_active{" + nodes + "})", "{{node}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.flows"), unit: unitNumber, wide: 12, queries: []promQL{{"sum by (node) (aztarn_agent_flows_active{" + nodes + "})", "{{node}}"}}},
			}},
			{i18n.Key("integration.row.resources"), []panel{
				{kind: lines, title: i18n.Key("integration.panel.cpu"), unit: unitPercent, wide: 12, queries: []promQL{{"100 * sum by (node) (rate(aztarn_agent_cpu_seconds_total{" + nodes + "}[$__rate_interval]))", "{{node}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.memory"), unit: unitBytes, wide: 12, queries: []promQL{{"sum by (node) (aztarn_agent_resident_memory_bytes{" + nodes + "})", "{{node}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.agent_queue"), unit: unitBytes, wide: 12, queries: []promQL{{"sum by (node) (aztarn_agent_queue_bytes{" + nodes + "})", "{{node}}"}}},
				{kind: lines, title: i18n.Key("integration.panel.clock"), unit: unitSeconds, wide: 12, queries: []promQL{{"max by (node, source) (collector_node_clock_offset_seconds{" + nodes + "})", "{{node}} {{source}}"}}},
			}},
		},
	},
}

// callsLink leads from a point of a panel to the calls of its trunk, in the
// times of the panel.
const callsLink = "${aztarn_url}/search?q=trunk%3A%22${__field.labels.trunk:percentencode}%22&from=${__from:date:iso}&to=${__to:date:iso}"

type object = map[string]any

// render writes it for Grafana 10 or newer.
func (d *dashboard) render(l i18n.Localizer, public string) ([]byte, error) {
	source := object{"type": "prometheus", "uid": "${datasource}"}
	list := []any{object{"name": "datasource", "type": "datasource", "query": "prometheus", "label": l.T("integration.var.source"), "refresh": 1}}
	for _, v := range d.vars {
		list = append(list, object{
			"name": v.name, "type": "query", "label": l.T(v.label), "datasource": source, "definition": v.from, "query": object{"query": v.from, "refId": "names"},
			"refresh": 2, "includeAll": true, "allValue": ".*", "multi": true, "sort": 1, "current": object{"text": "All", "value": "$__all"},
		})
	}
	window := object{"text": "15m", "value": "15m", "selected": true}
	list = append(list, object{
		"name": "window", "type": "custom", "label": l.T("integration.var.window"), "query": "5m,15m,1h", "current": window,
		"options": []any{object{"text": "5m", "value": "5m"}, window, object{"text": "1h", "value": "1h"}},
	}, object{"name": "aztarn_url", "type": "textbox", "label": l.T("integration.var.url"), "query": public, "current": object{"text": public, "value": public}})

	var panels []any
	id, y := 0, 0
	add := func(p object, x, w, h int) {
		id++
		p["id"], p["gridPos"] = id, object{"x": x, "y": y, "w": w, "h": h}
		panels = append(panels, p)
	}
	for _, r := range d.rows {
		add(object{"type": "row", "title": l.T(r.title), "collapsed": false, "panels": []any{}}, 0, 24, 1)
		y++
		x, high := 0, 0
		for _, p := range r.panels {
			h := 8
			if p.kind == number {
				h = 4
			}
			if x+p.wide > 24 {
				x, y = 0, y+high
			}
			add(p.render(l, source), x, p.wide, h)
			x, high = x+p.wide, h
		}
		y += high
	}
	out := object{
		"uid": "aztarn-" + d.name, "title": l.T(d.title), "description": l.T(d.text), "tags": []string{"aztarn"}, "editable": true, "schemaVersion": 38, "refresh": "1m",
		"time": object{"from": "now-6h", "to": "now"}, "templating": object{"list": list}, "panels": panels, "annotations": object{"list": []any{}},
		"links": []any{object{"type": "dashboards", "tags": []string{"aztarn"}, "title": "Aztarn", "asDropdown": true, "includeVars": false, "keepTime": true}},
	}
	b, err := json.MarshalIndent(out, "", "  ")
	return append(b, '\n'), err
}

func (p *panel) render(l i18n.Localizer, source object) object {
	defaults := object{"unit": p.unit, "color": object{"mode": "palette-classic"}, "thresholds": object{"mode": "absolute", "steps": []any{object{"color": "text", "value": nil}}}}
	options := object{"legend": object{"displayMode": "list", "placement": "bottom", "showLegend": len(p.queries) > 1 || p.queries[0].legend != ""}, "tooltip": object{"mode": "multi", "sort": "desc"}}
	if p.kind == number {
		defaults["color"] = object{"mode": "thresholds"}
		options = object{"colorMode": "none", "graphMode": "none", "reduceOptions": object{"calcs": []string{"lastNotNull"}, "fields": "", "values": false}}
	}
	if p.unit == unitNumber {
		defaults["decimals"] = 0 // Prometheus estimates how much a counter grew
	}
	if p.trunk {
		defaults["links"] = []any{object{"title": l.T("integration.link.calls"), "url": callsLink, "targetBlank": true}}
	}
	overrides := []any{}
	if p.title == results {
		for _, c := range resultColors {
			overrides = append(overrides, object{
				"matcher":    object{"id": "byRegexp", "options": "/" + c.result + "$/"},
				"properties": []any{object{"id": "color", "value": object{"mode": "fixed", "fixedColor": c.color}}},
			})
		}
	}
	var targets []any
	for i, q := range p.queries {
		legend := q.legend
		if t, ok := i18n.Lookup(l.Lang(), legend); ok {
			legend = t
		}
		targets = append(targets, object{"refId": string(rune('A' + i)), "datasource": source, "expr": q.expr, "legendFormat": legend, "range": true})
	}
	return object{"type": p.kind, "title": l.T(p.title), "datasource": source, "targets": targets, "options": options, "fieldConfig": object{"defaults": defaults, "overrides": overrides}}
}
