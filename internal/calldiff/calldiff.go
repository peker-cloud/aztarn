// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldiff

import (
	"iter"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
)

// MaxMessages is how many messages of each call are compared.
const MaxMessages = 500

// Side is one of the two calls.
type Side struct {
	UUID     string
	Summary  []Value
	Messages iter.Seq[api.Message]
}

// Value is a value of the summary of a call, as it is shown. It is nil when
// it was not observed.
type Value struct {
	Name string
	Text *string
}

// State is how a message of one call relates to the other call.
type State string

// States of a row.
const (
	Equal      State = "equal"
	Different  State = "different"
	OnlyFirst  State = "only_first"
	OnlySecond State = "only_second"
)

// Part is where in a message a difference is.
type Part string

// Parts of a message.
const (
	InLine   Part = "line" // the first one
	InHeader Part = "header"
	InSDP    Part = "sdp"
	InBody   Part = "body" // of another type
)

// Difference is a value that is not the same in both messages. A side that
// does not have it is nil.
type Difference struct {
	Part          Part
	Name          string // of a header
	First, Second *string
	// Unique says that only what every call has of its own differs, such as
	// a tag.
	Unique bool
}

// Row is a message of the first call beside the one of the second that is
// its equivalent. Without one, its side is nil.
type Row struct {
	State         State
	First, Second *Message
	Differences   []Difference
}

// Message is a message with the time since the first one of its call.
type Message struct {
	api.Message
	After time.Duration
}

// Fact is a value of the summary of both calls.
type Fact struct {
	Name              string
	First, Second     *string
	Different, Unique bool
}

// Comparison is the Comparison of data-model.md.
type Comparison struct {
	First, Second string // UUIDs
	Rows          []Row
	Summary       []Fact
	Cut           bool // a call has more than MaxMessages
}

// each is what is never the same in the summary of two calls.
var each = []string{"call_id", "first_at", "answered_at", "ended_at"}

// Compare aligns two calls. What every call has of its own is left out,
// unless all asks for it. Messages without captured text are compared by
// their method and status.
func Compare(first, second Side, all bool) *Comparison {
	out := &Comparison{First: first.UUID, Second: second.UUID}
	for _, v := range first.Summary {
		f := Fact{Name: v.Name, First: v.Text, Unique: slices.Contains(each, v.Name)}
		if i := slices.IndexFunc(second.Summary, func(x Value) bool { return x.Name == v.Name }); i >= 0 {
			f.Second = second.Summary[i].Text
		}
		f.Different = !same(f.First, f.Second)
		if all || !f.Unique {
			out.Summary = append(out.Summary, f)
		}
	}
	a, cutA := take(first.Messages)
	b, cutB := take(second.Messages)
	out.Cut = cutA || cutB
	keysA, keysB := keys(a), keys(b)
	pairs := align(len(a), len(b), MaxMessages, func(i, j int) int {
		switch {
		case keysA[i] != keysB[j]:
			return 0
		case label(&a[i].Message) == label(&b[j].Message):
			return 2*MaxMessages + 1 // of as many pairs, those with the same status
		}
		return 2 * MaxMessages
	})
	for _, p := range pairs {
		switch {
		case p.second < 0:
			out.Rows = append(out.Rows, Row{State: OnlyFirst, First: a[p.first]})
		case p.first < 0:
			out.Rows = append(out.Rows, Row{State: OnlySecond, Second: b[p.second]})
		default:
			r := Row{State: Equal, First: a[p.first], Second: b[p.second], Differences: differences(&a[p.first].Message, &b[p.second].Message)}
			if !all {
				r.Differences = slices.DeleteFunc(r.Differences, func(d Difference) bool { return d.Unique })
			}
			if len(r.Differences) > 0 {
				r.State = Different
			}
			out.Rows = append(out.Rows, r)
		}
	}
	return out
}

