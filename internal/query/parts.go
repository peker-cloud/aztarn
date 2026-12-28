// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

//aztarn:parser

import (
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Part is a piece of the text of a query: a condition, a parenthesis, the
// minus sign before what is negated, or OR. Position and Length count bytes.
type Part struct {
	Position, Length int
	Field            *Field // of a condition; nil for the others, and for a word that is not one
}

// Parts divides a text, also one with mistakes. Between two parts there are
// only spaces. The search screen does the same in its script; both are
// tested with testdata/parts.json.
func Parts(s string) (out []Part) {
	for i := 0; i < len(s); {
		if space(s[i]) {
			i++
			continue
		}
		p := Part{Position: i}
		if s[i] == '(' || s[i] == ')' || s[i] == '-' {
			i++
		} else {
			i = wordEnd(s, i)
			if name, _, ok := strings.Cut(s[p.Position:i], ":"); ok {
				p.Field = Lookup(name)
			}
		}
		p.Length = i - p.Position
		out = append(out, p)
	}
	return out
}

// wordEnd returns where the word that begins at i ends. Quotes keep spaces
// and parentheses inside it.
func wordEnd(s string, i int) int {
	for quoted := false; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\' && i+1 < len(s):
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && ends(c):
			return i
		}
	}
	return i
}

// maxDialed is the most digits that are taken for one number when there are
// separators between them; more are probably two numbers.
const maxDialed = 18

// Plain writes a text without the search language as a query, when it can
// only mean one thing: a number, or a Call-ID. It returns any other text as
// it is.
func Plain(s string) string {
	t := strings.TrimSpace(s)
	switch {
	case dialed(t):
		d, _ := Digits(t)
		return "number:" + d
	case strings.IndexByte(t, '@') > 0 && len(t) > 2 && !strings.ContainsFunc(t, func(r rune) bool { return r == '"' || r < 0x80 && ends(byte(r)) }) && !uri(t):
		if name, _, ok := strings.Cut(t, ":"); ok && Lookup(name) != nil || t[0] == '-' {
			return s
		}
		return "callid:" + quote(t)
	}
	return s
}

// CallID is the query of the stored calls with exactly this Call-ID.
func CallID(id string) (*Query, error) { return Parse("callid:"+quote(id), Calls) }

// dialed tells whether s is one number, with or without separators.
func dialed(s string) bool {
	d, ok := Digits(s)
	_, err := netip.ParseAddr(s)
	return ok && err != nil && s[0] != '-' && (d == s || len(d) <= maxDialed)
}

func uri(s string) bool {
	name, _, ok := strings.Cut(lower(s), ":")
	return ok && (name == "sip" || name == "sips" || name == "tel")
}

// Meant returns queries that a text with a mistake could mean: the same
// text with another name for an unknown field, or with a field for a value
// that has none.
func Meant(s string, p Place) (out []string) {
	_, err := Parse(s, p)
	e, ok := errors.AsType[*Error](err)
	if !ok {
		return nil
	}
	word := s[e.Position:]
	if e.Length > 0 {
		word = s[e.Position:wordEnd(s, e.Position)]
	}
	names, value, end := []string(nil), "", e.Position+len(word)
	switch {
	case e.Code == errcode.QueryUnknownField && !uri(word) && !network(word):
		if len(e.Accepted) > 3 { // none is like it
			return nil
		}
		for _, name := range e.Accepted {
			other := s[:e.Position] + name + s[e.Position+e.Length:]
			_, err := Parse(other, p)
			if x, ok := errors.AsType[*Error](err); ok && x.Position < e.Position+len(name)+len(word)-e.Length {
				continue // the field does not take that value
			}
			if Lookup(name).Measured {
				out = append(out, other)
			}
		}
		return out
	case e.Code != errcode.QueryUnknownField && !withoutField(e):
		return nil
	case uri(word):
		names, value = []string{"number", "from", "to"}, UserPart(word)
	case network(word):
		names, value = []string{"ip", "src", "dst"}, word
		if a, err := netip.ParseAddrPort(word); err == nil {
			value = a.Addr().String()
		}
	case dialed(strings.Trim(word, "*")):
		names, value = []string{"number", "from", "to"}, word
	case strings.Contains(word, "@"):
		names, value = []string{"callid"}, word
	default:
		names, value = []string{"number", "node", "ua", "codec", "callid"}, word
		if !strings.ContainsAny(s, `:"()`) && e.Position == len(s)-len(strings.TrimLeft(s, " \t\r\n")) {
			value = strings.TrimSpace(s) // several words, such as a name
			end = e.Position + len(value)
		}
	}
	for _, name := range names {
		if f := Lookup(name); f.In(p) {
			if x := Compose(name, OpEqual, value); x != "" {
				out = append(out, s[:e.Position]+x+s[end:])
			}
		}
	}
	return out
}

