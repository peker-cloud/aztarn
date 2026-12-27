// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package goldenstage registers the golden stages of spec 006: a case is
// assembled as the collector does it, each call is closed, measured and
// evaluated, and the result is written as expected/measurements.yaml and
// expected/findings.<profile>.yaml, and what its definitions say of the call as
// expected/trunks.yaml.
package goldenstage

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	assemblystage "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

func init() {
	golden.Register(golden.Stage{Name: "measurements", Run: measurements})
	golden.Register(golden.Stage{Name: "findings", PerProfile: true, Run: findings})
	golden.Register(golden.Stage{Name: "trunks", Run: trunks})
}

// Closed is a call as it would be stored, without its analysis.
type Closed struct {
	Record *writeq.CallRecord
	Detail *callv1.CallDetail
}

// last keeps the calls of the newest case, because its stages run one after
// another. The analysis changes neither the record nor the detail.
var last struct {
	sync.Mutex
	dir   string
	calls []Closed
	start int64
}

// Calls assembles a case and returns its calls in order, and the time of its
// first packet.
func Calls(c *golden.Case) ([]Closed, int64, error) {
	last.Lock()
	defer last.Unlock()
	if last.dir == c.Dir && last.calls != nil {
		return last.calls, last.start, nil
	}
	r, err := assemblystage.Load(c)
	if err != nil {
		return nil, 0, err
	}
	cl, err := closer.New(func(writeq.Record) {}, nil, metrics.New())
	if err != nil {
		return nil, 0, err
	}
	list, _ := assemblystage.Assemble(r)
	slices.SortFunc(list, func(a, b *assembly.Call) int {
		return cmp.Or(cmp.Compare(a.FirstNS, b.FirstNS), cmp.Compare(a.CallID, b.CallID))
	})
	last.dir, last.start, last.calls = c.Dir, r.Start, []Closed{}
	for _, x := range list {
		rec, d := cl.View(x)
		last.calls = append(last.calls, Closed{rec, d})
	}
	return last.calls, last.start, nil
}

func each(in golden.Input, profile string, render func(m *golden.Map, d *callv1.CallDetail, r *analysis.Result, start int64)) (golden.Node, error) {
	calls, start, err := Calls(in.Case)
	if err != nil {
		return nil, err
	}
	all, err := assemblystage.Definitions(in.Case)
	if err != nil {
		return nil, err
	}
	set, ok := all.WithProfile(profile)
	if !ok {
		return nil, fmt.Errorf("goldenstage: no profile %q", profile)
	}
	var failed error
	out := golden.List{}
	for i, c := range calls {
		r := analysis.Analyze(c.Record, c.Detail, set, analysis.Options{Rules: rules.All, Failed: func(rule, why string) {
			failed = fmt.Errorf("goldenstage: rule %s: %s", rule, why)
		}})
		m := golden.NewMap().Set("call_key", golden.Str("c"+strconv.Itoa(i+1)))
		render(m, c.Detail, r, start)
		out = append(out, m)
	}
	return golden.NewMap().Set("calls", out), failed
}

func measurements(in golden.Input) (golden.Node, error) {
	return each(in, definitions.Conservative, func(m *golden.Map, _ *callv1.CallDetail, r *analysis.Result, start int64) {
		s := &r.Session
		m.Set("session", golden.NewMap().
			Set("ring_us", thousand(s.RingMS)).Set("answer_us", thousand(s.AnswerMS)).Set("srd_us", thousand(s.SRDMS)).
			Set("sdd_us", thousand(s.SDDMS)).Set("duration_us", thousand(s.DurationMS)).
			Set("released_by", text(s.ReleasedBy)).Set("final_status", whole(s.FinalStatus)))
		class := golden.Null()
		if r.MediaClass != "" {
			class = golden.Str(r.MediaClass)
		}
		m.Set("media_class", class)
		scores := golden.List{}
		for i := range r.Scores {
			x := golden.NewMap().Set("direction", golden.Str(r.Scores[i].Direction))
			estimate(x, &r.Scores[i].Estimate)
			scores = append(scores, x)
		}
		m.Set("scores", scores)
		streams := golden.List{}
		for i := range r.Streams {
			x := &r.Streams[i]
			y := golden.NewMap().
				Set("node", golden.Str(x.Node)).Set("direction", golden.Str(x.Direction)).
				Set("src", golden.Addr(x.Src)).Set("dst", golden.Addr(x.Dst)).Set("codec", golden.Str(x.Codec))
			if x.Early != nil {
				y.Set("early", phase(x.Early, start))
			}
			if x.Answered != nil {
				y.Set("answered", phase(x.Answered, start))
			}
			y.Set("mos", number(x.MOS.MOS))
			if x.MOS.Reason != "" {
				y.Set("reason", golden.Str(x.MOS.Reason))
			}
			streams = append(streams, y)
		}
		m.Set("streams", streams)
		reports := golden.List{}
		for i := range r.Reports {
			x := &r.Reports[i]
			var mos *float64
			if x.VoIP != nil {
				mos = cmp.Or(x.VoIP.MOSTalks, x.VoIP.MOSListening)
			}
			reports = append(reports, golden.NewMap().
				Set("node", golden.Str(x.Node)).Set("direction", golden.Str(x.Direction)).Set("blocks", golden.Int(int64(x.Blocks))).
				Set("loss_pct", number(x.LossPct)).Set("jitter_mean_us", micros(x.JitterMeanMS)).Set("mos", number(mos)))
		}
		m.Set("reports", reports)
	})
}

