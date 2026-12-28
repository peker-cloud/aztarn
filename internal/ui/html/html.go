// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// The text of a page can be anything that somebody sent in a SIP message.
//
//aztarn:parser

// Part is an attribute or a child of an element.
type Part interface{ part() }

// Node is what a page is made of.
type Node interface {
	Part
	append(b []byte, l i18n.Localizer) []byte
}

// Append writes a node in a language.
func Append(b []byte, l i18n.Localizer, n Node) []byte {
	if n == nil {
		return b
	}
	return n.append(b, l)
}

// Text is a message of the catalogs, or data that is the same in every
// language.
type Text struct {
	key, data string
	args      []any
}

// T is a message of the catalogs. An argument that is a Text is translated
// too.
func T(key string, args ...any) Text { return Text{key: key, args: args} }

// Data is a text that comes from outside the program, or was formatted.
func Data(s string) Text { return Text{data: s} }

func (Text) part() {}

// In returns the text in a language.
func (t Text) In(l i18n.Localizer) string {
	if t.key == "" {
		return t.data
	}
	args := t.args
	for i, a := range args {
		if x, ok := a.(Text); ok {
			if &args[0] == &t.args[0] {
				args = slices.Clone(args)
			}
			args[i] = x.In(l)
		}
	}
	return l.T(t.key, args...)
}

func (t Text) append(b []byte, l i18n.Localizer) []byte { return escape(b, t.In(l)) }

// escape writes a text so that it is only text, inside an element or an
// attribute between double quotes.
func escape(b []byte, s string) []byte {
	from := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			var as string
			switch c {
			case '&':
				as = "&amp;"
			case '<':
				as = "&lt;"
			case '>':
				as = "&gt;"
			case '"':
				as = "&#34;"
			case '\'':
				as = "&#39;"
			case '\n', '\t':
			case 0x7f:
				as = "␡"
			default:
				if c < 0x20 {
					as = string(rune('␀' + rune(c)))
				}
			}
			if as != "" {
				b = append(append(b, s[from:i]...), as...)
				from = i + 1
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			b = fmt.Appendf(append(b, s[from:i]...), `\x%02x`, c)
			from = i + n
		case hidden(r):
			b = fmt.Appendf(append(b, s[from:i]...), `\u{%X}`, r)
			from = i + n
		}
		i += n
	}
	return append(b, s[from:]...)
}

