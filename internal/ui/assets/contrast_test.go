// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assets

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type color struct{ r, g, b, a float64 }

var colorText = regexp.MustCompile(`^#([0-9A-Fa-f]{6})$|^rgba\((\d+),(\d+),(\d+),(\.\d+)\)$`)

func parseColor(t *testing.T, s string) color {
	t.Helper()
	m := colorText.FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("not a color: %q", s)
	}
	if m[1] != "" {
		n, _ := strconv.ParseUint(m[1], 16, 32)
		return color{float64(n >> 16), float64(n >> 8 & 255), float64(n & 255), 1}
	}
	var v [4]float64
	for i := range v {
		v[i], _ = strconv.ParseFloat(m[i+2], 64)
	}
	return color{v[0], v[1], v[2], v[3]}
}

func (c color) over(b color) color {
	mix := func(x, y float64) float64 { return x*c.a + y*(1-c.a) }
	return color{mix(c.r, b.r), mix(c.g, b.g), mix(c.b, b.b), 1}
}

func (c color) luminance() float64 {
	f := func(v float64) float64 {
		if v /= 255; v <= .04045 {
			return v / 12.92
		}
		return math.Pow((v+.055)/1.055, 2.4)
	}
	return .2126*f(c.r) + .7152*f(c.g) + .0722*f(c.b)
}

func contrast(a, b color) float64 {
	x, y := a.luminance(), b.luminance()
	return (max(x, y) + .05) / (min(x, y) + .05)
}

