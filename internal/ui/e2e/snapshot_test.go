// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	snapshots = "testdata/snapshots"
	// A pixel differs when a color is this far away, and an image when this
	// part of its pixels does: a time or a counter is less than that.
	pixelTolerance = 32
	imageTolerance = 0.005
)

// place is what an image depends on besides the code: the system, the
// version of the browser and the letters of the system.
func place(p *browser.Page) string {
	version := regexp.MustCompile(`Chrome/(\d+)`).FindStringSubmatch(browser.Eval[string](p, "navigator.userAgent"))
	return fmt.Sprintf("%s %s %s", runtime.GOOS, version[1], browser.Eval[string](p, `(() => {
  const pen = document.createElement("canvas").getContext("2d");
  return ["body", "code"].map((x) => {
    const el = document.createElement(x === "body" ? "span" : x);
    document.body.append(el);
    pen.font = "100px " + getComputedStyle(el).fontFamily;
    el.remove();
    return pen.measureText("Aztarn 0123456789 WiQ").width.toFixed(1);
  }).join(" ");
})()`))
}

// differing is the part of the pixels that are not the same.
func differing(a, b image.Image) float64 {
	if a.Bounds() != b.Bounds() {
		return 1
	}
	n, r := 0, a.Bounds()
	far := func(x, y uint32) bool { return max(x, y)-min(x, y) > pixelTolerance<<8 }
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			if far(r1, r2) || far(g1, g2) || far(b1, b2) {
				n++
			}
		}
	}
	return float64(n) / float64(r.Dx()*r.Dy())
}

// The key screens look as when somebody last looked at them. The images are
// of one place: elsewhere the screens are drawn and not compared.
// UI_SNAPSHOTS=write makes them again, to look at the difference and commit
// it.
//
// Requirements: 005/FR-005, 005/FR-006
func TestSnapshots(t *testing.T) {
	r := webrig.Start(t, "../../../testdata/golden")
	call := func(name string) string { return r.Calls[name][0].String() }
	screens := []struct{ name, path, ready string }{
		{"live", "/live", `document.getElementById("current").hidden`},
		{"search", "/search?q=node%3Anode-a&from=2026-01-15T09%3A30%3A00Z&to=2026-01-15T10%3A10%3A00Z", `document.querySelector("tbody tr")`},
		{"call", "/calls/" + call("three-node-skew-50ms"), drawn},
		{"compare", "/compare?a=" + call("busy") + "&b=" + call("codec-change"), `true`},
		{"preferences", "/preferences", `true`},
		{"about", "/about", `true`},
	}
	write := os.Getenv("UI_SNAPSHOTS") == "write"
	for _, x := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"es", true}} { // each language and each theme once
		t.Run(x.lang, func(t *testing.T) {
			_, secret := r.Token("operator "+x.lang, nil)
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Width: 1200, Height: 800, Calm: true})
			p.Go(r.URL + "/sign-in")
			here := place(p)
			known, err := os.ReadFile(filepath.Join(snapshots, "place.txt"))
			compared := err == nil && strings.TrimSpace(string(known)) == here
			if write {
				if err := errors.Join(os.MkdirAll(snapshots, 0o755), os.WriteFile(filepath.Join(snapshots, "place.txt"), []byte(here+"\n"), 0o644)); err != nil {
					t.Fatal(err)
				}
			} else if !compared {
				t.Logf("not compared: the images are of %q, and this is %q", strings.TrimSpace(string(known)), here)
			}
			look := func(name string) {
				t.Helper()
				browser.Eval[bool](p, `(document.activeElement?.blur(), document.fonts.ready.then(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true))))))`)
				got, file := p.Image(), filepath.Join(snapshots, name+"-"+x.lang+".png")
				if write {
					if err := os.WriteFile(file, got, 0o644); err != nil {
						t.Fatal(err)
					}
					return
				}
				if !compared {
					return
				}
				b, err := os.ReadFile(file)
				if err != nil {
					t.Error(err)
					return
				}
				want, err1 := png.Decode(bytes.NewReader(b))
				now, err2 := png.Decode(bytes.NewReader(got))
				if err := errors.Join(err1, err2); err != nil {
					t.Fatal(err)
				}
				part := differing(want, now)
				t.Logf("%s: %.2f %% of the pixels differ", name, 100*part)
				if part > imageTolerance {
					t.Errorf("%s: %.2f %% of the pixels differ from %s. Look at the screen; if it is as it must be, write the images again with UI_SNAPSHOTS=write", name, 100*part, file)
				}
			}
			look("sign-in")
			signIn(p, secret)
			for _, s := range screens {
				p.Go(r.URL + s.path)
				p.Until(s.ready)
				look(s.name)
				r.Clock.Forward(5 * time.Second)
			}
		})
	}
}
