// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

var paths = NewPaths("/calls/{uuid}", "/search", "/calls/{uuid}/messages/{seq}")

func render(n Node) string { return string(Append(nil, i18n.For("en"), n)) }

// Requirements: 005/FR-004
func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		`<script>alert(1)</script>`: `&lt;script&gt;alert(1)&lt;/script&gt;`,
		`"><img src=x onerror='a'>`: `&#34;&gt;&lt;img src=x onerror=&#39;a&#39;&gt;`,
		"a&amp;b":                   "a&amp;amp;b",
		"To: x\r\n\tB":              "To: x␍\n\tB",
		"nul\x00 esc\x1b del\x7f":   "nul␀ esc␛ del␡",
		"\xff\xc3(":                 `\xff\xc3(`,
		"a\u202eb\u0085\ufeff":      `a\u{202E}b\u{85}\u{FEFF}`,
		"José \U0001F600 �":         "José \U0001F600 �",
	} {
		if got := render(P(Data(in))); got != "<p>"+want+"</p>" {
			t.Errorf("text %q: %s", in, got)
		}
		if got := render(Input(Value(in))); got != `<input value="`+want+`">` {
			t.Errorf("attribute %q: %s", in, got)
		}
	}
}

// Requirements: 005/FR-004
func TestElements(t *testing.T) {
	no := false
	for want, n := range map[string]Node{
		`<div class="a b" id="x" hidden data-row="3" aria-current="page"><b>y</b>z</div>`: Div(Class("a b"), ID("x"), Hidden, DataAttr("row", "3"), Aria("current", "page"), B(Data("y")), Data("z")),
		`<p>1</p><p>2</p>`:  Each([]string{"1", "2"}, func(s string) Node { return P(Data(s)) }),
		`<p></p>`:           P(If(no, Class("x")), nil, If(no, Data("y")), Group()),
		`<p class="x"></p>`: P(If(!no, Class("x"))),
		// The parser drops the first line break of these.
		"<pre>\n\nINVITE</pre>":    Pre(Data("\nINVITE")),
		"<textarea>\nx</textarea>": TextArea(Data("x")),
		`<br>`:                     Br(),
		`<svg viewBox="0 0 12.5 40" preserveAspectRatio="none" role="img" aria-label="x"><rect x="1" y="2.5" width="3" height="4"><title>&lt;b&gt;</title></rect></svg>`: Plot(12.5, 40, AriaLabel(Data("x")), Rect(1, 2.5, 3, 4, Tip(Data("<b>")))),
		`<button type="submit"></button>`: Button(Type("submit")),
	} {
		if got := render(n); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	for name, f := range map[string]func(){
		"an attribute twice":       func() { render(P(Class("a"), Class("b"))) },
		"a child in a void":        func() { render(Input(Data("x"))) },
		"a name with a space":      func() { DataAttr("a onclick", "1") },
		"an unknown icon":          func() { Icon("nothing") },
		"an unknown path":          func() { paths.To("/other") },
		"a value too many":         func() { paths.To("/search", "x") },
		"an empty part of a path":  func() { paths.To("/calls/{uuid}", "") },
		"the part of a path above": func() { paths.To("/calls/{uuid}", "..") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was accepted", name)
				}
			}()
			f()
		}()
	}
}

