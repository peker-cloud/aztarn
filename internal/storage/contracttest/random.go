// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// goldenCalls are the calls that the collector makes of the golden captures,
// moved to the days of the tests and stored.
func (s *suite) goldenCalls() []*writeq.CallRecord {
	s.t.Helper()
	cases, errs := golden.LoadCorpus(filepath.Join("..", "..", "..", "testdata", "golden"))
	s.ok(errors.Join(errs...))
	cl, err := closer.New(func(writeq.Record) {}, nil, metrics.New())
	s.ok(err)
	var out []*writeq.CallRecord
	for _, c := range cases {
		r, err := goldenstage.Load(c)
		s.ok(err)
		calls, _ := goldenstage.Assemble(r)
		for _, call := range calls {
			rec := cl.Record(call)
			at := day1.Time().Add(time.Duration(len(out)) * 15 * time.Minute) // within the two days
			move := at.Sub(rec.FirstAt)
			rec.Day, rec.FirstAt, rec.LastAt = storage.DateOf(at), at, rec.LastAt.Add(move)
			if rec.AnswerAt != nil {
				rec.AnswerAt = ptr(rec.AnswerAt.Add(move))
			}
			s.write(rec)
			out = append(out, rec)
		}
	}
	if len(out) < 20 {
		s.t.Fatalf("only %d golden calls", len(out))
	}
	return out
}

// writer makes the text of random queries, with values that calls have.
type writer struct {
	*rand.Rand
	recs []*writeq.CallRecord
}

func pick[T any](w *writer, l []T) T { return l[w.IntN(len(l))] }

func (w *writer) query(depth int) string {
	var parts []string
	for range 1 + w.IntN(3) {
		p := ""
		if depth > 0 && w.IntN(3) == 0 {
			p = "(" + w.query(depth-1) + ")"
		} else {
			p = w.condition()
		}
		if w.IntN(4) == 0 {
			p = "-" + p
		}
		parts = append(parts, p)
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out += pick(w, []string{" ", " ", " OR "}) + p
	}
	return out
}

func (w *writer) condition() string {
	for {
		f := pick(w, query.Fields())
		if !f.In(query.Calls) || !f.Measured && w.IntN(4) > 0 {
			continue
		}
		op := pick(w, f.Operators)
		if op == query.OpNone && w.IntN(3) > 0 {
			continue
		}
		return f.Name + ":" + w.value(&f, op)
	}
}

func (w *writer) value(f *query.Field, op query.Operator) string {
	if op == query.OpNone {
		return "none"
	}
	switch f.Type {
	case query.TypeEnum:
		if f.Name == "release" && w.IntN(2) == 0 {
			return pick(w, []string{"16", "17", "34", "0"})
		}
		return pick(w, f.Values)
	case query.TypeAddress:
		return w.address(op)
	case query.TypeInteger, query.TypeDecimal, query.TypeDuration:
		return w.measure(f, op)
	case query.TypeTime:
		return w.moment(op)
	}
	return w.text(f.Name, op)
}

func (w *writer) moment(op query.Operator) string {
	at := func() time.Time {
		return pick(w, w.recs).LastAt.Add(pick(w, []time.Duration{0, 0, time.Microsecond, -time.Second})).Truncate(time.Microsecond)
	}
	write := func(t time.Time) string {
		return t.In(time.FixedZone("", 3600*(w.IntN(24)-12))).Format("2006-01-02T15:04:05.999999Z07:00")
	}
	a, b := at(), at()
	if b.Before(a) {
		a, b = b, a
	}
	if op == query.OpRange {
		return write(a) + ".." + write(b)
	}
	return map[query.Operator]string{query.OpGreater: ">", query.OpGreaterEqual: ">=", query.OpLess: "<", query.OpLessEqual: "<="}[op] + write(a)
}

func (w *writer) address(op query.Operator) string {
	a := netip.MustParseAddr("198.51.100.77")
	if r := pick(w, w.recs); r.Src != nil {
		a = r.Src.Addr()
	}
	if op == query.OpEqual {
		return a.String()
	}
	return netip.PrefixFrom(a, w.IntN(a.BitLen())).Masked().String()
}

