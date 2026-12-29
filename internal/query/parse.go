// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

//aztarn:parser

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Bounds of a query (FR-017).
const (
	MaxText       = 2000 // bytes
	MaxLevels     = 10   // of parentheses
	MaxConditions = 50
	// MaxDigits is the longest number that is stored as digits.
	MaxDigits = 64

	maxInteger = 1_000_000_000
	maxMicros  = 1_000_000_000_000_000 // 31 years
)

// Kind is the kind of a node.
type Kind uint8

// Node kinds.
const (
	And Kind = iota
	Or
	Not
	Test
)

// Node is a part of a query. And and Or have at least two nodes and never
// one of their own kind; Not has one.
type Node struct {
	Kind  Kind
	Nodes []*Node
	Cond  *Condition // of Test
}

// Condition compares one field. Which value is set follows from the type of
// the field and the operator.
type Condition struct {
	Field  *Field
	Op     Operator
	Text   string       // text, enum, digits of a number, content of a header
	Digits bool         // a number that is compared by its digits
	Header string       // the name of the header
	Int    [2]int64     // integer; duration in microseconds; [1] ends a range
	Dec    [2]float64   // decimal
	Block  netip.Prefix // address; a single one has all its bits
	Legs   *Legs        // of `group`, once it was resolved; without them nothing matches

	Position, Length int // in the text of the query

	fold string // Text as it is compared
}

// Compared is the text to compare with: in lower case unless the field
// distinguishes it.
func (c *Condition) Compared() string { return c.fold }

// CaseSensitive tells whether the letter case of the field counts.
func (c *Condition) CaseSensitive() bool { return c.Field.exact }

// Query is a parsed query for one place.
type Query struct {
	Text  string
	Place Place
	Root  *Node // nil matches everything
}

// Parse reads a query that will run in p. A mistake is an *Error.
func Parse(s string, p Place) (*Query, error) {
	q, err := parse(s, p)
	if err != nil {
		return nil, err
	}
	return q, nil
}

func parse(s string, p Place) (*Query, *Error) {
	if len(s) > MaxText {
		return nil, limit(MaxText, len(s)-MaxText, say(i18n.Key("query.limit.text"), MaxText))
	}
	for i, r := range s {
		if r == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				return nil, invalid(i, 1, say(i18n.Key("query.error.utf8")))
			}
		}
		if (r < ' ' || r == 0x7f) && !space(byte(r)) {
			return nil, invalid(i, 1, say(i18n.Key("query.error.control")))
		}
	}
	x := &parser{s: s, place: p}
	x.skip()
	q := &Query{Text: s, Place: p}
	if x.i == len(s) {
		return q, nil
	}
	n, err := x.or(0)
	if err != nil {
		return nil, err
	}
	if x.i < len(s) { // only a parenthesis ends the outer group early
		return nil, invalid(x.i, 1, say(i18n.Key("query.error.close")))
	}
	q.Root = n
	if err := checkHeaders(n, true); err != nil {
		return nil, err
	}
	return q, nil
}

func limit(pos, length int, which text) *Error {
	return &Error{Code: errcode.QueryLimit, Position: pos, Length: length, args: []any{which}}
}

// checkHeaders refuses header conditions that are not required.
func checkHeaders(n *Node, required bool) *Error {
	if n.Kind == Test {
		if n.Cond.Field.Name == "header" && !required {
			return invalid(n.Cond.Position, n.Cond.Length, say(i18n.Key("query.error.header_place")))
		}
		return nil
	}
	for _, k := range n.Nodes {
		if err := checkHeaders(k, required && n.Kind == And); err != nil {
			return err
		}
	}
	return nil
}

type parser struct {
	s     string
	i     int
	place Place
	conds int
}