// tokens returns the values of the light and the dark theme.
func tokens(t *testing.T) (css string, themes [2]map[string]string) {
	t.Helper()
	raw, err := os.ReadFile("css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css = string(raw)
	themes = [2]map[string]string{{}, {}}
	for _, m := range regexp.MustCompile(`(?m)^  --([a-z-]+): (?:light-dark\((#\w+|rgba\([^)]*\)), (#\w+|rgba\([^)]*\))\)|(#\w+));$`).FindAllStringSubmatch(css, -1) {
		themes[0][m[1]], themes[1][m[1]] = m[2]+m[4], m[3]+m[4]
	}
	if len(themes[0]) < 35 {
		t.Fatalf("only %d tokens read", len(themes[0]))
	}
	return css, themes
}

// surfaces are the backgrounds that carry text, from the desktop up. The
// desktop is a gradient, so both of its ends count.
var surfaces = map[string][]string{
	"window": {"window"}, "sidebar": {"window", "sidebar"}, "toolbar": {"window", "toolbar"}, "selected in the sidebar": {"window", "sidebar", "accent-tint"},
	"card": {"card"}, "row": {"row-alt"}, "field": {"card"}, "chip": {"fill-subtle", "accent-tint"}, "badge": {"card", "accent-tint"}, "badge in the sidebar": {"window", "sidebar", "accent-tint"},
	"subtle": {"fill-subtle"}, "row under the pointer": {"card", "accent-tint"}, "row under the pointer, even": {"row-alt", "accent-tint"},
	"segmented": {"track"}, "segment": {"control-top"}, "button top": {"control-top"}, "button": {"control"}, "raw": {"raw"},
	"primary top": {"primary-top"}, "primary": {"primary"},
	"critical": {"sev-critical-tint"}, "warning": {"sev-warning-tint"}, "notice": {"sev-notice-tint"}, "info": {"sev-info-tint"},
}

// pairs are the texts on each background: at least 4.5:1. shapes need 3:1.
var (
	pairs = map[string][]string{
		"text":              {"window", "sidebar", "toolbar", "card", "row", "field", "subtle", "row under the pointer", "row under the pointer, even", "segmented", "segment", "button top", "button", "raw"},
		"text-secondary":    {"window", "sidebar", "toolbar", "card", "row", "subtle", "row under the pointer", "row under the pointer, even"},
		"text-tertiary":     {"window", "sidebar", "toolbar", "card", "row", "field", "subtle", "row under the pointer", "row under the pointer, even"},
		"accent-text":       {"window", "sidebar", "toolbar", "card", "row", "subtle", "row under the pointer", "row under the pointer, even"},
		"accent-strong":     {"window", "sidebar", "toolbar", "card", "row", "chip", "badge", "badge in the sidebar", "selected in the sidebar", "row under the pointer", "row under the pointer, even"},
		"on-primary":        {"primary top", "primary"},
		"sev-critical-text": {"critical", "card", "row", "row under the pointer", "row under the pointer, even", "button top", "button"},
		"sev-warning-text":  {"warning", "card", "row"},
		"sev-notice-text":   {"notice", "card", "row"},
		"sev-info-text":     {"info", "card", "row"},
	}
	shapes = map[string][]string{
		"accent": {"window", "card", "row", "sidebar"}, "leg-b": {"card", "row"}, "cancelled": {"card"}, "text-secondary": {"card"}, "sev-critical": {"card", "row"},
	}
)

// Requirements: 005/FR-006, 005/FR-008
func TestContrast(t *testing.T) {
	css, themes := tokens(t)
	for i, theme := range []string{"light", "dark"} {
		at := func(name string) color {
			v, ok := themes[i][name]
			if !ok {
				t.Fatalf("no token --%s", name)
			}
			return parseColor(t, v)
		}
		check := func(list map[string][]string, least float64) {
			for text, on := range list {
				for _, surface := range on {
					layers, ok := surfaces[surface]
					if !ok {
						t.Fatalf("no background %q", surface)
					}
					for _, desktop := range []string{"bg-desktop-from", "bg-desktop-to"} {
						b := at(desktop)
						for _, l := range layers {
							b = at(l).over(b)
						}
						if c := contrast(at(text), b); c < least {
							t.Errorf("%s: --%s on %s: %.2f:1, less than %.1f:1", theme, text, surface, c, least)
						}
					}
				}
			}
		}
		check(pairs, 4.5)
		check(shapes, 3)
	}
	for _, m := range regexp.MustCompile(`[ {;]color: ([^;]+);`).FindAllStringSubmatch(css, -1) {
		name := strings.TrimSuffix(strings.TrimPrefix(m[1], "var(--"), ")")
		if _, ok := pairs[name]; !ok && m[1] != "inherit" {
			t.Errorf("the text color %s is not among the pairs", m[1])
		}
	}
}

// Requirements: 005/FR-008
func TestTokensAreThoseOfTheReference(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/design/ui-reference.md")
	if err != nil {
		t.Fatal(err)
	}
	light, dark, ok := strings.Cut(string(raw), "### Color (dark theme)")
	if !ok {
		t.Fatal("no dark theme in the reference")
	}
	_, light, _ = strings.Cut(light, "### Color (light theme)")
	dark, _, _ = strings.Cut(dark, "### Typography")
	_, themes := tokens(t)
	quoted := regexp.MustCompile("`([^`]+)`")
	for i, text := range []string{light, dark} {
		want := map[string]string{"on-primary": "#FFFFFF"}
		for line := range strings.Lines(text) {
			cells := strings.Split(line, "|")
			if len(cells) < 4 || !strings.Contains(cells[1], "`--") {
				continue
			}
			names, values := quoted.FindAllStringSubmatch(cells[1], -1), quoted.FindAllStringSubmatch(cells[2], -1)
			name := strings.TrimPrefix(names[0][1], "--")
			switch {
			case name == "bg-desktop":
				want["bg-desktop-from"], want["bg-desktop-to"] = values[0][1], values[1][1]
			case strings.HasPrefix(name, "sev-"):
				want[name], want[name+"-text"], want[name+"-tint"] = values[0][1], values[1][1], values[2][1]
			default:
				for k, n := range names {
					want[strings.TrimPrefix(n[1], "--")] = values[k][1]
				}
			}
		}
		if a, b := fmt.Sprint(themes[i]), fmt.Sprint(want); a != b {
			t.Errorf("theme %d:\nstyle sheet %s\nreference   %s", i, a, b)
		}
	}
}
