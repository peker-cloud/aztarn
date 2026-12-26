// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command screenshots writes the images of the user guide (`make
// screenshots`, spec 012 FR-012): each page of a list, from a collector with
// the golden calls, in both languages and both themes, as
// docs/{en,es}/images/<page>.png and <page>-dark.png. The golden calls have
// only documentation addresses and fictitious numbers, and the clock of the
// collector stands just after them, so the same code gives the same images on
// the same computer. Exit 0 written, 1 something failed.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// image is one entry of the list.
type image struct {
	name string
	show func(*browser.Page, *webrig.Rig)
}

const (
	drawnSearch = `document.querySelectorAll("tbody tr").length > 0`
	drawnCall   = `document.querySelector(".hop")`
)

// images are all the images, in the order in which a visit reaches them: the
// first one is before signing in.
var images = []image{
	{"sign-in", nil},
	{"search", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/search?" + url.Values{"q": {"node:node-a"}, "from": {"2026-01-15T09:30:00Z"}, "to": {"2026-01-15T10:10:00Z"}}.Encode())
		p.Until(drawnSearch)
	}},
	{"call-detail", func(p *browser.Page, r *webrig.Rig) { openCall(p, r, "three-node-skew-50ms") }},
	{"call-detail-raw", func(p *browser.Page, r *webrig.Rig) {
		openCall(p, r, "three-node-skew-50ms")
		p.Click(".hop .when")
		p.Until(`document.querySelector("#raw pre")?.textContent.startsWith("INVITE ")`)
	}},
	{"call-detail-media", func(p *browser.Page, r *webrig.Rig) {
		openCall(p, r, "one-way-media")
		browser.Eval[bool](p, `(document.getElementById("streams").scrollIntoView({ block: "center" }), true)`)
	}},
}

func openCall(p *browser.Page, r *webrig.Rig, golden string) {
	p.Go(r.URL + "/calls/" + r.Calls[golden][0].String())
	p.Until(drawnCall)
}

func main() {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "screenshots:", err)
		os.Exit(1)
	}
	os.Exit(Run(root, os.Args[1:], os.Stdout, os.Stderr))
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run inside the repository")
		}
		dir = parent
	}
}

// Run writes the images. root is the repository root.
func Run(root string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("screenshots", flag.ContinueOnError)
	fs.SetOutput(stderr)
	docs := fs.String("docs", filepath.Join(root, "docs"), "directory with en/images and es/images")
	size := fs.String("size", "1440x900", "width and height of the window")
	only := fs.String("only", "", "names of images, separated by commas; all when empty")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	width, height, err := parseSize(*size)
	if err == nil {
		err = known(*only)
	}
	if err != nil {
		fmt.Fprintln(stderr, "screenshots:", err)
		return 1
	}
	defer browser.Stop()
	n := 0
	err = onStage(context.Background(), stderr, func(t testing.TB) {
		r := webrig.Start(t, filepath.Join(root, "testdata", "golden"))
		_, secret := r.Token("operator", nil)
		for _, lang := range []string{"en", "es"} {
			dir := filepath.Join(*docs, lang, "images")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, dark := range []bool{false, true} {
				p := browser.Open(t, browser.Options{Lang: lang, Dark: dark, Width: width, Height: height, Calm: true})
				p.Go(r.URL + "/search")
				for _, im := range images {
					if im.show != nil {
						im.show(p, r)
					}
					if *only == "" || contains(*only, im.name) {
						path := filepath.Join(dir, fileName(im.name, dark))
						if err := os.WriteFile(path, picture(p), 0o644); err != nil {
							t.Fatal(err)
						}
						n++
					}
					if im.show == nil {
						p.Type("#token", secret)
						p.Follow("button.primary")
					}
				}
				r.Clock.Forward(time.Minute) // below the limits of requests
			}
		}
	})
	if err != nil {
		fmt.Fprintln(stderr, "screenshots:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%d images in %s\n", n, *docs)
	return 0
}

// picture is what is seen, without the blinking caret of a field.
func picture(p *browser.Page) []byte {
	browser.Eval[bool](p, `(document.activeElement?.matches("input, textarea") && document.activeElement.blur(), document.fonts.ready.then(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true))))))`)
	return p.Image()
}

func fileName(name string, dark bool) string {
	if dark {
		name += "-dark"
	}
	return name + ".png"
}

func parseSize(s string) (width, height int, err error) {
	a, b, _ := strings.Cut(s, "x")
	width, e1 := strconv.Atoi(a)
	height, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || width < 320 || height < 200 || width > 8000 || height > 8000 {
		return 0, 0, fmt.Errorf("-size %q: want for example 1440x900", s)
	}
	return width, height, nil
}

func known(only string) error {
	if only == "" {
		return nil
	}
	var names []string
	for _, im := range images {
		names = append(names, im.name)
	}
	all := strings.Join(names, ",")
	for name := range strings.SplitSeq(only, ",") {
		if !contains(all, name) {
			return fmt.Errorf("-only %q: the images are %s", name, all)
		}
	}
	return nil
}

func contains(list, name string) bool {
	for x := range strings.SplitSeq(list, ",") {
		if x == name {
			return true
		}
	}
	return false
}
