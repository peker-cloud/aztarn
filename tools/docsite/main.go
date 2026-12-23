// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command docsite builds the static documentation site into build/docs
// (`make docs`, spec 012 R-12, contracts/docs-conventions.md): goldmark
// with GFM and footnotes, heading IDs from the same slug function as the
// docs check, navigation from docs/map.yaml, a link from every page to the
// same page in the other language, and Mermaid diagrams pre-rendered to
// inline SVG. The output contains no JavaScript.
package main

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

// Authorship is the footer line of every page (FR-014).
const Authorship = "Benjamín Peker — https://peker.cloud"

func main() {
	root, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	r := &lazyRenderer{root: root}
	defer r.Close()
	n, err := Build(root, filepath.Join(root, "build", "docs"), r)
	if err != nil {
		fail(err)
	}
	fmt.Printf("docsite: wrote %d pages to build/docs (%d diagrams)\n", n, r.count)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "docsite:", err)
	os.Exit(1)
}

// lazyRenderer starts the browser only when a page has a diagram, so the
// site builds without Chromium while no page uses Mermaid.
type lazyRenderer struct {
	root  string
	br    *browserRenderer
	count int
}

func (l *lazyRenderer) Render(src string) (string, error) {
	if l.br == nil {
		br, err := newBrowserRenderer(l.root)
		if err != nil {
			return "", fmt.Errorf("rendering Mermaid: %w", err)
		}
		l.br = br
	}
	l.count++
	return l.br.Render(src)
}

func (l *lazyRenderer) Close() {
	if l.br != nil {
		l.br.Close()
	}
}

var ui = map[string]map[string]string{
	"en": {"other": "es", "otherName": "Español", "lang": "English", "contents": "Contents", "home": "Aztarn documentation"},
	"es": {"other": "en", "otherName": "English", "lang": "Español", "contents": "Contenido", "home": "Documentación de Aztarn"},
}

type navPage struct {
	Title, Href string
	Current     bool
}

type navSection struct {
	Title string
	Pages []navPage
}

type pageData struct {
	Lang, Title, Home, Contents string
	CSS, OtherHref, OtherName   string
	Nav                         []navSection
	Body                        template.HTML
	Authorship, AuthorshipURL   string
}

var pageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' data:">
<title>{{.Title}} · {{.Home}}</title>
<link rel="stylesheet" href="{{.CSS}}">
</head>
<body>
<header><span class="home">{{.Home}}</span> <a class="lang" href="{{.OtherHref}}" hreflang="{{if eq .Lang "en"}}es{{else}}en{{end}}">{{.OtherName}}</a></header>
<div class="layout">
<nav aria-label="{{.Contents}}">
{{range .Nav}}<h2>{{.Title}}</h2>
<ul>{{range .Pages}}<li><a href="{{.Href}}"{{if .Current}} aria-current="page"{{end}}>{{.Title}}</a></li>{{end}}</ul>
{{end}}</nav>
<main>
{{.Body}}
</main>
</div>
<footer>{{.Authorship}} — <a href="{{.AuthorshipURL}}">{{.AuthorshipURL}}</a></footer>
</body>
</html>
`))

var indexTmpl = template.Must(template.New("index").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'self'">
<title>Aztarn documentation</title>
<link rel="stylesheet" href="assets/site.css">
</head>
<body class="chooser">
<main>
<h1>Aztarn</h1>
<ul>
<li><a href="en/{{.}}" hreflang="en">English documentation</a></li>
<li><a href="es/{{.}}" hreflang="es">Documentación en español</a></li>
</ul>
</main>
</body>
</html>
`))

