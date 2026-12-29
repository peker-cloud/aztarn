// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
)

// The strip (006 R-18): the last hours by trunk, or by node without trunks.
const (
	stripRange = 12 * time.Hour
	stripStep  = time.Hour
	stripRows  = 50
)

// FigureNames are the metrics of the last hour, in the order of
// Strip.All and StripRow.Hour. The first one is that of the cells.
var FigureNames = [3]string{"ner", "asr", "one_way"}

var figureMetrics = func() (out []int) {
	for _, name := range FigureNames {
		out = append(out, definitions.MetricIndex(name))
	}
	return out
}()

// Strip is the quality of the last hours of a scope.
type Strip struct {
	By     string      `json:"by"`
	Bounds []time.Time `json:"bounds"` // of the cells, and their end
	All    []Figure    `json:"all"`    // of every call of the last hour; nil when they were not read
	Rows   []StripRow  `json:"rows"`
	More   bool        `json:"more"`   // than rows
	Twice  bool        `json:"twice"`  // a call can count more than once in a value
	Reason *string     `json:"reason"` // the code why there are no values
}

// StripRow is a trunk or a node.
type StripRow struct {
	Name  string      `json:"name"`
	Label string      `json:"label"`
	Calls *string     `json:"calls"` // the search that finds them; nil when none does
	Hour  []Figure    `json:"hour"`
	Cells []StripCell `json:"cells"`
}

// Figure is a value with what it is a share of.
type Figure struct {
	Value float64 `json:"value"`
	Of    int64   `json:"of"`
	Few   bool    `json:"few,omitempty"`
	// Crossed is the severity of the threshold that it crosses, or "default"
	// while nobody confirmed it.
	Crossed string `json:"crossed,omitempty"`
}

// StripCell is the value of one step.
type StripCell struct {
	Figure
	Calls    int64  `json:"calls"`
	Observed string `json:"observed"`
	Expired  bool   `json:"expired,omitempty"` // only the statistics of its calls remain
}

// CrossedAs is how the threshold that a value crosses is shown; empty when it
// crosses none.
func CrossedAs(c *quality.Crossed) string {
	switch {
	case c == nil:
		return ""
	case !c.Origin.Set():
		return "default"
	case c.Critical:
		return writeq.SeverityCritical.String()
	}
	return writeq.SeverityWarning.String()
}

func figuresOf(c *quality.Cell) []Figure {
	out := make([]Figure, len(FigureNames))
	for i := range c.Values {
		x := &c.Values[i]
		out[i] = Figure{Value: x.Value, Of: x.Of, Few: x.Few && x.Of > 0, Crossed: CrossedAs(x.Crossed)}
	}
	return out
}

// CallsOf is the search with the calls that count in a trunk, node or
// destination, or in none of them; false when no search finds them. Somebody
// who may see some nodes only gets the calls that count there.
func CallsOf(s access.Scope, by, name string) (string, bool) {
	field := map[string]string{quality.ByTrunk: "trunk", quality.ByNode: "node.first", quality.ByDestination: "destination", quality.ByTenant: "tenant"}[by]
	var text string
	switch {
	case field == "":
	case name == quality.Other && by != quality.ByNode:
		return "", false
	case name == quality.None:
		text = query.Compose(field, query.OpNone, "")
	default:
		text = query.Compose(field, query.OpEqual, name)
	}
	if !s.All() && by != quality.ByNode {
		var nodes []string
		own, _ := s.OnlyNodes()
		for _, n := range own {
			nodes = append(nodes, query.Compose("node.first", query.OpEqual, n))
		}
		some := strings.Join(nodes, " OR ")
		if len(nodes) > 1 {
			some = "(" + some + ")"
		}
		text = strings.TrimSpace(text + " " + some)
	}
	return text, true
}

type viewer func(context.Context, quality.Request) (*quality.View, error)

// strip reads the last hours.
func (x *sums) strip(ctx context.Context, read viewer, trunks bool) *Strip {
	out := &Strip{By: quality.ByNode, Bounds: []time.Time{}, Rows: []StripRow{}}
	if trunks && quality.Divides(x.scope, quality.ByTrunk) || !quality.Divides(x.scope, quality.ByNode) {
		out.By = quality.ByTrunk
	}
	if err := x.readStrip(ctx, read, out); err != nil {
		code := errcode.StorageUnreachable
		if e, ok := errors.AsType[*errcode.Error](err); ok {
			code = e.Code
		}
		return &Strip{By: out.By, Bounds: []time.Time{}, Rows: []StripRow{}, Reason: new(code.ID())}
	}
	return out
}

func (x *sums) readStrip(ctx context.Context, read viewer, out *Strip) error {
	ask := func(by string, last, step time.Duration, metrics []int) (*quality.View, error) {
		return read(ctx, quality.Request{
			Identity: &access.Identity{Kind: "panel", ID: scopeKey(x.scope), Scope: x.scope},
			Range:    query.RangeText{Last: query.LastText(last), Zone: x.zone.String()}, Step: step, Whole: step == 0, By: by, Metrics: metrics,
		})
	}
	all, err := ask("", time.Hour, 0, figureMetrics)
	if err != nil {
		return err
	}
	hour, err := ask(out.By, time.Hour, 0, figureMetrics)
	if err != nil {
		return err
	}
	v, err := ask(out.By, stripRange, stripStep, figureMetrics[:1])
	if err != nil {
		return err
	}
	out.Twice = v.Twice || all.Twice
	out.All = figuresOf(&all.Cells[0][0])
	last := map[string]*quality.Cell{}
	for i := range hour.Groups {
		last[hour.Groups[i].Name] = &hour.Cells[i][0]
	}
	for _, at := range v.Bounds {
		out.Bounds = append(out.Bounds, at.UTC())
	}
	out.More = v.Next != "" || len(v.Groups) > stripRows
	for i, g := range v.Groups[:min(stripRows, len(v.Groups))] {
		r := StripRow{Name: g.Name, Label: g.Label, Hour: make([]Figure, len(FigureNames)), Cells: make([]StripCell, len(v.Cells[i]))}
		if text, ok := CallsOf(x.scope, out.By, g.Name); ok {
			r.Calls = &text
		}
		if c := last[g.Name]; c != nil {
			r.Hour = figuresOf(c)
		}
		for j := range v.Cells[i] {
			c := &v.Cells[i][j]
			r.Cells[j] = StripCell{Calls: c.Calls, Observed: c.Observed, Expired: v.Expired(v.Bounds[j])}
			if len(c.Values) > 0 {
				r.Cells[j].Figure = figuresOf(c)[0]
			}
		}
		out.Rows = append(out.Rows, r)
	}
	return nil
}

// namesOf are the trunks of a call whose names a scope sees, and whether it
// has another one.
func namesOf(r *live.IndexRow, s *access.Scope) (in, out string, hidden bool) {
	in, out = r.TrunkIn, r.TrunkOut
	for _, x := range []*string{&in, &out} {
		if *x != "" && !s.SeesTrunk(*x) {
			*x, hidden = "", true
		}
	}
	return in, out, hidden
}

// trunksOf are the trunks through which a call goes, each once; none is one
// too. One whose name is hidden is not there.
func trunksOf(r *live.IndexRow, s *access.Scope) []string {
	switch in, out, hidden := namesOf(r, s); {
	case in == "" && out == "" && hidden:
		return nil
	case in == "" && out == "":
		return []string{quality.None}
	case in == "" || in == out:
		return []string{out}
	case out == "":
		return []string{in}
	default:
		return []string{in, out}
	}
}
