// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Quality is the answer of GET /quality.
type Quality struct {
	QualityHead
	Cells []QualityCell `json:"cells"` // one for each step and group, by time
}

// QualityHead is Quality without its cells.
type QualityHead struct {
	Range Range   `json:"range"` // in whole steps
	Step  string  `json:"step"`  // `1m`, `15m`, `30m`, `1h` or `1d`
	By    *string `json:"by"`    // as in the request
	// CountedBy: `first_node` counts a call once, under the node that observed
	// it first; `every_trunk` counts it under the trunk that it came from and
	// the one that it went to; `every_tenant` under each tenant that it is of.
	CountedBy string `json:"counted_by"`
	// SumExceedsTotal: a call can count in more than one group.
	SumExceedsTotal bool `json:"sum_exceeds_total"`
	// CountedTwice: a call can count more than once in a value, because the
	// caller is limited by, or asked for, several trunks or tenants.
	CountedTwice bool           `json:"counted_twice"`
	Groups       []QualityGroup `json:"groups"`
	Weeks        int            `json:"weeks"`   // that it is compared with
	Partial      bool           `json:"partial"` // the comparison did not end in time
	Next         *string        `json:"next"`    // cursor of the groups that follow
}

// QualityGroup is a trunk, node, destination or tenant: the one in by. Without by
// there is one group without any.
type QualityGroup struct {
	Trunk       *string `json:"trunk"` // `none`: calls without a trunk; `other`: those over the limit
	Node        *string `json:"node"`
	Destination *string `json:"destination"`
	Tenant      *string `json:"tenant"`
	Label       *string `json:"label"` // of a trunk or tenant that has one
}

// QualityCell has the values of a group in one step.
type QualityCell struct {
	At    time.Time `json:"at"`    // start of the step
	Group int       `json:"group"` // position in groups, from 0
	Calls int64     `json:"calls"`
	// Observed: `full`, `part` or `none`: how much of the step the collector
	// was running.
	Observed string                  `json:"observed"`
	Values   map[string]QualityValue `json:"values"` // by metric; empty when nothing was observed
}

// QualityValue is a metric of a cell.
type QualityValue struct {
	Value *float64 `json:"value"` // null when no call has it
	Of    int64    `json:"of"`    // calls that it is a share of, or that it was measured in
	Few   bool     `json:"few"`   // too few calls to compare it with a threshold
	// Threshold is the highest one that the value crosses.
	Threshold *QualityThreshold `json:"threshold"`
	Base      *QualityBase      `json:"base"` // null without weeks
}

// QualityThreshold is a threshold of the views.
type QualityThreshold struct {
	Level  string  `json:"level"` // `warning` or `critical`
	Value  float64 `json:"value"`
	Origin string  `json:"origin"` // `default`, or `set` once an administrator set or confirmed it
}

// QualityBase is the same local time in the weeks before.
type QualityBase struct {
	Value *float64 `json:"value"`
	Of    int64    `json:"of"`
	Weeks int      `json:"weeks"` // how many had data
}

// QualityBreakdown is the answer of GET /quality/breakdown.
type QualityBreakdown struct {
	Range        Range            `json:"range"` // in whole minutes, or quarters of an hour for an older one
	Calls        int64            `json:"calls"`
	CountedTwice bool             `json:"counted_twice"` // as in GET /quality
	Codes        []QualityCode    `json:"codes"`         // of the attempts that were not answered
	Findings     []QualityFinding `json:"findings"`      // by rule
	SetupTime    QualitySetup     `json:"setup_time"`
}

// QualityCode counts the calls that ended with a status.
type QualityCode struct {
	Code  *int   `json:"code"`  // null when they ended without an answer
	Class string `json:"class"` // `3xx` to `6xx`, or `none`
	Calls int64  `json:"calls"`
}

// QualityFinding counts the calls with a finding.
type QualityFinding struct {
	Rule       string `json:"rule"`
	Severity   string `json:"severity"`
	Suppressed bool   `json:"suppressed"`
	Calls      int64  `json:"calls"`
}

// QualitySetup is how long the calls took to be answered, or to fail.
type QualitySetup struct {
	Successful []QualityRange `json:"successful"`
	Failed     []QualityRange `json:"failed"`
}

// QualityRange counts the calls with a time between two others.
type QualityRange struct {
	FromMS float64 `json:"from_ms"`
	ToMS   float64 `json:"to_ms"`
	Calls  int64   `json:"calls"`
}

