// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// A form writes the lists of the definitions as text, a line for each
// element, so that the addresses of a carrier are pasted as they came:
//
//	198.51.100.0/24 port=5060,5080-5090 node=edge-a header=X-Tenant:acme*
//	callee prefix=0 length=8-12 remove=1 add=54
//	national: 54, 55

// lined is a list read from a text, with the line of each element.
type lined[T any] struct {
	field string
	list  []T
	at    []int
	wrong definitions.Errors
}

// readLines reads each line that has something with one. It returns the key
// of what is wrong with the line.
func readLines[T any](field, text string, one func(line string) (T, string, []any)) *lined[T] {
	out := &lined[T]{field: field}
	for i, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		x, key, args := one(line)
		if key != "" {
			out.wrong = append(out.wrong, definitions.Error{Path: out.line(i + 1), Key: key, Args: args})
		}
		out.list, out.at = append(out.list, x), append(out.at, i+1)
	}
	return out
}

func (l *lined[T]) line(n int) string { return fmt.Sprintf("%s:%d", l.field, n) }

// place says in which line of the form an error of the document is: what
// follows the name of the list in its path.
func (l *lined[T]) place(rest string) string {
	number, after, _ := strings.Cut(strings.TrimPrefix(rest, "["), "]")
	i, err := strconv.Atoi(number)
	if err != nil || i < 0 || i >= len(l.at) {
		return l.field + rest
	}
	return l.line(l.at[i]) + after
}

func list(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func readMatch(line string) (m definitions.Match, key string, args []any) {
	// A value of a header can have spaces, so it is the last part.
	if before, header, ok := strings.Cut(line, " header="); ok {
		line = before
		name, value, ok := strings.Cut(header, ":")
		h := &definitions.HeaderMatch{Name: strings.TrimSpace(name)}
		value = strings.TrimSpace(value)
		inside, quoted := strings.CutPrefix(value, `"`)
		begin, open := strings.CutSuffix(value, "*")
		switch {
		case !ok || value == "":
			return m, i18n.Key("ui.trunks.error.header"), nil
		case quoted && strings.HasSuffix(inside, `"`):
			h.Equals = strings.TrimSuffix(inside, `"`)
		case open:
			h.Prefix = begin
		default:
			h.Equals = value
		}
		m.Header = h
	}
	parts := strings.Fields(line)
	m.Network = parts[0]
	for _, p := range parts[1:] {
		name, value, _ := strings.Cut(p, "=")
		switch name {
		case "port", "ports":
			m.Ports = append(m.Ports, list(value)...)
		case "node", "nodes":
			m.Nodes = append(m.Nodes, list(value)...)
		default:
			return m, i18n.Key("ui.trunks.error.part"), []any{p}
		}
	}
	return m, "", nil
}

func writeMatch(m definitions.Match) string {
	s := m.Network
	if len(m.Ports) > 0 {
		s += " port=" + strings.Join(m.Ports, ",")
	}
	if len(m.Nodes) > 0 {
		s += " node=" + strings.Join(m.Nodes, ",")
	}
	if h := m.Header; h != nil {
		value := h.Prefix + "*"
		if h.Equals != "" {
			if value = h.Equals; strings.HasSuffix(value, "*") || strings.HasPrefix(value, `"`) || strings.TrimSpace(value) != value {
				value = `"` + value + `"`
			}
		}
		s += " header=" + h.Name + ":" + value
	}
	return s
}

func readNumberRule(line string) (r definitions.NumberRule, key string, args []any) {
	parts := strings.Fields(line)
	r.Side = parts[0]
	for _, p := range parts[1:] {
		name, value, _ := strings.Cut(p, "=")
		whole := func(s string) (n int) {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				key, args = i18n.Key("ui.trunks.error.part"), []any{p}
			}
			return n
		}
		switch name {
		case "prefix":
			r.Prefix = value
		case "length":
			low, high, both := strings.Cut(value, "-")
			if !both {
				high = low
			}
			if low != "" {
				r.MinLength = whole(low)
			}
			if high != "" {
				r.MaxLength = whole(high)
			}
		case "remove":
			r.Remove = whole(value)
		case "add":
			r.Add = value
		default:
			key, args = i18n.Key("ui.trunks.error.part"), []any{p}
		}
	}
	return r, key, args
}

func writeNumberRule(r definitions.NumberRule) string {
	s := r.Side
	if r.Prefix != "" {
		s += " prefix=" + r.Prefix
	}
	switch {
	case r.MinLength > 0 && r.MinLength == r.MaxLength:
		s += " length=" + strconv.Itoa(r.MinLength)
	case r.MinLength > 0 || r.MaxLength > 0:
		low, high := "", ""
		if r.MinLength > 0 {
			low = strconv.Itoa(r.MinLength)
		}
		if r.MaxLength > 0 {
			high = strconv.Itoa(r.MaxLength)
		}
		s += " length=" + low + "-" + high
	}
	if r.Remove > 0 {
		s += " remove=" + strconv.Itoa(r.Remove)
	}
	if r.Add != "" {
		s += " add=" + r.Add
	}
	return s
}

func readDestination(line string) (d definitions.Destination, key string, args []any) {
	name, prefixes, ok := strings.Cut(line, ":")
	if !ok {
		return d, i18n.Key("ui.trunks.error.destination"), nil
	}
	return definitions.Destination{Name: strings.TrimSpace(name), Prefixes: list(prefixes)}, "", nil
}

func writeDestination(d definitions.Destination) string {
	return d.Name + ": " + strings.Join(d.Prefixes, ", ")
}

func written[T any](l []T, one func(T) string) string {
	out := make([]string, len(l))
	for i, x := range l {
		out[i] = one(x)
	}
	return strings.Join(out, "\n")
}

// inForm says where in the form each error of a document is. Those of other
// parts of it stay as they are.
func inForm(list definitions.Errors, places map[string]func(rest string) string) definitions.Errors {
	out := slices.Clone(list)
	for i := range out {
		for prefix, place := range places {
			if rest, ok := strings.CutPrefix(out[i].Path, prefix); ok {
				out[i].Path = place(rest)
			}
		}
	}
	return out
}