func (w *writer) measure(f *query.Field, op query.Operator) string {
	number := func() float64 {
		r := pick(w, w.recs)
		var v *int64
		switch f.Name {
		case "port":
			if r.Dst != nil {
				return float64(r.Dst.Port())
			}
			return 5060
		case "code":
			if r.FinalStatus != nil {
				return float64(*r.FinalStatus)
			}
			return 404
		case "duration":
			v = r.DurationMS
		case "srd":
			v = r.SetupMS
		case "jitter":
			if r.RTPFwd != nil && r.RTPFwd.JitterUS != nil {
				return float64(*r.RTPFwd.JitterUS) / 1000
			}
		case "mos":
			if r.MOSx100 != nil {
				return float64(*r.MOSx100) / 100
			}
			return 3.5
		case "loss":
			for _, t := range []*writeq.RTPTotals{r.RTPFwd, r.RTPRev} {
				if t != nil && t.Lost > 0 {
					return *query.Loss(t.Packets, t.Lost)
				}
			}
		}
		if v == nil || *v > 1e9 {
			return float64(w.IntN(5))
		}
		return float64(*v)
	}
	write := func(n float64) string {
		s := strconv.FormatFloat(math.Round(n*1000)/1000, 'f', -1, 64)
		if f.Type == query.TypeDuration {
			s += "ms"
		}
		return s
	}
	a, b := number(), number()
	switch op {
	case query.OpGreater:
		return ">" + write(a)
	case query.OpGreaterEqual:
		return ">=" + write(a)
	case query.OpLess:
		return "<" + write(a)
	case query.OpLessEqual:
		return "<=" + write(a)
	case query.OpRange:
		return write(min(a, b)) + ".." + write(max(a, b))
	}
	return write(a)
}

func (w *writer) text(field string, op query.Operator) string {
	r := pick(w, w.recs)
	var l []string
	switch field {
	case "from", "from.raw", "number":
		if r.Caller != nil {
			l = []string{*r.Caller}
		}
	case "to", "to.raw":
		if r.Callee != nil {
			l = []string{*r.Callee}
		}
	case "callid":
		l = []string{r.CallID}
	case "group":
		l = []string{r.UUID.String()}
	case "node":
		l = r.Nodes
	case "ua":
		l = r.UserAgents
	case "codec":
		l = r.Codecs
	case "finding":
		l = r.FindingRules
	case "trunk", "trunk.in", "trunk.out", "destination", "tenant":
		for _, s := range []*string{r.Trunk, r.TrunkOut, r.Destination, r.Tenant, r.TenantOut} {
			if s != nil {
				l = append(l, *s)
			}
		}
	case "node.first":
		if r.CountNode != nil {
			l = []string{*r.CountNode}
		}
	}
	v := "nothing"
	if len(l) > 0 {
		v = pick(w, l)
	}
	if w.IntN(4) == 0 {
		v = strings.ToUpper(v)
	}
	// A wildcard goes with a word: the longest part of the value that is one.
	word := ""
	for _, p := range strings.FieldsFunc(v, func(c rune) bool { return c > '~' || strings.ContainsRune(` ()"*\<>,;`, c) }) {
		if len(p) > len(word) {
			word = p
		}
	}
	if word == "" || op == query.OpEqual || op == query.OpContains && field == "ua" {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
	}
	n := 1 + w.IntN(len(word))
	switch op {
	case query.OpPrefix:
		return word[:n] + "*"
	case query.OpSuffix:
		return "*" + word[len(word)-n:]
	}
	i := w.IntN(len(word) - n + 1)
	return "*" + word[i:i+n] + "*"
}

// randomQueries is how many each backend answers, in well under a minute.
const randomQueries = 1500

// Random queries over the golden calls and invented ones: the backend, the
// evaluator and the reference agree. The seed is fixed, so that a query
// that fails does so again.
func searchRandom(t *testing.T, s *suite) {
	recs := append(s.population(300), s.goldenCalls()...)
	w := &writer{Rand: rand.New(rand.NewPCG(4, 1800)), recs: recs}
	core, err := access.Nodes("edge-a", "node-a")
	s.ok(err)
	limited := []access.Scope{core}
	for _, name := range []string{"a tenant and its trunks", "mixed", "a tenant within nodes", "a trunk"} {
		limited = append(limited, scopes(s, core, core, core)[name])
	}
	refused, useful := 0, 0
	for i := range randomQueries {
		text := w.query(2)
		if _, err := query.Parse(text, query.Calls); err != nil {
			if refused++; refused < 4 {
				t.Logf("refused: %s: %v", text, err)
			}
			continue
		}
		q := s.step(text)
		if i%4 == 0 {
			q.Scope = limited[i/4%len(limited)]
		}
		if i%5 == 0 {
			q.From = day1.Time().Add(time.Duration(w.IntN(24)) * time.Hour)
			q.To = q.From.Add(time.Duration(1+w.IntN(24*60)) * time.Minute)
		}
		if i%3 == 0 {
			q.Limit = 1 + w.IntN(20)
			q.Before = &storage.Cursor{Start: pick(w, recs).FirstAt, UUID: pick(w, recs).UUID}
		}
		if n := s.agree(fmt.Sprintf("query %d, %s", i, text), q, recs); n > 0 && n < len(recs) {
			useful++
		}
		if t.Failed() {
			t.Fatal("the other queries are not run")
		}
	}
	if refused*20 > randomQueries || useful*2 < randomQueries {
		t.Errorf("%d queries refused and %d that tell calls apart, of %d", refused, useful, randomQueries)
	}
}