func qualityEndpoints() []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	return []endpoint{
		{
			method: http.MethodGet, path: "/quality", doc: "Measurements of the calls by time step.", rule: view, answer: Quality{},
			params: append(rangeParams[:len(rangeParams):len(rangeParams)],
				param{name: "metric", doc: "One of " + strings.Join(quality.MetricNames(), ", ") + ". All by default.", many: true},
				param{name: "by", doc: "trunk, node, destination or tenant. Everything together by default."},
				param{name: "step", doc: "Length of a time step: 1m, 15m, 30m, 1h or 1d, with at most 1,500 steps. By the length of the range by default. 1m is kept for 30 days."},
				param{name: "trunk", doc: "Only these trunks; none for the calls without one. Not together with destination.", many: true},
				param{name: "node", doc: "Only the calls that these nodes observed first.", many: true},
				param{name: "destination", doc: "Only these destinations; none for the calls without one.", many: true},
				param{name: "tenant", doc: "Only the calls of these tenants. Not with a node together with a trunk or a destination.", many: true},
				param{name: "weeks", doc: "Compare with the same local time of up to 8 weeks before. 0 by default.", kind: "integer"},
				param{name: "cursor", doc: "The groups after those of the page that gave it. The other parameters must be the same."},
			),
			serve: qualityView,
		},
		{
			method: http.MethodGet, path: "/quality/breakdown", doc: "Failures by code, findings by rule and times until the answer of a whole range.", rule: view, answer: QualityBreakdown{},
			params: append(rangeParams[:len(rangeParams):len(rangeParams)],
				param{name: "trunk", doc: "Only this trunk; none for the calls without one. Not together with destination."},
				param{name: "node", doc: "Only the calls that this node observed first."},
				param{name: "destination", doc: "Only this destination; none for the calls without one."},
				param{name: "tenant", doc: "Only the calls of this tenant. Not with a node together with a trunk or a destination."},
			),
			serve: func(c *call) error {
				v, all, err := c.QualityBreakdown(c.qualityRequest())
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, breakdown(v, all))
			},
		},
	}
}

func (c *Caller) views() (*quality.Views, error) {
	if c.s.o.Quality == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	return c.s.o.Quality, nil
}

// Quality reads the statistics of the calls that the caller may see.
func (c *Caller) Quality(r quality.Request) (*quality.View, error) {
	x, err := c.views()
	if err != nil {
		return nil, err
	}
	r.Identity = c.who
	return x.View(c.ctx, r)
}

// QualityBreakdown reads everything that is counted in a range.
func (c *Caller) QualityBreakdown(r quality.Request) (*quality.View, *quality.Values, error) {
	x, err := c.views()
	if err != nil {
		return nil, nil, err
	}
	r.Identity = c.who
	return x.Breakdown(c.ctx, r)
}

func (c *call) qualityRequest() quality.Request {
	return quality.Request{Range: c.rangeText(), Trunks: c.params["trunk"], Nodes: c.params["node"], Destinations: c.params["destination"], Tenants: c.params["tenant"]}
}

func qualityView(c *call) error {
	r, err := c.viewRequest(quality.MaxWeeks)
	if err != nil {
		return err
	}
	if max(len(r.Nodes), len(r.Trunks), len(r.Destinations), len(r.Tenants)) > maxFilter {
		return invalid(fmt.Sprintf("a filter has more than %d values", maxFilter))
	}
	if r.Metrics, err = Metrics(c.params["metric"]); err != nil {
		return err
	}
	v, err := c.Quality(r)
	if err != nil {
		return err
	}
	head := qualityHead(c, v)
	return stream(c, &head, "cells", func(yield func(QualityCell) bool) {
		for i := range len(v.Bounds) - 1 {
			for g := range v.Groups {
				if !yield(qualityCell(v, g, i)) {
					return
				}
			}
		}
	})
}

// viewRequest reads what every view over time takes.
func (c *call) viewRequest(maxWeeks int) (r quality.Request, err error) {
	r = c.qualityRequest()
	if r.By = c.params.Get("by"); c.params.Has("by") && r.By == "" {
		return r, invalid("by is empty")
	}
	if s := c.params.Get("step"); s != "" {
		if r.Step, err = quality.ParseStep(s); err != nil {
			return r, err
		}
	}
	if r.Weeks, err = c.number("weeks", 0, 0, maxWeeks); err != nil {
		return r, err
	}
	if s := c.params.Get("cursor"); s != "" {
		err = OpenGroups(s, &r)
	}
	return r, err
}