// hidden tells whether a character changes a text without being seen, such
// as one that turns its direction. The two joiners are part of how some
// languages are written.
func hidden(r rune) bool {
	return r != '\u200c' && r != '\u200d' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// visible is a text as it is read on a page.
func visible(s string) string {
	b := string(escape(nil, s))
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&#34;", `"`, "&#39;", "'", "&amp;", "&").Replace(b)
}

// Attr is an attribute.
type Attr struct {
	name  string
	value Text
	alone bool // without a value
}

func (Attr) part() {}

type element struct {
	name     string
	attrs    []Attr
	children []Node
}

func (*element) part() {}

var void = []string{"br", "col", "hr", "img", "input"}

func el(name string, parts []Part) Node {
	e := &element{name: name}
	for _, p := range parts {
		switch x := p.(type) {
		case nil:
		case Attr:
			if slices.ContainsFunc(e.attrs, func(a Attr) bool { return a.name == x.name }) {
				panic("html: " + name + " has " + x.name + " twice")
			}
			e.attrs = append(e.attrs, x)
		case Node:
			e.children = append(e.children, x)
		}
	}
	if len(e.children) > 0 && slices.Contains(void, name) {
		panic("html: " + name + " has no children")
	}
	return e
}

func (e *element) append(b []byte, l i18n.Localizer) []byte {
	b = append(append(b, '<'), e.name...)
	for _, a := range e.attrs {
		b = append(append(b, ' '), a.name...)
		if !a.alone {
			b = append(a.value.append(append(b, `="`...), l), '"')
		}
	}
	b = append(b, '>')
	if slices.Contains(void, e.name) {
		return b
	}
	if e.name == "pre" || e.name == "textarea" {
		b = append(b, '\n') // the parser drops one
	}
	for _, n := range e.children {
		b = n.append(b, l)
	}
	return append(append(append(b, "</"...), e.name...), '>')
}

type group []Node

func (group) part() {}

func (g group) append(b []byte, l i18n.Localizer) []byte {
	for _, n := range g {
		b = Append(b, l, n)
	}
	return b
}

// Group is several nodes in a row.
func Group(n ...Node) Node { return group(n) }

// Each is a node for each value of a list.
func Each[T any](list []T, f func(T) Node) Node {
	g := make(group, len(list))
	for i, x := range list {
		g[i] = f(x)
	}
	return g
}

// If is a part, or nothing.
func If(yes bool, p Part) Part {
	if yes {
		return p
	}
	return nil
}

// Elements.

// A is a link; with Href.
func A(p ...Part) Node { return el("a", p) }

// B is a text that stands out.
func B(p ...Part) Node { return el("b", p) }

// Blockquote is a quotation.
func Blockquote(p ...Part) Node { return el("blockquote", p) }

// Br is a line break.
func Br() Node { return el("br", nil) }

// Button is a control; its type is that of Type.
func Button(p ...Part) Node { return el("button", p) }

// Code is a text of a computer.
func Code(p ...Part) Node { return el("code", p) }

// DataList has what a field suggests, by its ID.
func DataList(p ...Part) Node { return el("datalist", p) }

// Dd is the value of a term.
func Dd(p ...Part) Node { return el("dd", p) }

// Details is a part that can be opened, with a Summary.
func Details(p ...Part) Node { return el("details", p) }

// Dialog is a window over the page.
func Dialog(p ...Part) Node { return el("dialog", p) }

// Div is a block.
func Div(p ...Part) Node { return el("div", p) }

// Dl is a list of terms.
func Dl(p ...Part) Node { return el("dl", p) }

// Dt is a term.
func Dt(p ...Part) Node { return el("dt", p) }

// FieldSet is a group of fields, with a Legend.
func FieldSet(p ...Part) Node { return el("fieldset", p) }

// Footer closes a part.
func Footer(p ...Part) Node { return el("footer", p) }

// Form is a form; with Action.
func Form(p ...Part) Node { return el("form", p) }

// H1 is the title of the page.
func H1(p ...Part) Node { return el("h1", p) }

// H2 is the title of a section.
func H2(p ...Part) Node { return el("h2", p) }

// H3 is the title of a part of a section.
func H3(p ...Part) Node { return el("h3", p) }

// Header opens a part.
func Header(p ...Part) Node { return el("header", p) }

// Img is a picture; with Src and Alt.
func Img(p ...Part) Node { return el("img", p) }

// Input is a field.
func Input(p ...Part) Node { return el("input", p) }

// Kbd is a key.
func Kbd(p ...Part) Node { return el("kbd", p) }

// Label names the field of For.
func Label(p ...Part) Node { return el("label", p) }

// Legend names a FieldSet.
func Legend(p ...Part) Node { return el("legend", p) }

// Li is an entry of a list.
func Li(p ...Part) Node { return el("li", p) }

// Main is the content of the page.
func Main(p ...Part) Node { return el("main", p) }

// Nav is the navigation.
func Nav(p ...Part) Node { return el("nav", p) }

// NoScript is shown when JavaScript is turned off.
func NoScript(p ...Part) Node { return el("noscript", p) }

// Ol is a list with an order.
func Ol(p ...Part) Node { return el("ol", p) }

// Option is a value of a Select.
func Option(p ...Part) Node { return el("option", p) }

// P is a paragraph.
func P(p ...Part) Node { return el("p", p) }

// Pre is a text with its line breaks.
func Pre(p ...Part) Node { return el("pre", p) }

// Progress is how much of something is done, with Max and Value.
func Progress(p ...Part) Node { return el("progress", p) }

// Section is a part of the page with its title.
func Section(p ...Part) Node { return el("section", p) }

// Select is a field with fixed values.
func Select(p ...Part) Node { return el("select", p) }

// Span is a part of a line.
func Span(p ...Part) Node { return el("span", p) }

// Summary is what is seen of Details that are closed.
func Summary(p ...Part) Node { return el("summary", p) }

// Table is a table.
func Table(p ...Part) Node { return el("table", p) }

// TBody has the rows of a table.
func TBody(p ...Part) Node { return el("tbody", p) }

// Td is a cell.
func Td(p ...Part) Node { return el("td", p) }

// TextArea is a field of several lines.
func TextArea(p ...Part) Node { return el("textarea", p) }

// Th is a cell that names others; with Scope.
func Th(p ...Part) Node { return el("th", p) }

// THead has the names of the columns.
func THead(p ...Part) Node { return el("thead", p) }

// Time is a moment; with DateTime.
func Time(p ...Part) Node { return el("time", p) }

// Tr is a row.
func Tr(p ...Part) Node { return el("tr", p) }

// Ul is a list.
func Ul(p ...Part) Node { return el("ul", p) }

// Attributes with a text for people.

// Alt says what a picture shows.
func Alt(t Text) Attr { return Attr{name: "alt", value: t} }

// AriaLabel names what has no visible name.
func AriaLabel(t Text) Attr { return Attr{name: "aria-label", value: t} }

// Placeholder is an example in an empty field.
func Placeholder(t Text) Attr { return Attr{name: "placeholder", value: t} }

// Title is shown while the pointer is over something.
func Title(t Text) Attr { return Attr{name: "title", value: t} }

// Attributes with a value.

// Class are the classes of the style sheet.
func Class(s string) Attr { return Attr{name: "class", value: Data(s)} }

// ID names an element in the page.
func ID(s string) Attr { return Attr{name: "id", value: Data(s)} }

// For is the ID of the field that a Label names.
func For(s string) Attr { return Attr{name: "for", value: Data(s)} }

// Name is that of a field in the form.
func Name(s string) Attr { return Attr{name: "name", value: Data(s)} }

// Value is that of a field.
func Value(s string) Attr { return Attr{name: "value", value: Data(s)} }

// Type is that of a field or button.
func Type(s string) Attr { return Attr{name: "type", value: Data(s)} }

// Role is that of an element for assistive technology.
func Role(s string) Attr { return Attr{name: "role", value: Data(s)} }

// Reached puts an element in the way of the Tab key, such as a region that
// scrolls.
func Reached() Attr { return Attr{name: "tabindex", value: Data("0")} }

// Method is that of a form.
func Method(s string) Attr { return Attr{name: "method", value: Data(s)} }

// AutoComplete says what a browser may fill in.
func AutoComplete(s string) Attr { return Attr{name: "autocomplete", value: Data(s)} }

// InputMode is the keyboard of a telephone.
func InputMode(s string) Attr { return Attr{name: "inputmode", value: Data(s)} }

// Step is how finely a field counts: 1 for a time with its seconds.
func Step(s string) Attr { return Attr{name: "step", value: Data(s)} }

// Max is the value that is everything.
func Min(v float64) Attr { return Attr{name: "min", value: Data(number(v))} }
func Max(v float64) Attr { return Attr{name: "max", value: Data(number(v))} }

// MaxLength is the longest text of a field.
func MaxLength(n int) Attr { return Attr{name: "maxlength", value: Data(strconv.Itoa(n))} }

// Rows is how many lines a TextArea shows.
func Rows(n int) Attr { return Attr{name: "rows", value: Data(strconv.Itoa(n))} }

// List is the ID of the DataList of a field.
func List(s string) Attr { return Attr{name: "list", value: Data(s)} }

// Of is the ID of the form of a field or button that is outside of it.
func Of(s string) Attr { return Attr{name: "form", value: Data(s)} }

// Lang is the language of a text that is not that of the page.
func Lang(s string) Attr { return Attr{name: "lang", value: Data(s)} }

// Scope is what a Th names: col or row.
func Scope(s string) Attr { return Attr{name: "scope", value: Data(s)} }

// DateTime is a moment for programs.
func DateTime(s string) Attr { return Attr{name: "datetime", value: Data(s)} }

// DataAttr is a value for the scripts, under data-name.
func DataAttr(name, value string) Attr { return Attr{name: "data-" + word(name), value: Data(value)} }

// Aria is a state for assistive technology, under aria-name.
func Aria(name, value string) Attr { return Attr{name: "aria-" + word(name), value: Data(value)} }

func word(s string) string {
	if s == "" || strings.Trim(s, "abcdefghijklmnopqrstuvwxyz-") != "" {
		panic("html: not a name: " + s)
	}
	for _, r := range s {
		if r != '-' && (r < 'a' || r > 'z') {
			panic("html: not a name: " + s)
		}
	}
	return s
}

// Attributes without a value.
var (
	AutoFocus = Attr{name: "autofocus", alone: true}
	Checked   = Attr{name: "checked", alone: true}
	Disabled  = Attr{name: "disabled", alone: true}
	Hidden    = Attr{name: "hidden", alone: true}
	Open      = Attr{name: "open", alone: true}
	ReadOnly  = Attr{name: "readonly", alone: true}
	Required  = Attr{name: "required", alone: true}
	Selected  = Attr{name: "selected", alone: true}
)

// Document is a whole page.
type Document struct {
	Title Text
	Lang  string
	Theme string // light or dark; that of the system when empty
	// NoShortcuts turns the keys of the page off.
	NoShortcuts bool
	Favicon     Address
	Styles      []Address
	Modules     []Address // scripts
	Again       Address   // the page loads this at once
	Body        []Part
}

// Append writes the page.
func (d *Document) Append(b []byte) []byte {
	l := i18n.For(d.Lang)
	attr := func(before string, value Text, after string) {
		b = append(value.append(append(b, before...), l), after...)
	}
	attr(`<!doctype html><html lang="`, Data(l.Lang()), `"`)
	if d.Theme != "" {
		attr(` data-theme="`, Data(d.Theme), `"`)
	}
	if d.NoShortcuts {
		b = append(b, ` data-shortcuts="off"`...)
	}
	b = append(b, `><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">`...)
	if d.Again != (Address{}) {
		attr(`<meta http-equiv="refresh" content="0;url=`, Data(d.Again.s), `">`)
	}
	attr(`<title>`, d.Title, `</title>`)
	if d.Favicon != (Address{}) {
		attr(`<link rel="icon" type="image/svg+xml" href="`, Data(d.Favicon.s), `">`)
	}
	for _, a := range d.Styles {
		attr(`<link rel="stylesheet" href="`, Data(a.s), `">`)
	}
	for _, a := range d.Modules {
		attr(`<script type="module" src="`, Data(a.s), `"></script>`)
	}
	b = append(b, "</head>"...)
	return append(Append(b, l, el("body", d.Body)), "</html>"...)
}
