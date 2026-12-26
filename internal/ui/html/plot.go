// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import "strconv"

// Shapes of a chart. Their places and sizes are numbers, in the units of its
// Plot; their colors are in the style sheet.

// Plot is a drawing that takes the width it gets, w by h units. It needs
// AriaLabel, and a table with the same values beside it.
func Plot(w, h float64, p ...Part) Node {
	return el("svg", append([]Part{
		Attr{name: "viewBox", value: Data("0 0 " + number(w) + " " + number(h))}, Attr{name: "preserveAspectRatio", value: Text{data: "none"}}, Role("img"),
	}, p...))
}

// Rect is a bar.
func Rect(x, y, w, h float64, p ...Part) Node {
	size := func(name string, v float64) Part { return Attr{name: name, value: Data(number(v))} }
	return el("rect", append([]Part{size("x", x), size("y", y), size("width", w), size("height", h)}, p...))
}

// Tip is shown while the pointer is over a shape.
func Tip(t Text) Node { return el("title", []Part{t}) }

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 32) }

// Trace is a line through points, each with its x and its y.
func Trace(points [][2]float64, p ...Part) Node {
	var b []byte
	for i, at := range points {
		if i > 0 {
			b = append(b, ' ')
		}
		b = append(append(append(b, number(at[0])...), ','), number(at[1])...)
	}
	return el("polyline", append([]Part{Attr{name: "points", value: Data(string(b))}}, p...))
}