func qualityHead(c *call, v *quality.View) QualityHead {
	head := QualityHead{
		Range: Range{v.Range.From, v.Range.To, v.DefaultRange && !c.params.Has("cursor")}, Step: quality.StepText(v.Step), By: text(v.By), CountedBy: "first_node",
		SumExceedsTotal: v.Exceeds, CountedTwice: v.Twice, Groups: []QualityGroup{}, Weeks: v.Weeks, Partial: v.Partial,
	}
	switch v.By {
	case quality.ByTrunk:
		head.CountedBy = "every_trunk"
	case quality.ByTenant:
		head.CountedBy = "every_tenant"
	}
	if v.Next != "" {
		head.Next = new(NextGroups(v))
	}
	for i := range v.Groups {
		g := &v.Groups[i]
		x := QualityGroup{Label: text(g.Label)}
		switch v.By {
		case quality.ByTrunk:
			x.Trunk = &g.Name
		case quality.ByNode:
			x.Node = &g.Name
		case quality.ByDestination:
			x.Destination = &g.Name
		case quality.ByTenant:
			x.Tenant = &g.Name
		}
		head.Groups = append(head.Groups, x)
	}
	return head
}

// Metrics returns the positions of metrics; of all of them without names.
func Metrics(names []string) ([]int, error) {
	if len(names) == 0 {
		names = quality.MetricNames()
	}
	var out []int
	seen := map[string]bool{}
	for _, name := range names {
		i := definitions.MetricIndex(name)
		if i < 0 || seen[name] {
			return nil, invalid("metric is not one or more different ones of " + strings.Join(quality.MetricNames(), ", "))
		}
		seen[name] = true
		out = append(out, i)
	}
	return out, nil
}

func qualityCell(v *quality.View, group, step int) QualityCell {
	c := &v.Cells[group][step]
	out := QualityCell{At: v.Bounds[step], Group: group, Calls: c.Calls, Observed: c.Observed, Values: map[string]QualityValue{}}
	for i := range c.Values {
		x := &c.Values[i]
		q := QualityValue{Value: known(x.Value, x.Of), Of: x.Of, Few: x.Few}
		if t := x.Crossed; t != nil {
			q.Threshold = &QualityThreshold{Level: "warning", Value: t.Value, Origin: origin(t.Origin)}
			if t.Critical {
				q.Threshold.Level = "critical"
			}
		}
		if b := x.Base; b != nil {
			q.Base = &QualityBase{known(b.Value, b.Of), b.Of, b.Weeks}
		}
		out.Values[definitions.ViewMetrics[v.Metrics[i]].Name] = q
	}
	return out
}

// known rounds a value; nil when no call has it.
func known(v float64, of int64) *float64 {
	if of == 0 {
		return nil
	}
	return new(math.Round(v*1000) / 1000)
}

func breakdown(v *quality.View, all *quality.Values) *QualityBreakdown {
	out := &QualityBreakdown{
		Range: Range{v.Range.From, v.Range.To, v.DefaultRange}, Calls: max(all.Counts[quality.Calls], 0), CountedTwice: v.Twice, Codes: []QualityCode{}, Findings: []QualityFinding{},
		SetupTime: QualitySetup{setupTimes(all.Setup), setupTimes(all.Failed)},
	}
	for _, x := range all.Codes {
		c := QualityCode{Class: "none", Calls: x.N}
		if x.Status > 0 {
			c.Code, c.Class = new(x.Status), fmt.Sprintf("%dxx", x.Status/100)
		}
		out.Codes = append(out.Codes, c)
	}
	for _, x := range all.Findings {
		out.Findings = append(out.Findings, QualityFinding{x.Rule, x.Severity.String(), x.Suppressed, x.N})
	}
	return out
}

func setupTimes(d quality.Distribution) []QualityRange {
	out := []QualityRange{}
	for _, b := range d {
		from, to := quality.SetupScale.Range(b.At)
		out = append(out, QualityRange{math.Round(from), math.Round(to), b.N})
	}
	return out
}

// groupCursor is where the next page of groups begins. It has nothing that
// the page did not have, so it needs no signature.
type groupCursor struct {
	From  time.Time `json:"f"`
	To    time.Time `json:"t"`
	After string    `json:"a"`
}

// NextGroups makes the cursor of the groups that follow a view.
func NextGroups(v *quality.View) string {
	return groupCursor{v.Asked.From, v.Asked.To, v.Next}.text()
}

func (x groupCursor) text() string {
	b, _ := json.Marshal(x) // no such value fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// openCursor reads where a page begins, and its range.
func openCursor(s string) (*groupCursor, error) {
	var x groupCursor
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || json.Unmarshal(b, &x) != nil || x.After == "" || !x.To.After(x.From) || x.From.Year() < 1970 || x.To.Year() > 9998 {
		return nil, errcode.New(errcode.SearchCursorInvalid)
	}
	return &x, nil
}

// OpenGroups continues a request where a cursor says.
//
//aztarn:parser
func OpenGroups(s string, r *quality.Request) error {
	x, err := openCursor(s)
	if err != nil {
		return err
	}
	r.Range = query.RangeText{From: x.From.UTC().Format(time.RFC3339Nano), To: x.To.UTC().Format(time.RFC3339Nano), Zone: r.Range.Zone}
	r.After = x.After
	return nil
}