func space(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// ends tells whether c ends a word.
func ends(c byte) bool { return space(c) || c == '(' || c == ')' }

func (x *parser) skip() {
	for x.i < len(x.s) && space(x.s[x.i]) {
		x.i++
	}
}

// word returns the length of the text from i to the end of its word.
func (x *parser) word(i int) int {
	n := i
	for n < len(x.s) && !ends(x.s[n]) {
		n++
	}
	return n - i
}

func (x *parser) atOr() bool { return x.word(x.i) == 2 && x.s[x.i:x.i+2] == "OR" }

// or reads a group up to its end; level counts the open parentheses.
func (x *parser) or(level int) (*Node, *Error) {
	var out []*Node
	for {
		n, err := x.and(level)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
		if !x.atOr() {
			return join(Or, out), nil
		}
		x.i += 2
		x.skip()
	}
}

func (x *parser) and(level int) (*Node, *Error) {
	var out []*Node
	for x.i < len(x.s) && x.s[x.i] != ')' && !x.atOr() {
		n, err := x.unary(level)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
		x.skip()
	}
	if len(out) == 0 {
		return nil, invalid(x.i, min(1, len(x.s)-x.i), say(i18n.Key("query.error.expected")))
	}
	return join(And, out), nil
}

// join makes one node of several: the only one, or a group without groups
// of the same kind inside.
func join(k Kind, nodes []*Node) *Node {
	if len(nodes) == 1 {
		return nodes[0]
	}
	g := &Node{Kind: k}
	for _, n := range nodes {
		if n.Kind == k {
			g.Nodes = append(g.Nodes, n.Nodes...)
		} else {
			g.Nodes = append(g.Nodes, n)
		}
	}
	return g
}

func (x *parser) unary(level int) (*Node, *Error) {
	if x.s[x.i] == '-' {
		x.i++
		if x.i == len(x.s) || x.s[x.i] != '(' && ends(x.s[x.i]) || x.s[x.i] == '-' {
			return nil, invalid(x.i-1, 1, say(i18n.Key("query.error.negation")))
		}
		n, err := x.unary(level)
		if err != nil {
			return nil, err
		}
		return &Node{Kind: Not, Nodes: []*Node{n}}, nil
	}
	if x.s[x.i] != '(' {
		return x.condition()
	}
	open := x.i
	if level == MaxLevels {
		return nil, limit(open, 1, say(i18n.Key("query.limit.levels"), MaxLevels))
	}
	x.i++
	x.skip()
	n, err := x.or(level + 1)
	if err != nil {
		return nil, err
	}
	if x.i == len(x.s) {
		return nil, invalid(open, 1, say(i18n.Key("query.error.open")))
	}
	x.i++ // the closing parenthesis
	return n, nil
}

func (x *parser) condition() (*Node, *Error) {
	start := x.i
	word := x.s[start : start+x.word(start)]
	name, _, ok := strings.Cut(word, ":")
	if !ok || name == "" || strings.Contains(name, `"`) {
		return nil, invalid(start, len(word), say(i18n.Key("query.error.no_field")), "number:", "callid:")
	}
	f := Lookup(name)
	if f == nil {
		return nil, &Error{
			Code: errcode.QueryUnknownField, Position: start, Length: len(name), Accepted: nearest(name, x.place),
			args: []any{name, start},
		}
	}
	if !f.In(x.place) {
		where := make([]string, len(f.Where))
		for i, p := range f.Where {
			where[i] = string(p)
		}
		return nil, &Error{
			Code: errcode.QueryFieldNotHere, Position: start, Length: len(name), Accepted: where,
			args: []any{f.Name, start, strings.Join(where, ", ")},
		}
	}
	if x.conds++; x.conds > MaxConditions {
		return nil, limit(start, len(word), say(i18n.Key("query.limit.conditions"), MaxConditions))
	}
	x.i = start + len(name) + 1
	c := &Condition{Field: f}
	if err := x.value(c); err != nil {
		return nil, err
	}
	c.Position, c.Length = start, x.i-start
	if f.name {
		c.Text = lower(c.Text)
	}
	c.fold = c.Text
	if !f.exact {
		c.fold = lower(c.Text)
	}
	return &Node{Kind: Test, Cond: c}, nil
}

// token is a value as it was written.
type token struct {
	text     string
	quoted   bool
	pos, len int
}

func (t token) bad(why text, accepted ...string) *Error {
	return invalid(t.pos, t.len, why, accepted...)
}

// read reads one value. With ranged, two points end it.
func (x *parser) read(ranged bool) (token, *Error) {
	start := x.i
	if start == len(x.s) || ends(x.s[start]) {
		return token{}, invalid(start, 0, say(i18n.Key("query.error.no_value")))
	}
	if x.s[start] != '"' {
		w := x.s[start : start+x.word(start)]
		if ranged {
			if i := strings.Index(w, ".."); i >= 0 {
				w = w[:i]
			}
		}
		if i := strings.IndexByte(w, '"'); i >= 0 {
			return token{}, invalid(start+i, 1, say(i18n.Key("query.error.quote_inside")))
		}
		x.i += len(w)
		return token{text: w, pos: start, len: len(w)}, nil
	}
	var b strings.Builder
	for i := start + 1; i < len(x.s); i++ {
		switch c := x.s[i]; c {
		case '\\':
			if i++; i == len(x.s) || x.s[i] != '"' && x.s[i] != '\\' {
				return token{}, invalid(i-1, 1, say(i18n.Key("query.error.escape")), `\"`, `\\`)
			}
			b.WriteByte(x.s[i])
		case '"':
			x.i = i + 1
			if x.i < len(x.s) && !ends(x.s[x.i]) && (!ranged || !strings.HasPrefix(x.s[x.i:], "..")) {
				return token{}, invalid(x.i, 1, say(i18n.Key("query.error.after_quote")))
			}
			return token{text: b.String(), quoted: true, pos: start, len: x.i - start}, nil
		default:
			b.WriteByte(c)
		}
	}
	return token{}, invalid(start, len(x.s)-start, say(i18n.Key("query.error.unclosed")))
}

var comparisons = []struct {
	sign string
	op   Operator
}{{">=", OpGreaterEqual}, {"<=", OpLessEqual}, {">", OpGreater}, {"<", OpLess}}

func (x *parser) value(c *Condition) *Error {
	f, start := c.Field, x.i
	ranged := f.Type == TypeInteger || f.Type == TypeDecimal || f.Type == TypeDuration || f.Type == TypeTime
	c.Op = OpEqual
	for _, s := range comparisons {
		if strings.HasPrefix(x.s[x.i:], s.sign) {
			if !ranged {
				return invalid(x.i, len(s.sign), say(i18n.Key("query.error.comparison"), f.Name), operators(f)...)
			}
			c.Op = s.op
			x.i += len(s.sign)
			break
		}
	}
	t, err := x.read(ranged)
	if err != nil {
		return err
	}
	if !t.quoted && lower(t.text) == "none" && c.Op == OpEqual {
		if f.Name == "group" {
			return t.bad(say(i18n.Key("query.error.group_none")))
		}
		if !slices.Contains(f.Operators, OpNone) {
			return t.bad(say(i18n.Key("query.error.never_none"), f.Name), operators(f)...)
		}
		if ranged && strings.HasPrefix(x.s[x.i:], "..") {
			return t.bad(say(i18n.Key("query.error.value"), f.Name))
		}
		c.Op = OpNone
		return nil
	}
	if ranged {
		return x.measure(c, t, start)
	}
	switch f.Type {
	case TypeAddress:
		return address(c, t)
	case TypeEnum:
		return enum(c, t)
	}
	switch f.Name {
	case "header":
		return header(c, t)
	case "group":
		return group(c, t)
	}
	return match(c, t)
}

func operators(f *Field) []string {
	out := make([]string, len(f.Operators))
	for i, o := range f.Operators {
		out[i] = string(o)
	}
	return out
}

// measure reads integers, decimals, durations and times.
func (x *parser) measure(c *Condition, t token, start int) *Error {
	if err := number(c, 0, t); err != nil {
		return err
	}
	if !strings.HasPrefix(x.s[x.i:], "..") {
		return nil
	}
	if c.Op != OpEqual {
		return invalid(start, x.i+2-start, say(i18n.Key("query.error.compared_range")))
	}
	x.i += 2
	t, err := x.read(false)
	if err != nil {
		return err
	}
	if err := number(c, 1, t); err != nil {
		return err
	}
	if c.Int[0] > c.Int[1] || c.Dec[0] > c.Dec[1] {
		return invalid(start, x.i-start, say(i18n.Key("query.error.reversed")))
	}
	c.Op = OpRange
	return nil
}

func number(c *Condition, i int, t token) *Error {
	bad := t.bad(say(i18n.Key("query.error.value"), c.Field.Name), example(c.Field.Type)...)
	switch c.Field.Type {
	case TypeInteger:
		n, ok := integer(t.text)
		if !ok || n > maxInteger {
			return bad
		}
		c.Int[i] = n
	case TypeDecimal:
		whole, frac, point := strings.Cut(t.text, ".")
		if len(t.text) > 15 || !digitsOnly(whole) || point && !digitsOnly(frac) {
			return bad
		}
		c.Dec[i], _ = strconv.ParseFloat(t.text, 64)
	case TypeTime:
		at, err := moment(t.text, time.UTC)
		if err != nil {
			return bad
		}
		c.Int[i] = at.UnixMicro()
	default:
		n, ok := duration(t.text)
		if !ok {
			return bad
		}
		c.Int[i] = n
	}
	return nil
}

func example(t Type) []string {
	switch t {
	case TypeInteger:
		return []string{"486", ">=500", "400..499"}
	case TypeDecimal:
		return []string{"1.5", ">1.5", "1..2.5"}
	case TypeTime:
		return []string{">=2026-01-05T10:00:00Z", "2026-01-05T10:00..2026-01-05T11:00"}
	}
	return []string{"3s", "250ms", "5m", "1h", ">3s"}
}

func digitsOnly(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func integer(s string) (int64, bool) {
	if !digitsOnly(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// duration reads a time in microseconds. Without a unit it is in seconds.
func duration(s string) (int64, bool) {
	unit, digits := int64(1_000_000), s
	for _, u := range []struct {
		name   string
		micros int64
	}{{"ms", 1000}, {"s", 1_000_000}, {"m", 60_000_000}, {"h", 3_600_000_000}} {
		if d, ok := strings.CutSuffix(s, u.name); ok {
			unit, digits = u.micros, d
			break
		}
	}
	whole, frac, point := strings.Cut(digits, ".")
	n, ok := integer(whole)
	if !ok || n > maxMicros/unit || point && (!digitsOnly(frac) || len(frac) > 6) {
		return 0, false
	}
	n *= unit
	if point {
		f, _ := integer(frac)
		scale := int64(1)
		for range frac {
			scale *= 10
		}
		if f*unit%scale != 0 {
			return 0, false // finer than a microsecond
		}
		n += f * unit / scale
	}
	return n, n <= maxMicros
}

func address(c *Condition, t token) *Error {
	bad := t.bad(say(i18n.Key("query.error.value"), c.Field.Name), "192.0.2.10", "192.0.2.0/24", "2001:db8::/32")
	if a, err := netip.ParseAddr(t.text); err == nil {
		if a.Zone() != "" {
			return bad
		}
		c.Block = netip.PrefixFrom(a, a.BitLen())
		return nil
	}
	p, err := netip.ParsePrefix(t.text)
	if err != nil {
		return bad
	}
	c.Block = p.Masked()
	if !p.IsSingleIP() {
		c.Op = OpBlock
	}
	return nil
}

func enum(c *Condition, t token) *Error {
	for _, v := range c.Field.Values {
		if lower(v) == lower(t.text) {
			c.Text = v
			return nil
		}
	}
	accepted := c.Field.Values
	if c.Field.Name == "release" {
		if n, ok := integer(t.text); ok && n <= 127 {
			c.Int[0] = n
			return nil
		}
		accepted = append(slices.Clone(accepted), "16")
	}
	return t.bad(say(i18n.Key("query.error.value"), c.Field.Name), accepted...)
}

func header(c *Condition, t token) *Error {
	name, content, ok := strings.Cut(t.text, "=")
	if !HeaderName(name) || ok && content == "" {
		return t.bad(say(i18n.Key("query.error.header")), "header:X-Campaign", `header:"X-Campaign=7731"`)
	}
	c.Header, c.Op = name, OpExists
	if ok {
		c.Text, c.Op = content, OpContains
	}
	return nil
}

// HeaderName tells whether s can be the name of a header: a token of RFC
// 3261.
func HeaderName(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && strings.IndexByte("-.!%*_+`'~", c) < 0 {
			return false
		}
	}
	return s != ""
}

// match reads numbers and texts with their wildcards.
func match(c *Condition, t token) *Error {
	f, s := c.Field, t.text
	if s == "" {
		return t.bad(say(i18n.Key("query.error.empty"), f.Name))
	}
	if !t.quoted {
		if f.Type == TypeNumber && strings.Contains(s, "..") {
			return t.bad(say(i18n.Key("query.error.comparison"), f.Name), operators(f)...)
		}
		var before, after bool
		s, before = strings.CutPrefix(s, "*")
		s, after = strings.CutSuffix(s, "*")
		if s == "" {
			return t.bad(say(i18n.Key("query.error.only_wildcard"), f.Name, f.Name))
		}
		if strings.Contains(s, "*") {
			return t.bad(say(i18n.Key("query.error.wildcard")))
		}
		switch {
		case before && after:
			c.Op = OpContains
		case before:
			c.Op = OpSuffix
		case after:
			c.Op = OpPrefix
		}
	}
	if c.Op == OpEqual && !slices.Contains(f.Operators, OpEqual) {
		c.Op = OpContains
	}
	c.Text = s
	if f.Type == TypeNumber {
		if d, ok := Digits(s); ok {
			c.Text, c.Digits = d, true
		}
	}
	return nil
}

// Digits returns the digits of a user part: visual separators (RFC 3966)
// and one leading + are removed. It is false for what is not a number. The
// digits of a stored call are made by the same rule.
func Digits(user string) (string, bool) {
	b := make([]byte, 0, len(user))
	for i := range len(user) {
		switch c := user[i]; {
		case c >= '0' && c <= '9':
			b = append(b, c)
		case c == '+' && i == 0, c == '-', c == '.', c == '(', c == ')', c == ' ':
		default:
			return "", false
		}
	}
	if len(b) == 0 || len(b) > MaxDigits {
		return "", false
	}
	return string(b), true
}

// lower changes A to Z to lower case, and nothing else.
func lower(s string) string {
	for i := range len(s) {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if b[i] >= 'A' && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// UserPart returns the user of a SIP or tel address: "5550001" for
// "sip:5550001@example.org".
func UserPart(uri string) string {
	for _, p := range [...]string{"sips:", "sip:", "tel:"} {
		if s, ok := strings.CutPrefix(uri, p); ok {
			uri = s
			break
		}
	}
	if i := strings.IndexAny(uri, "@;>"); i >= 0 {
		return uri[:i]
	}
	return uri
}