const css = `body{margin:0;font:16px/1.55 system-ui,sans-serif;color:#1d2125;background:#fff}
header{display:flex;justify-content:space-between;padding:.75rem 1.5rem;border-bottom:1px solid #d9dde1}
.home{font-weight:600}.layout{display:flex;max-width:84rem;margin:0 auto}
nav{flex:0 0 17rem;padding:1rem 1.5rem;border-right:1px solid #eceff1;font-size:.92rem}
nav h2{font-size:.8rem;text-transform:uppercase;letter-spacing:.04em;color:#5a636b;margin:1.2rem 0 .3rem}
nav ul{list-style:none;margin:0;padding:0}nav a{color:#1d2125;text-decoration:none}
nav a[aria-current]{font-weight:600}main{flex:1;min-width:0;padding:1rem 2rem 3rem}
pre{background:#f5f7f8;padding:.8rem 1rem;overflow:auto;border-radius:4px}code{font-size:.9em}
table{border-collapse:collapse;margin:1rem 0}th,td{border:1px solid #d9dde1;padding:.35rem .6rem;text-align:left;vertical-align:top}
.diagram svg{max-width:100%;height:auto}footer{padding:1rem 1.5rem;border-top:1px solid #d9dde1;font-size:.85rem;color:#5a636b}
.chooser main{max-width:30rem;margin:4rem auto}
@media (max-width:50rem){.layout{display:block}nav{border-right:0}}
`

// htmlPath maps a page path to its site path.
func htmlPath(rel string) string { return strings.TrimSuffix(rel, ".md") + ".html" }

// Build renders every page of docs/map.yaml in both languages into out
// and returns the number of pages written.
func Build(root, out string, r Renderer) (int, error) {
	m, err := docslib.LoadMap(root)
	if err != nil {
		return 0, err
	}
	if err := os.RemoveAll(out); err != nil {
		return 0, err
	}
	if err := writeFile(filepath.Join(out, "assets", "site.css"), []byte(css)); err != nil {
		return 0, err
	}
	pages := m.Pages()
	if len(pages) == 0 {
		return 0, fmt.Errorf("docs/map.yaml lists no pages")
	}
	var idx bytes.Buffer
	if err := indexTmpl.Execute(&idx, htmlPath(pages[0].Path)); err != nil {
		return 0, err
	}
	if err := writeFile(filepath.Join(out, "index.html"), idx.Bytes()); err != nil {
		return 0, err
	}
	n := 0
	for _, lang := range docslib.Languages {
		// Titles first, for the navigation.
		parsed := map[string]*docslib.Page{}
		for _, mp := range pages {
			b, err := os.ReadFile(filepath.Join(root, "docs", lang, filepath.FromSlash(mp.Path)))
			if err != nil {
				return n, err
			}
			p, err := docslib.ParsePage(b)
			if err != nil {
				return n, fmt.Errorf("docs/%s/%s: %w", lang, mp.Path, err)
			}
			parsed[mp.Path] = p
		}
		for _, mp := range pages {
			p := parsed[mp.Path]
			body, err := renderBody(p.Body, r)
			if err != nil {
				return n, fmt.Errorf("docs/%s/%s: %w", lang, mp.Path, err)
			}
			up := strings.Repeat("../", strings.Count(mp.Path, "/"))
			t := ui[lang]
			data := pageData{
				Lang: lang, Title: p.Title, Home: t["home"], Contents: t["contents"],
				CSS: up + "../assets/site.css", OtherHref: up + "../" + t["other"] + "/" + htmlPath(mp.Path), OtherName: t["otherName"],
				Body: template.HTML(body), Authorship: strings.TrimSuffix(Authorship, " — https://peker.cloud"), AuthorshipURL: "https://peker.cloud",
			}
			for _, s := range m.Sections {
				ns := navSection{Title: s.Title[lang]}
				for _, ref := range s.Pages {
					ns.Pages = append(ns.Pages, navPage{Title: parsed[ref.Path].Title, Href: up + htmlPath(ref.Path), Current: ref.Path == mp.Path})
				}
				data.Nav = append(data.Nav, ns)
			}
			var buf bytes.Buffer
			if err := pageTmpl.Execute(&buf, data); err != nil {
				return n, err
			}
			if err := writeFile(filepath.Join(out, lang, filepath.FromSlash(htmlPath(mp.Path))), buf.Bytes()); err != nil {
				return n, err
			}
			n++
		}
		if err := copyTree(filepath.Join(root, "docs", lang, "images"), filepath.Join(out, lang, "images")); err != nil {
			return n, err
		}
	}
	return n, verifyNoScript(out)
}

