// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"bytes"
	"math/big"
	"net/netip"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// The reference says what a search must find. It is plain and slow, and it
// uses nothing of the evaluator or the compiler of the search language, so
// that a mistake of theirs shows (research R-22). It only shares the tree
// of the parsed query.

// Expected returns the calls of recs that a step must return, and whether
// there are more.
func Expected(recs []*writeq.CallRecord, q storage.SearchStep) (out []*writeq.CallRecord, more bool) {
	for _, r := range recs {
		start := r.FirstAt.UnixMicro()
		if start < q.From.UnixMicro() || start >= q.To.UnixMicro() || !visible(r, q) {
			continue
		}
		if q.Before != nil && !older(start, r.UUID, q.Before.Start.UnixMicro(), q.Before.UUID) {
			continue
		}
		if q.Query.Root == nil || holds(q.Query.Root, known(r, q.Scope), !q.Scope.SeesAllNames()) == yes {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b *writeq.CallRecord) int {
		if older(a.FirstAt.UnixMicro(), a.UUID, b.FirstAt.UnixMicro(), b.UUID) {
			return 1
		}
		return -1
	})
	if len(out) > q.Limit {
		return out[:q.Limit], true
	}
	return out, false
}

func visible(r *writeq.CallRecord, q storage.SearchStep) bool {
	if q.Scope.All() {
		return true
	}
	in := func(list []string, names ...*string) bool {
		return slices.ContainsFunc(names, func(n *string) bool { return n != nil && slices.Contains(list, *n) })
	}
	for _, l := range q.Scope.Limits() {
		byNode := slices.ContainsFunc(l.Nodes, func(n string) bool { return slices.Contains(r.Nodes, n) })
		if !byNode && !in(l.Tenants, r.Tenant, r.TenantOut) && !in(l.Trunks, r.Trunk, r.TrunkOut) {
			return false
		}
	}
	return len(q.Scope.Limits()) > 0
}

// known writes something that no query can say in place of the names that a
// scope does not see.
func known(r *writeq.CallRecord, s access.Scope) *writeq.CallRecord {
	if s.SeesAllNames() {
		return r
	}
	tenants, trunks := s.Names()
	out := *r
	for _, x := range []struct {
		name **string
		own  []string
	}{{&out.Trunk, trunks}, {&out.TrunkOut, trunks}, {&out.Tenant, tenants}, {&out.TenantOut, tenants}} {
		if *x.name != nil && !slices.Contains(x.own, **x.name) {
			*x.name = ptr("\x00")
		}
	}
	return &out
}

func older(start int64, id writeq.UUID, than int64, thanID writeq.UUID) bool {
	return start < than || start == than && bytes.Compare(id[:], thanID[:]) < 0
}

type answer string

const (
	yes    answer = "yes"
	no     answer = "no"
	absent answer = "absent"
)

func holds(n *query.Node, r *writeq.CallRecord, limited bool) answer {
	count := map[answer]int{}
	for _, k := range n.Nodes {
		count[holds(k, r, limited)]++
	}
	switch n.Kind {
	case query.And:
		switch {
		case count[no] > 0:
			return no
		case count[absent] > 0:
			return absent
		}
		return yes
	case query.Or:
		switch {
		case count[yes] > 0:
			return yes
		case count[absent] > 0:
			return absent
		}
		return no
	case query.Not:
		switch {
		case count[yes] > 0:
			return no
		case count[no] > 0:
			return yes
		}
		return absent
	}
	values, test := field(n.Cond, r)
	if n.Cond.Op == query.OpNone {
		switch {
		case len(values) > 0:
			return no
		case r.AnalysisRef == nil && strings.Contains(" finding severity ", " "+n.Cond.Field.Name+" "):
			return absent // nobody looked for findings
		case limited && n.Cond.Field.Name == "tenant":
			return absent // that it has none is not for who is limited
		}
		return yes
	}
	if len(values) == 0 {
		return absent
	}
	for _, v := range values {
		if test(v) {
			return yes
		}
	}
	return no
}

