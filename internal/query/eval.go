// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Truth is a value of three-valued logic, as SQL has it: a comparison with
// an absent value is Unknown, and so is its negation (research R-02).
type Truth uint8

// Truth values, in the order that makes And the smallest and Or the largest.
const (
	False Truth = iota
	Unknown
	True
)

func truth(b bool) Truth {
	if b {
		return True
	}
	return False
}

// Party is one side of a call: the user part, and its digits when it is a
// number.
type Party struct{ User, Digits *string }

// NewParty makes a Party of a user part; empty is absent.
func NewParty(user string) Party {
	if user == "" {
		return Party{}
	}
	p := Party{User: &user}
	if d, ok := Digits(user); ok {
		p.Digits = &d
	}
	return p
}

// Values are the values of one call or transaction. What is nil or empty is
// absent.
type Values struct {
	Call        string // identifier in Aztarn
	From, To    Party
	CallID      *string
	Src, Dst    *netip.AddrPort
	Nodes       []string
	UserAgents  []string
	Codecs      []string
	Code        *int
	Method      *string
	Duration    *int64      // milliseconds
	Ended       *time.Time  // compared in microseconds, as it is stored
	SRD         *int64      // milliseconds
	Jitter      [2]*int64   // microseconds, per direction
	Loss        [2]*float64 // percent, per direction
	ReleasedBy  *string
	Q850Cause   *int
	Partial     *bool
	State       *string
	FirstNode   *string // under which the call is counted
	Media       *string
	MOS         *float64
	TrunkIn     *string // where the call comes from
	TrunkOut    *string // where it goes
	Destination *string // group
	Tenant      *string
	TenantOut   *string // of the outgoing trunk, when it is another one
	// Analyzed tells whether the rules were evaluated. Without it, nothing is
	// known of the findings, and "without findings" does not match.
	Analyzed bool
	Findings []string // rules
	Severity *int     // from 1, as a position in Severities

	// Scope is that of who asks, when it hides names of trunks and tenants:
	// the others are as if they did not exist (008 FR-020). nil for all.
	Scope *access.Scope
}

// Loss is the share of RTP packets lost of those expected, in percent.
func Loss(packets, lost uint64) *float64 {
	expected := float64(packets) + float64(lost)
	if expected == 0 {
		return nil
	}
	return new(100 * float64(lost) / expected)
}

// Match tells whether a call matches: only True does.
func (q *Query) Match(v *Values) bool { return q.Root == nil || q.Root.Eval(v) == True }

// MatchWithin is Match for somebody with a scope, whose names are the only
// ones that match. The scope itself is not tested.
func (q *Query) MatchWithin(v *Values, s *access.Scope) bool {
	if q.Root == nil {
		return true
	}
	if s.SeesAllNames() {
		return q.Match(v)
	}
	own := *v
	own.Scope = s
	return q.Match(&own)
}

// Eval evaluates the node on the values of a call.
func (n *Node) Eval(v *Values) Truth {
	switch n.Kind {
	case And:
		out := True
		for _, k := range n.Nodes {
			if out = min(out, k.Eval(v)); out == False {
				break
			}
		}
		return out
	case Or:
		out := False
		for _, k := range n.Nodes {
			if out = max(out, k.Eval(v)); out == True {
				break
			}
		}
		return out
	case Not:
		return True - n.Nodes[0].Eval(v)
	}
	return n.Cond.eval(v)
}

// found collects the values of one field: it is absent without any, and
// matches when one of them does.
type found struct{ any, match bool }

func (f *found) add(present, match bool) {
	f.any = f.any || present
	f.match = f.match || present && match
}

func (c *Condition) eval(v *Values) Truth {
	var f found
	c.collect(v, &f)
	switch {
	case c.Op == OpNone && !f.any && c.Field.Name == "tenant" && v.Scope != nil && !v.Scope.SeesAllNames():
		return Unknown // calls without a tenant are for who has no limit
	case c.Op == OpNone:
		if !f.any && !v.Analyzed && (c.Field.Name == "finding" || c.Field.Name == "severity") {
			return Unknown
		}
		return truth(!f.any)
	case !f.any:
		return Unknown
	}
	return truth(f.match)
}