var mermaidFence = regexp.MustCompile("^(```+|~~~+)\\s*mermaid\\s*$")

// replaceDiagrams turns every ```mermaid block into an HTML block holding
// the rendered SVG. The SVG is kept on one line, so the HTML block does
// not end early on a blank line.
func replaceDiagrams(body []byte, r Renderer) ([]byte, error) {
	lines := strings.SplitAfter(string(body), "\n")
	var out strings.Builder
	for i := 0; i < len(lines); i++ {
		m := mermaidFence.FindStringSubmatch(strings.TrimRight(lines[i], "\r\n"))
		if m == nil {
			out.WriteString(lines[i])
			continue
		}
		var src strings.Builder
		j := i + 1
		for ; j < len(lines); j++ {
			l := strings.TrimRight(lines[j], "\r\n")
			if strings.HasPrefix(l, m[1][:3]) && strings.Trim(l, m[1][:1]) == "" && len(l) >= len(m[1]) {
				break
			}
			src.WriteString(lines[j])
		}
		if j == len(lines) {
			return nil, fmt.Errorf("unclosed mermaid block")
		}
		if r == nil {
			return nil, fmt.Errorf("a mermaid block needs a renderer")
		}
		svg, err := r.Render(src.String())
		if err != nil {
			return nil, err
		}
		svg = strings.NewReplacer("\r\n", " ", "\n", " ").Replace(svg)
		out.WriteString("\n<div class=\"diagram\">" + svg + "</div>\n\n")
		i = j
	}
	return []byte(out.String()), nil
}

// slugIDs gives goldmark the heading IDs of docslib, so links checked by
// the docs check resolve on the site.
type slugIDs struct{ s *docslib.Slugger }

func (i slugIDs) Generate(value []byte, _ ast.NodeKind) []byte { return []byte(i.s.ID(string(value))) }
func (i slugIDs) Put([]byte)                                   {}

// mdLinks rewrites relative links to .md pages into .html.
type mdLinks struct{}

func (mdLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if l, ok := n.(*ast.Link); ok && entering {
			dest := string(l.Destination)
			if !docslib.IsExternal(dest) {
				target, frag, hasFrag := strings.Cut(dest, "#")
				if strings.HasSuffix(target, ".md") {
					dest = htmlPath(target)
					if hasFrag {
						dest += "#" + frag
					}
					l.Destination = []byte(dest)
				}
			}
		}
		return ast.WalkContinue, nil
	})
}

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote),
	goldmark.WithParserOptions(parser.WithAutoHeadingID(), parser.WithASTTransformers(util.Prioritized(mdLinks{}, 100))),
	// Raw HTML is needed for the diagram SVGs; verifyNoScript guards the output.
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

func renderBody(body []byte, r Renderer) (string, error) {
	src, err := replaceDiagrams(body, r)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	ctx := parser.NewContext(parser.WithIDs(slugIDs{docslib.NewSlugger()}))
	if err := md.Convert(src, &buf, parser.WithContext(ctx)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// An event handler counts inside a tag only: text such as systemd's
// "OnCalendar=" is not one.
var scriptRe = regexp.MustCompile(`(?i)<script|javascript:|<[a-z](?:[^>"']|"[^"]*"|'[^']*')*\son[a-z]+\s*=`)

// verifyNoScript fails when any output file could run JavaScript: the
// site must work under a CSP without script-src.
func verifyNoScript(out string) error {
	return filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := path.Ext(p)
		if ext != ".html" && ext != ".svg" && ext != ".css" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if loc := scriptRe.FindIndex(b); loc != nil {
			rel, _ := filepath.Rel(out, p)
			return fmt.Errorf("%s: JavaScript in the output (%q); the site must have none", filepath.ToSlash(rel), b[loc[0]:loc[1]])
		}
		return nil
	})
}

func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

func copyTree(src, dst string) error {
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return nil
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(dst, rel), b)
	})
}