// Inside returns the deep search that a text for the search of calls could
// mean: the same query, when it has header: conditions, and what has no field
// as a text to find inside the messages.
func Inside(s string) (q, text string, ok bool) {
	if _, err := Parse(s, Calls); err == nil {
		return "", "", false
	}
	q = strings.TrimSpace(s)
	var words []string
	for {
		_, err := Parse(q, DeepSearch)
		if err == nil {
			break
		}
		e, is := errors.AsType[*Error](err)
		if !is || !withoutField(e) || wordEnd(q, e.Position) == e.Position {
			if len(words) == 0 {
				return "", "", false
			}
			return "", strings.TrimSpace(s), true // without the words the rest says nothing
		}
		end := wordEnd(q, e.Position)
		words = append(words, q[e.Position:end])
		q = strings.TrimSpace(strings.TrimSpace(q[:e.Position]) + " " + strings.TrimSpace(q[end:]))
	}
	text = strings.Join(words, " ")
	if len(words) == 1 && len(text) > 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = text[1 : len(text)-1]
	}
	return q, text, true
}

func withoutField(e *Error) bool {
	if len(e.args) != 2 {
		return false
	}
	why, ok := e.args[1].(text)
	return ok && why.key == i18n.Key("query.error.no_field")
}

// network tells whether s is an address, with or without a port, or a block.
func network(s string) bool {
	_, err := netip.ParseAddr(s)
	if err != nil {
		_, err = netip.ParsePrefix(s)
	}
	if err != nil {
		_, err = netip.ParseAddrPort(s)
	}
	return err == nil
}

// Compose writes a condition from its parts, for who does not know the
// language. A value that the field does not accept gives a query with a
// mistake, which the search explains. It is empty without a field or value.
func Compose(field string, op Operator, value string) string {
	f, value := Lookup(field), strings.TrimSpace(value)
	if f == nil || value == "" && op != OpNone {
		return ""
	}
	if f.Type == TypeNumber {
		if d, ok := Digits(value); ok {
			value = d
		}
	}
	wildcards := slices.Contains(f.Operators, OpPrefix)
	switch out := f.Name + ":"; op {
	case OpNone:
		return out + "none"
	case OpPrefix:
		return out + value + "*"
	case OpSuffix:
		return out + "*" + value
	case OpGreater:
		return out + ">" + value
	case OpGreaterEqual:
		return out + ">=" + value
	case OpLess:
		return out + "<" + value
	case OpLessEqual:
		return out + "<=" + value
	default:
		bare := value
		if wildcards {
			bare = strings.Trim(value, "*")
		}
		switch {
		case !wildcards && !strings.ContainsFunc(value, func(r rune) bool { return r < 0x80 && ends(byte(r)) || r == '"' }):
			return out + value // such as 400..499
		case op == OpContains && slices.Contains(f.Operators, OpEqual):
			return out + "*" + value + "*"
		case bare != "" && bare == quote(bare):
			return out + value
		}
		return out + quote(value)
	}
}