// field returns the known values of a field as text, and the test of the
// condition on one of them.
func field(c *query.Condition, r *writeq.CallRecord) (values []string, test func(string) bool) {
	text := func(l ...*string) {
		for _, s := range l {
			if s != nil {
				values = append(values, *s)
			}
		}
	}
	number := func(l ...*int64) {
		for _, n := range l {
			if n != nil {
				values = append(values, big.NewInt(*n).String())
			}
		}
	}
	addr := func(l ...*netip.AddrPort) {
		for _, a := range l {
			if a != nil {
				values = append(values, a.Addr().String())
			}
		}
	}
	wide := func(n *int) *int64 {
		if n == nil {
			return nil
		}
		return ptr(int64(*n))
	}
	// A number is compared by the digits that were stored, which are those of
	// after the rules of an administrator (006).
	party := func(user, digits *string) *string {
		if c.Digits && digits != nil {
			return digits
		}
		return user
	}
	switch c.Field.Name {
	case "from":
		text(party(r.Caller, r.CallerDigits))
	case "from.raw":
		text(r.Caller)
	case "to":
		text(party(r.Callee, r.CalleeDigits))
	case "to.raw":
		text(r.Callee)
	case "number":
		text(party(r.Caller, r.CallerDigits), party(r.Callee, r.CalleeDigits))
	case "callid":
		text(&r.CallID)
	case "src":
		addr(r.Src)
	case "dst":
		addr(r.Dst)
	case "ip":
		addr(r.Src, r.Dst)
	case "port":
		for _, a := range []*netip.AddrPort{r.Src, r.Dst} {
			if a != nil {
				number(ptr(int64(a.Port())))
			}
		}
	case "group":
		return []string{r.UUID.String()}, func(v string) bool { return slices.Contains(c.Legs.All(), v) }
	case "node":
		values = r.Nodes
	case "ua":
		values = r.UserAgents
	case "codec":
		values = r.Codecs
	case "node.first":
		text(r.CountNode)
	case "trunk":
		text(r.Trunk, r.TrunkOut)
	case "tenant":
		text(r.Tenant, r.TenantOut)
	case "trunk.in":
		text(r.Trunk)
	case "trunk.out":
		text(r.TrunkOut)
	case "destination":
		text(r.Destination)
	case "media":
		text(r.MediaClass)
	case "mos":
		if r.MOSx100 != nil {
			values = []string{big.NewRat(int64(*r.MOSx100), 100).String()}
		}
	case "finding":
		values = r.FindingRules
	case "severity":
		number(wide((*int)(r.FindingSeverity)))
	case "code":
		number(wide(r.FinalStatus))
	case "duration":
		number(r.DurationMS)
	case "ended":
		number(new(r.LastAt.UnixMicro()))
	case "srd":
		number(r.SetupMS)
	case "release":
		if c.Op == query.OpNone || c.Text != "" {
			text(r.ReleasedBy)
		}
		if c.Op == query.OpNone || c.Text == "" {
			number(wide(r.Q850Cause))
		}
	case "partial":
		values = []string{map[bool]string{true: "yes", false: "no"}[r.Partial]}
	case "jitter", "loss":
		for _, t := range []*writeq.RTPTotals{r.RTPFwd, r.RTPRev} {
			switch {
			case t == nil:
			case c.Field.Name == "jitter":
				number(t.JitterUS)
			case t.Packets+t.Lost > 0:
				// The share as a fraction, compared as one.
				values = append(values, new(big.Rat).SetFrac(new(big.Int).SetUint64(100*t.Lost), new(big.Int).SetUint64(t.Packets+t.Lost)).String())
			}
		}
	}
	return values, tester(c)
}

func tester(c *query.Condition) func(string) bool {
	switch c.Field.Type {
	case query.TypeAddress:
		return func(v string) bool {
			// Compared bit by bit.
			a, b := netip.MustParseAddr(v), c.Block.Addr()
			return a.BitLen() == b.BitLen() && bits(a)[:c.Block.Bits()] == bits(b)[:c.Block.Bits()]
		}
	case query.TypeInteger, query.TypeDuration, query.TypeDecimal, query.TypeTime:
		scale := big.NewRat(1, 1)
		if c.Field.Name == "duration" || c.Field.Name == "srd" {
			scale = big.NewRat(1000, 1) // the row has milliseconds
		}
		limit := func(i int) *big.Rat {
			if c.Field.Type == query.TypeDecimal {
				return new(big.Rat).SetFloat64(c.Dec[i])
			}
			return new(big.Rat).SetInt64(c.Int[i])
		}
		return func(v string) bool {
			x, _ := new(big.Rat).SetString(v)
			x.Mul(x, scale)
			low, high := x.Cmp(limit(0)), x.Cmp(limit(1))
			if c.Field.Type == query.TypeDecimal && near(x, limit(0)) {
				low = 0
			}
			if c.Field.Type == query.TypeDecimal && near(x, limit(1)) {
				high = 0
			}
			switch c.Op {
			case query.OpGreater:
				return low > 0
			case query.OpGreaterEqual:
				return low >= 0
			case query.OpLess:
				return low < 0
			case query.OpLessEqual:
				return low <= 0
			case query.OpRange:
				return low >= 0 && high <= 0
			}
			return low == 0
		}
	}
	if c.Field.Name == "release" && c.Text == "" {
		return func(v string) bool { return v == big.NewInt(c.Int[0]).String() }
	}
	if c.Field.Name == "severity" {
		return func(v string) bool {
			return v >= map[string]string{"info": "1", "notice": "2", "warning": "3", "critical": "4"}[c.Text]
		}
	}
	want, form := c.Text, func(v string) string { return v }
	switch {
	case c.Digits:
		form = func(v string) string {
			v = strings.TrimPrefix(v, "+")
			for _, sep := range []string{"-", ".", "(", ")", " "} {
				v = strings.ReplaceAll(v, sep, "")
			}
			if strings.Trim(v, "0123456789") != "" {
				return "" // not a number: it equals none
			}
			return v
		}
	case !slices.Contains([]string{"from.raw", "to.raw", "callid"}, c.Field.Name):
		form = func(v string) string {
			return strings.Map(func(r rune) rune {
				if r >= 'A' && r <= 'Z' {
					return r + 32
				}
				return r
			}, v)
		}
		want = form(want)
	}
	return func(v string) bool {
		v = form(v)
		i, last := strings.Index(v, want), strings.LastIndex(v, want)
		switch c.Op {
		case query.OpPrefix:
			return i == 0
		case query.OpSuffix:
			return last >= 0 && last == len(v)-len(want)
		case query.OpContains:
			return i >= 0
		}
		return v == want
	}
}

func bits(a netip.Addr) string {
	var b strings.Builder
	for _, x := range a.AsSlice() {
		for i := 7; i >= 0; i-- {
			b.WriteByte('0' + x>>i&1)
		}
	}
	return b.String()
}

// near tells whether two shares are the same number once written as a
// decimal with the precision of the databases.
func near(a, b *big.Rat) bool {
	x, _ := a.Float64()
	y, _ := b.Float64()
	return x == y
}
