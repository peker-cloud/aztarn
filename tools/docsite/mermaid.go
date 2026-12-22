// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
)

// Renderer turns the source of a Mermaid diagram into an SVG element.
type Renderer interface {
	Render(src string) (string, error)
}

// browserRenderer runs the vendored mermaid.min.js in a headless browser
// (R-12). The site itself carries no JavaScript: only the SVG is kept.
type browserRenderer struct {
	chrome  string
	mermaid []byte
	tmp     string
	n       int
}

// MermaidVersion is the vendored release; vendor/README.md has its hash.
const MermaidVersion = "13.0.0"

func newBrowserRenderer(root string) (*browserRenderer, error) {
	js, err := os.ReadFile(filepath.Join(root, "tools", "docsite", "vendor", "mermaid.min.js"))
	if err != nil {
		return nil, err
	}
	chrome, err := browser.Find()
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "aztarn-mermaid-")
	if err != nil {
		return nil, err
	}
	return &browserRenderer{chrome: chrome, mermaid: js, tmp: tmp}, nil
}

func (r *browserRenderer) Close() { os.RemoveAll(r.tmp) }

var (
	outOpen = []byte(`<div id="out">`)
	// The output div comes right before the scripts, whose source also
	// appears in the dumped DOM; cut there, not at the last </svg>.
	outClose = []byte(`</div><script>`)
	errorRe  = regexp.MustCompile(`(?s)<pre id="err">(.*?)</pre>`)
)

func (r *browserRenderer) Render(src string) (string, error) {
	quoted, err := json.Marshal(src)
	if err != nil {
		return "", err
	}
	r.n++
	page := "<!DOCTYPE html><html><head><meta charset=\"utf-8\"></head><body><div id=\"out\"></div><script>" +
		string(r.mermaid) + "</script><script>" +
		"mermaid.initialize({startOnLoad:false,securityLevel:'strict',htmlLabels:false,flowchart:{htmlLabels:false},theme:'neutral'});" +
		"mermaid.render('d" + fmt.Sprint(r.n) + "'," + string(quoted) + ")" +
		".then(function(x){document.getElementById('out').innerHTML=x.svg;})" +
		".catch(function(e){var p=document.createElement('pre');p.id='err';p.textContent=String(e);document.getElementById('out').appendChild(p);});" +
		"</script></body></html>"
	file := filepath.Join(r.tmp, fmt.Sprintf("d%d.html", r.n))
	if err := os.WriteFile(file, []byte(page), 0o600); err != nil {
		return "", err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(file)}
	if !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dom, err := browser.DumpDOM(ctx, r.chrome, u.String(), 10*time.Second)
	if err != nil {
		return "", err
	}
	if m := errorRe.FindSubmatch(dom); m != nil {
		return "", fmt.Errorf("mermaid: %s", html.UnescapeString(string(m[1])))
	}
	_, rest, ok := bytes.Cut(dom, outOpen)
	svg, _, ok2 := bytes.Cut(rest, outClose)
	svg = bytes.TrimSpace(svg)
	if !ok || !ok2 || !bytes.HasPrefix(svg, []byte("<svg")) || !bytes.HasSuffix(svg, []byte("</svg>")) {
		return "", fmt.Errorf("mermaid: the browser returned no SVG")
	}
	return string(svg), nil
}