// Requirements: 005/FR-004
func TestAddresses(t *testing.T) {
	for want, a := range map[string]Address{
		"/calls/a%2Fb%3Fc":                paths.To("/calls/{uuid}", "a/b?c"),
		"/search?q=ua%3A%22%26%22":        paths.To("/search").With("q", `ua:"&"`),
		"/search?from=1&q=b":              paths.To("/search").With("q", "a").With("from", "1").With("q", "b"),
		"/search?call=a&call=%26&x=1#row": paths.To("/search").And("call", "a").And("call", "&").And("x", "1").At("row"),
		"/search?q=a#row":                 paths.To("/search").With("q", "a").At("row"),
		"https://peker.cloud":             External("https://peker.cloud"),
		"":                                External("javascript:alert(1)"),
		"/calls/x/messages/3?all=1":       paths.To("/calls/{uuid}/messages/{seq}", "x", "3").With("all", "1"),
	} {
		if a.String() != want {
			t.Errorf("%s, want %s", a, want)
		}
	}
	if (External("//example.com/x") != Address{} || External("data:text/html,x") != Address{} || External("https://") != Address{}) {
		t.Error("another scheme was accepted")
	}
	// What a request brings, such as next.
	for raw, want := range map[string]string{
		"/search?q=a&last=1h": "/search?last=1h&q=a", "/calls/a%2fb": "/calls/a%2Fb",
		"//example.com/search": "", "https://example.com/search": "", "/other": "", "/calls/": "", "/calls/..": "", "/search/../x": "",
		`/\example.com`: "", "/search#x": "/search", "javascript:x": "", "search": "", "/search?%zz": "", "/calls/%zz": "",
	} {
		a, ok := paths.Parse(raw)
		if a.String() != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", raw, a, ok, want)
		}
	}
	if pattern, values, ok := paths.Match("/calls/a%2Fb/messages/7"); !ok || pattern != "/calls/{uuid}/messages/{seq}" || !slices.Equal(values, []string{"a/b", "7"}) {
		t.Error(pattern, values, ok)
	}
}

// What the package exports cannot be used to write markup, a script, a
// style, an event attribute, or an address that is only text.
//
// Requirements: 005/FR-004
func TestNoWayAround(t *testing.T) {
	var files []*ast.File
	for _, name := range []string{"html.go", "address.go", "icon.go", "plot.go", "tree.go", "doc.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if all, err := filepath.Glob("*.go"); err != nil || len(all) != len(files)+2 { // and the tests
		t.Errorf("a file of the package is not looked at: %v %v", all, err)
	}
	refused := regexp.MustCompile(`(?i)raw|markup|unsafe|script$|^script|style$|^style$|^on[a-z]|srcdoc|^html$|^svg$`)
	texts := map[string]bool{ // functions that take a text, looked at one by one
		"T": true, "Data": true, "Class": true, "ID": true, "For": true, "Name": true, "Value": true, "Type": true, "DataAttr": true, "Aria": true, "Role": true,
		"Icon": true, "NewPaths": true, "To": true, "With": true, "At": true, "Parse": true, "Match": true, "External": true, "Method": true, "AutoComplete": true,
		"Lang": true, "Scope": true, "InputMode": true, "DateTime": true, "And": true, "Step": true, "List": true, "Of": true, "Shape": true,
	}
	n := 0
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() {
				continue
			}
			n++
			if fn.Name.Name != "NoScript" && refused.MatchString(fn.Name.Name) {
				t.Errorf("%s: its name says that it writes what must not be written", fn.Name)
			}
			for _, p := range fn.Type.Params.List {
				typ := p.Type
				if e, ok := typ.(*ast.Ellipsis); ok {
					typ = e.Elt
				}
				if id, ok := typ.(*ast.Ident); ok && (id.Name == "string" || id.Name == "any") && !texts[fn.Name.Name] {
					t.Errorf("%s takes a text and is not among those looked at", fn.Name)
				}
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d functions seen", n)
	}
}