func phase(p *analysis.Phase, start int64) golden.Node {
	burst := golden.Null()
	if p.MaxBurstLoss != nil {
		burst = golden.Int(int64(*p.MaxBurstLoss))
	}
	return golden.NewMap().
		Set("packets", golden.Int(int64(p.Packets))).Set("lost", golden.Int(int64(p.Lost))).Set("loss_pct", number(p.LossPct)).Set("max_burst", burst).
		Set("jitter_mean_us", micros(p.JitterMeanMS)).Set("jitter_max_us", micros(p.JitterMax)).
		Set("out_of_order", golden.Int(int64(p.OutOfOrder))).Set("duplicates", golden.Int(int64(p.Duplicates))).Set("silences", golden.Int(int64(p.Silences))).
		Set("first_t_us", since(p.From, start)).Set("last_t_us", since(p.To, start))
}

func estimate(m *golden.Map, e *analysis.Estimate) {
	m.Set("mos", number(e.MOS))
	if e.MOS == nil {
		m.Set("reason", golden.Str(e.Reason))
		return
	}
	m.Set("estimated", golden.Bool(e.Estimated))
	if e.Estimated {
		m.Set("delay_us", micros(e.DelayMS)).Set("delay_from", golden.Str(e.DelayFrom))
	}
}

func findings(in golden.Input) (golden.Node, error) {
	return each(in, in.Profile, func(m *golden.Map, _ *callv1.CallDetail, r *analysis.Result, start int64) {
		list := golden.List{}
		for i := range r.Findings {
			f := &r.Findings[i]
			x := golden.NewMap().
				Set("rule", golden.Str(f.Rule)).Set("rule_version", golden.Int(int64(f.Version))).Set("severity", golden.Str(f.Severity.String())).
				Set("direction", golden.Str(f.Direction)).Set("node", golden.Str(f.Node)).
				Set("measured", quantity(f.Measured)).Set("threshold", quantity(f.Threshold)).
				Set("from_us", moment(f.From, start)).Set("to_us", moment(f.To, start))
			refs := golden.List{}
			for _, e := range f.Evidence {
				if !strings.HasPrefix(e, "range:") {
					refs = append(refs, golden.Str(e))
				}
			}
			list = append(list, x.Set("evidence", refs).Set("confidence", number(f.Confidence)))
		}
		m.Set("findings", list)
		segments := golden.List{}
		for i := range r.Segments {
			s := &r.Segments[i]
			x := golden.NewMap().Set("direction", golden.Str(s.Direction))
			if s.Reason != "" {
				segments = append(segments, x.Set("reason", golden.Str(s.Reason)))
				continue
			}
			segments = append(segments, x.Set("metric", golden.Str(s.Metric)).Set("after", golden.Str(s.After)).Set("before", golden.Str(s.Before)).
				Set("previous", number(s.Previous)).Set("measured", number(&s.Measured)).Set("threshold", number(&s.Threshold)))
		}
		m.Set("segments", segments)
		not := golden.List{}
		for _, o := range r.Outcomes {
			if o.Result != analysis.ResultNotEvaluated {
				continue
			}
			why := golden.List{}
			for _, reason := range o.Reasons {
				why = append(why, golden.Str(reason))
			}
			not = append(not, golden.NewMap().Set("rule", golden.Str(o.Rule)).Set("reasons", why))
		}
		m.Set("not_evaluated", not)
	})
}

// trunks has only something to say of a case with definitions.
func trunks(in golden.Input) (golden.Node, error) {
	set, err := assemblystage.Definitions(in.Case)
	if err != nil || set.Document().Empty() {
		return nil, err
	}
	calls, _, err := Calls(in.Case)
	if err != nil {
		return nil, err
	}
	out := golden.List{}
	for i, c := range calls {
		r := c.Record
		out = append(out, golden.NewMap().Set("call_key", golden.Str("c"+strconv.Itoa(i+1))).
			Set("trunk_in", text(r.Trunk)).Set("trunk_out", text(r.TrunkOut)).
			Set("caller_digits", text(r.CallerDigits)).Set("callee_digits", text(r.CalleeDigits)).Set("destination", text(r.Destination)))
	}
	return golden.NewMap().Set("calls", out), nil
}

func quantity(q *writeq.Quantity) golden.Node {
	if q == nil {
		return golden.Null()
	}
	s := strconv.FormatFloat(q.Value, 'f', -1, 64)
	if q.Unit != "" {
		s += " " + q.Unit
	}
	return golden.Str(s)
}

func number(v *float64) golden.Node {
	if v == nil {
		return golden.Null()
	}
	return golden.Decimal3(*v)
}

func micros(ms *float64) golden.Node {
	if ms == nil {
		return golden.Null()
	}
	return golden.Int(int64(math.Round(1000 * *ms)))
}

func thousand(v *int64) golden.Node {
	if v == nil {
		return golden.Null()
	}
	return golden.Int(1000 * *v)
}

func whole(v *int) golden.Node {
	if v == nil {
		return golden.Null()
	}
	return golden.Int(int64(*v))
}

func text(s *string) golden.Node {
	if s == nil {
		return golden.Null()
	}
	return golden.Str(*s)
}

func since(t time.Time, start int64) golden.Node { return golden.Int((t.UnixNano() - start) / 1000) }

func moment(t *time.Time, start int64) golden.Node {
	if t == nil {
		return golden.Null()
	}
	return since(*t, start)
}