func same(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func take(messages iter.Seq[api.Message]) (out []*Message, cut bool) {
	if messages == nil {
		return nil, false
	}
	var began time.Time
	for m := range messages {
		if len(m.Observations) == 0 {
			continue
		}
		if len(out) == MaxMessages {
			return out, true
		}
		at := m.Observations[0].CorrectedAt
		if len(out) == 0 {
			began = at
		}
		out = append(out, &Message{m, at.Sub(began)})
	}
	return out, false
}

// label names a message: the method of a request, or the status of an answer
// and the method that it answers.
func label(m *api.Message) string {
	if m.Status != nil {
		return strconv.Itoa(*m.Status) + " (" + m.CSeqMethod + ")"
	}
	if m.Method != nil {
		return *m.Method
	}
	return m.CSeqMethod
}

// key is what the equivalent of a message has in common with it. One that
// was sent again is only the equivalent of another that was.
type key struct {
	request, forward, again bool
	method                  string
	class                   int
}

func keys(list []*Message) []key {
	var path places
	out := make([]key, len(list))
	for i, m := range list {
		o := &m.Observations[0]
		k := key{method: m.CSeqMethod, again: m.Retransmission}
		from := path.of(o.Src)
		k.forward = from <= path.of(o.Dst)
		if m.Status != nil {
			k.class = *m.Status / 100
		} else {
			k.request, k.method = true, label(&m.Message)
		}
		out[i] = k
	}
	return out
}

// places are the addresses of a call in the order in which they appear, which
// is that of the path of its first request.
type places []string

func (p *places) of(address *string) int {
	if address == nil {
		return -1
	}
	if i := slices.Index(*p, *address); i >= 0 {
		return i
	}
	// Another port of a host that is known, as TCP uses.
	if a, err := netip.ParseAddrPort(*address); err == nil {
		if i := slices.IndexFunc(*p, func(x string) bool { b, err := netip.ParseAddrPort(x); return err == nil && a.Addr() == b.Addr() }); i >= 0 && !a.Addr().IsLoopback() {
			return i
		}
	}
	*p = append(*p, *address)
	return len(*p) - 1
}

// pair are the positions of two equivalents. One of them can be -1.
type pair struct{ first, second int }

// maxLines bounds the work of one body. Longer ones, which hardly exist, are
// paired by their position.
const maxLines = 200

// align pairs two lists in their order, with the largest sum of weights. A
// weight of 0 is never a pair. Of equal sums it takes the earliest pairs.
// Lists with more than most are paired by their position.
func align(n, m, most int, weight func(i, j int) int) []pair {
	out := make([]pair, 0, max(n, m))
	if max(n, m) > most {
		for i := range max(n, m) {
			switch {
			case i >= n:
				out = append(out, pair{-1, i})
			case i >= m:
				out = append(out, pair{i, -1})
			case weight(i, i) > 0:
				out = append(out, pair{i, i})
			default:
				out = append(out, pair{i, -1}, pair{-1, i})
			}
		}
		return out
	}
	// best[i][j] is the largest sum from i and j on.
	w := m + 1
	best := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			x := max(best[(i+1)*w+j], best[i*w+j+1])
			if p := weight(i, j); p > 0 {
				x = max(x, int32(p)+best[(i+1)*w+j+1])
			}
			best[i*w+j] = x
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		p := weight(i, j)
		switch x := best[i*w+j]; {
		case p > 0 && x == int32(p)+best[(i+1)*w+j+1]:
			out = append(out, pair{i, j})
			i, j = i+1, j+1
		case x == best[(i+1)*w+j]:
			out = append(out, pair{i, -1})
			i++
		default:
			out = append(out, pair{-1, j})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, pair{i, -1})
	}
	for ; j < m; j++ {
		out = append(out, pair{-1, j})
	}
	return out
}

// differences compares two messages that are equivalent.
func differences(a, b *api.Message) []Difference {
	rawA, rawB := a.Observations[0].Text(), b.Observations[0].Text()
	if rawA == "" || rawB == "" {
		if x, y := label(a), label(b); x != y {
			return []Difference{{Part: InLine, First: &x, Second: &y}}
		}
		return nil
	}
	if rawA == rawB {
		return nil
	}
	x, y := read(rawA), read(rawB)
	var out []Difference
	if x.line != y.line {
		out = append(out, Difference{Part: InLine, First: &x.line, Second: &y.line})
	}
	names := slices.Clone(x.names)
	for _, n := range y.names {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	for _, n := range names {
		one := func(string) string { return "" } // every value of a header is of the same kind
		out = append(out, lines(InHeader, n, x.headers[n], y.headers[n], one, func(s string) string { return shared(n, s) })...)
	}
	if isSDP(x.body) && isSDP(y.body) {
		return append(out, lines(InSDP, "", x.body, y.body, kindSDP, sharedSDP)...)
	}
	part, own := InBody, func(s string) string { return s }
	if isSDP(x.body) || isSDP(y.body) {
		part = InSDP
	}
	return append(out, lines(part, "", x.body, y.body, func(string) string { return "" }, own)...)
}

// lines aligns the values of a header, or the lines of a body. shared leaves
// out of a value what is of each call. A line that only one side has is always
// a difference.
func lines(part Part, name string, a, b []string, kind, shared func(string) string) []Difference {
	if slices.Equal(a, b) {
		return nil
	}
	type line struct{ kind, shared string }
	prepare := func(list []string) []line {
		out := make([]line, len(list))
		for i, s := range list {
			out[i] = line{kind(s), shared(s)}
		}
		return out
	}
	x, y := prepare(a), prepare(b)
	var out []Difference
	for _, p := range align(len(a), len(b), maxLines, func(i, j int) int {
		switch {
		case x[i].kind != y[j].kind:
			return 0
		case x[i].shared == y[j].shared:
			return 3
		}
		return 1
	}) {
		d := Difference{Part: part, Name: name}
		if p.first >= 0 {
			d.First = &a[p.first]
		}
		if p.second >= 0 {
			d.Second = &b[p.second]
		}
		if d.First != nil && d.Second != nil {
			if *d.First == *d.Second {
				continue
			}
			d.Unique = x[p.first].shared == y[p.second].shared
		}
		out = append(out, d)
	}
	return out
}