// Requirements: 005/FR-004
func TestDocument(t *testing.T) {
	d := Document{
		Title: Data("</title><script>"), Lang: "es", Theme: "dark", Styles: []Address{paths.To("/search")}, Modules: []Address{paths.To("/calls/{uuid}", "x")},
		Body: []Part{Class("wide"), Main(H1(Data("x")))},
	}
	b := string(d.Append(nil))
	for _, want := range []string{
		`<!doctype html><html lang="es" data-theme="dark"><head><meta charset="utf-8">`, `<title>&lt;/title&gt;&lt;script&gt;</title>`,
		`<link rel="stylesheet" href="/search">`, `<script type="module" src="/calls/x"></script>`, `<body class="wide"><main><h1>x</h1></main></body></html>`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	if strings.Contains(b, "refresh") {
		t.Error("it loads again")
	}
	d.NoShortcuts = true
	if b = string(d.Append(nil)); !strings.Contains(b, `<html lang="es" data-theme="dark" data-shortcuts="off">`) {
		t.Error(b)
	}
	d.Again = paths.To("/search").With("q", `"a`)
	if b = string(d.Append(nil)); !strings.Contains(b, `<meta http-equiv="refresh" content="0;url=/search?q=%22a">`) {
		t.Error(b)
	}
}

// Requirements: 005/FR-004, 005/FR-006
func TestIcons(t *testing.T) {
	names, err := fs.Glob(iconFiles, "icons/*.svg")
	if err != nil || len(names) < 15 {
		t.Fatal(len(names), err)
	}
	for _, file := range names {
		name := strings.TrimSuffix(strings.TrimPrefix(file, "icons/"), ".svg")
		s := render(Icon(name))
		if !strings.HasPrefix(s, `<svg class="icon" aria-hidden="true" viewBox="0 0 16 16">`) || !strings.HasSuffix(s, "</svg>") || strings.Contains(s, "<!--") {
			t.Errorf("%s: %s", name, s)
		}
		root, err := parse.Parse(strings.NewReader(s))
		if err != nil {
			t.Fatal(err)
		}
		for n := range root.Descendants() {
			if n.Type != parse.ElementNode {
				continue
			}
			if !slices.Contains([]string{"html", "head", "body", "svg", "path", "circle", "rect", "g"}, n.Data) {
				t.Errorf("%s has the element %s", name, n.Data)
			}
			for _, a := range n.Attr {
				if !slices.Contains([]string{"class", "aria-hidden", "viewbox", "viewBox", "d", "cx", "cy", "r", "x", "y", "width", "height", "rx", "fill", "stroke", "stroke-dasharray"}, a.Key) {
					t.Errorf("%s has the attribute %s", name, a.Key)
				}
			}
		}
	}
}

// FuzzHTML writes a hostile text in every kind of place and compares what a
// browser reads: the same structure as with a harmless one, and the text.
//
// Requirements: 005/FR-004
func FuzzHTML(f *testing.F) {
	for _, s := range []string{
		"x", "", "<script>alert(1)</script>", `"><svg onload=alert(1)>`, "'", "&lt;", "&#x3c;", "&amp", "</title>", "</textarea><b>", "</pre>", "-->", "]]>", "\n\nx", "\r\n", "\x00",
		"\xff<", "\u2028", "`", "{{.}}", "%s", "javascript:alert(1)", "\u202e", "&notin;x", "<!--", "%00%0a",
	} {
		f.Add(s)
	}
	page := func(s string) Node {
		to := Address{}
		if s != "" && s != "." && s != ".." {
			to = paths.To("/calls/{uuid}", s)
		}
		return Div(
			P(ID(s), Title(Data(s)), Data(s)), Pre(Data(s)), TextArea(Name(s), Data(s)), Input(Value(s), Placeholder(Data(s))), Select(Option(Value(s), Data(s))),
			A(Href(to.With(s, s).At(s)), Data(s)), Table(TBody(Tr(Td(DataAttr("x", s), Data(s))))), Span(T("err.AZ-1308.message", s)), P(Data("end")),
		)
	}
	read := func(t *testing.T, s string) (shape, texts []string) {
		doc := Document{Title: Data(s), Lang: "en", Body: []Part{page(s)}}
		root, err := parse.Parse(strings.NewReader(string(doc.Append(nil))))
		if err != nil {
			t.Fatal(err)
		}
		for n := range root.Descendants() {
			switch n.Type {
			case parse.TextNode:
				texts = append(texts, n.Data)
			case parse.ElementNode:
				shape = append(shape, n.Data)
				for _, a := range n.Attr {
					shape = append(shape, " "+a.Key)
					if a.Key != "href" || n.Data != "a" {
						texts = append(texts, a.Val)
						continue
					}
					if a.Val != "" && !strings.HasPrefix(a.Val, "/calls/") && a.Val[0] != '?' && a.Val[0] != '#' {
						t.Errorf("an address %q", a.Val)
					}
				}
			case parse.CommentNode:
				t.Errorf("a comment %q", n.Data)
			}
		}
		return shape, texts
	}
	f.Fuzz(func(t *testing.T, s string) {
		shape, texts := read(t, s)
		if want, _ := read(t, "x"); !slices.Equal(shape, want) {
			t.Fatalf("%q changes the structure:\n%q\n%q", s, shape, want)
		}
		seen := visible(s)
		if seen == "" {
			return
		}
		n := 0
		for _, x := range texts {
			if x == seen {
				n++
			}
		}
		if n < 13 {
			t.Fatalf("%q is read %d times as written: %q", s, n, texts)
		}
	})
}