func (c *Condition) collect(v *Values, f *found) {
	switch c.Field.Name {
	case "from":
		c.party(f, v.From)
	case "to":
		c.party(f, v.To)
	case "number":
		c.party(f, v.From)
		c.party(f, v.To)
	case "from.raw":
		c.text(f, v.From.User)
	case "to.raw":
		c.text(f, v.To.User)
	case "callid":
		c.text(f, v.CallID)
	case "src":
		c.address(f, v.Src)
	case "dst":
		c.address(f, v.Dst)
	case "ip":
		c.address(f, v.Src)
		c.address(f, v.Dst)
	case "port":
		for _, a := range [...]*netip.AddrPort{v.Src, v.Dst} {
			f.add(a != nil, a != nil && c.Int64(int64(a.Port())))
		}
	case "node":
		c.list(f, v.Nodes)
	case "node.first":
		c.text(f, v.FirstNode)
	case "code":
		f.add(v.Code != nil, v.Code != nil && c.Int64(int64(*v.Code)))
	case "method":
		c.text(f, v.Method)
	case "ua":
		c.list(f, v.UserAgents)
	case "codec":
		c.list(f, v.Codecs)
	case "duration":
		c.millis(f, v.Duration)
	case "ended":
		f.add(v.Ended != nil, v.Ended != nil && c.Int64(v.Ended.UnixMicro()))
	case "srd":
		c.millis(f, v.SRD)
	case "release":
		if c.Text != "" || c.Op == OpNone {
			c.text(f, v.ReleasedBy)
		}
		if c.Text == "" {
			f.add(v.Q850Cause != nil, v.Q850Cause != nil && int64(*v.Q850Cause) == c.Int[0])
		}
	case "loss":
		for _, l := range v.Loss {
			f.add(l != nil, l != nil && c.Float64(*l))
		}
	case "jitter":
		for _, j := range v.Jitter {
			f.add(j != nil, j != nil && c.Int64(*j))
		}
	case "partial":
		f.add(v.Partial != nil, v.Partial != nil && *v.Partial == (c.Text == "yes"))
	case "state":
		c.text(f, v.State)
	case "media":
		c.text(f, v.Media)
	case "trunk":
		c.trunk(f, v.TrunkIn, v.Scope)
		c.trunk(f, v.TrunkOut, v.Scope)
	case "trunk.in":
		c.trunk(f, v.TrunkIn, v.Scope)
	case "trunk.out":
		c.trunk(f, v.TrunkOut, v.Scope)
	case "tenant":
		for _, t := range [...]*string{v.Tenant, v.TenantOut} {
			f.add(t != nil, t != nil && (v.Scope == nil || v.Scope.SeesTenant(*t)) && c.matches(*t))
		}
	case "destination":
		c.text(f, v.Destination)
	case "mos":
		f.add(v.MOS != nil, v.MOS != nil && c.Float64(*v.MOS))
	case "finding":
		c.list(f, v.Findings)
	case "severity": // at least that one
		f.add(v.Severity != nil, v.Severity != nil && *v.Severity > slices.Index(Severities, c.Text))
	case "group":
		f.add(true, c.Legs != nil && c.Legs.Has(v.Call))
	}
}

func (c *Condition) party(f *found, p Party) {
	s := p.User
	if c.Digits {
		s = p.Digits
	}
	f.add(p.User != nil, s != nil && c.matches(*s))
}

func (c *Condition) text(f *found, s *string) { f.add(s != nil, s != nil && c.matches(*s)) }

func (c *Condition) trunk(f *found, s *string, who *access.Scope) {
	f.add(s != nil, s != nil && (who == nil || who.SeesTrunk(*s)) && c.matches(*s))
}

func (c *Condition) list(f *found, l []string) {
	f.add(len(l) > 0, slices.ContainsFunc(l, c.matches))
}

func (c *Condition) address(f *found, a *netip.AddrPort) {
	f.add(a != nil, a != nil && c.Block.Contains(a.Addr()))
}

func (c *Condition) millis(f *found, ms *int64) {
	if ms == nil {
		return
	}
	us := int64(math.MaxInt64)
	if *ms < math.MaxInt64/1000 {
		us = *ms * 1000
	}
	f.add(true, c.Int64(us))
}

// Int64 tests an integer, or a duration or time in microseconds.
func (c *Condition) Int64(n int64) bool { return compare(c.Op, n, c.Int[0], c.Int[1]) }

// Float64 tests a decimal.
func (c *Condition) Float64(n float64) bool { return compare(c.Op, n, c.Dec[0], c.Dec[1]) }

func compare[T int64 | float64](op Operator, n, a, b T) bool {
	switch op {
	case OpEqual:
		return n == a
	case OpGreater:
		return n > a
	case OpGreaterEqual:
		return n >= a
	case OpLess:
		return n < a
	case OpLessEqual:
		return n <= a
	case OpRange:
		return n >= a && n <= b
	}
	return false
}

// matches compares a text. It allocates nothing: live calls are tested for
// every subscriber.
func (c *Condition) matches(s string) bool {
	t := c.fold
	if c.Field.exact || c.Digits {
		switch c.Op {
		case OpEqual:
			return s == t
		case OpPrefix:
			return strings.HasPrefix(s, t)
		case OpSuffix:
			return strings.HasSuffix(s, t)
		}
		return strings.Contains(s, t)
	}
	if len(s) < len(t) {
		return false
	}
	switch c.Op {
	case OpEqual:
		return len(s) == len(t) && folds(s, t)
	case OpPrefix:
		return folds(s[:len(t)], t)
	case OpSuffix:
		return folds(s[len(s)-len(t):], t)
	}
	for i := range len(s) - len(t) + 1 {
		if folds(s[i:i+len(t)], t) {
			return true
		}
	}
	return false
}

// folds tells whether s is t, which is in lower case, but for the case of A
// to Z. Both have the same length.
func folds(s, t string) bool {
	for i := range len(t) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != t[i] {
			return false
		}
	}
	return true
}
