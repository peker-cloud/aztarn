// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import (
	"net/url"
	"slices"
	"strings"
)

// Address is where a link, a form or a picture leads. It is made from the
// paths of the page table, so a text can never become one.
type Address struct{ s string }

// String returns the address as it is written.
func (a Address) String() string { return a.s }

// Path returns the address without its parameters.
func (a Address) Path() string {
	path, _, _ := strings.Cut(a.s, "?")
	return path
}

// With returns the address with a parameter, instead of an earlier one of
// the same name.
func (a Address) With(name, value string) Address {
	rest, fragment, marked := strings.Cut(a.s, "#")
	path, query, _ := strings.Cut(rest, "?")
	q, _ := url.ParseQuery(query) // written here
	q.Set(name, value)
	s := path + "?" + q.Encode()
	if marked {
		s += "#" + fragment
	}
	return Address{s}
}

// And returns the address with one more value of a parameter that can have
// several.
func (a Address) And(name, value string) Address {
	rest, fragment, marked := strings.Cut(a.s, "#")
	sign := "?"
	if strings.Contains(rest, "?") {
		sign = "&"
	}
	s := rest + sign + url.QueryEscape(name) + "=" + url.QueryEscape(value)
	if marked {
		s += "#" + fragment
	}
	return Address{s}
}

// At returns the address of an element of the page.
func (a Address) At(id string) Address {
	s, _, _ := strings.Cut(a.s, "#")
	return Address{s + "#" + url.PathEscape(id)}
}

// External returns an address of another server, only with http or https;
// otherwise an empty one.
func External(raw string) Address {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return Address{}
	}
	return Address{u.String()}
}

// Href is where a link leads.
func Href(a Address) Attr { return Attr{name: "href", value: Data(a.s)} }

// FormAction is where a button sends its form, instead of its Action.
func FormAction(a Address) Attr { return Attr{name: "formaction", value: Data(a.s)} }

// Action is where a form is sent.
func Action(a Address) Attr { return Attr{name: "action", value: Data(a.s)} }

// Src is the file of a picture.
func Src(a Address) Attr { return Attr{name: "src", value: Data(a.s)} }

// Paths are the paths of the page table, with {name} for a part that
// varies.
type Paths struct {
	patterns []string
	parts    [][]string
}

// NewPaths returns the paths that addresses can have.
func NewPaths(patterns ...string) *Paths {
	p := &Paths{patterns: patterns}
	for _, x := range patterns {
		p.parts = append(p.parts, strings.Split(strings.TrimPrefix(x, "/"), "/"))
	}
	return p
}

func variable(part string) bool { return strings.HasPrefix(part, "{") }

// To returns the address of a path, with a value for each part that varies.
// It panics when there is no such page: the caller is wrong, not the value.
func (p *Paths) To(pattern string, values ...string) Address {
	i := slices.Index(p.patterns, pattern)
	if i < 0 {
		panic("html: no page has the path " + pattern)
	}
	a, ok := p.fill(i, values)
	if !ok {
		panic("html: not the values of " + pattern)
	}
	return a
}

func (p *Paths) fill(i int, values []string) (Address, bool) {
	var b strings.Builder
	for _, part := range p.parts[i] {
		if variable(part) {
			// A browser takes . and .. for directories, also encoded.
			if len(values) == 0 || values[0] == "" || values[0] == "." || values[0] == ".." {
				return Address{}, false
			}
			part, values = url.PathEscape(values[0]), values[1:]
		}
		b.WriteString("/" + part)
	}
	return Address{b.String()}, len(values) == 0
}

// Match finds the pattern of an escaped path and the values of its parts
// that vary. One of fixed parts is preferred.
func (p *Paths) Match(escaped string) (pattern string, values []string, ok bool) {
	i, values := p.match(escaped)
	if i < 0 {
		return "", nil, false
	}
	return p.patterns[i], values, true
}

func (p *Paths) match(escaped string) (found int, values []string) {
	found = -1
	rest, ok := strings.CutPrefix(escaped, "/")
	if !ok {
		return -1, nil
	}
	parts := strings.Split(rest, "/")
	for i, x := range parts {
		var err error
		if parts[i], err = url.PathUnescape(x); err != nil || x == "" && len(parts) > 1 {
			return -1, nil
		}
	}
	for i, pattern := range p.parts {
		if len(pattern) != len(parts) {
			continue
		}
		var got []string
		same := true
		for k, x := range pattern {
			if variable(x) && parts[k] != "" {
				got = append(got, parts[k])
			} else if x != parts[k] {
				same = false
				break
			}
		}
		if same && (found < 0 || len(got) < len(values)) {
			found, values = i, got
		}
	}
	return found, values
}

// Parse returns the address that a request brought, if it is one of these
// paths on this server.
func (p *Paths) Parse(raw string) (Address, bool) {
	raw, _, _ = strings.Cut(raw, "#")
	path, query, asked := strings.Cut(raw, "?")
	i, values := p.match(path)
	if i < 0 {
		return Address{}, false
	}
	a, ok := p.fill(i, values)
	if !ok {
		return Address{}, false
	}
	if asked {
		q, err := url.ParseQuery(query)
		if err != nil {
			return Address{}, false
		}
		if len(q) > 0 {
			a.s += "?" + q.Encode()
		}
	}
	return a, true
}
