// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/ladder"
)

// Ladder renders the hops of an assembly result (contracts/golden-case.md,
// expected/assembly.yaml) as a text ladder: time, source → destination,
// message, and a marker for corrected timestamps. Stages that produce
// assembly results use it as their Render function.
func Ladder(n Node) string {
	root, ok := n.(*Map)
	if !ok {
		return Text(n)
	}
	calls, _ := root.Get("calls").(List)
	var b strings.Builder
	for _, c := range calls {
		cm, ok := c.(*Map)
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "call %s\n", Text(cm.Get("call_key")))
		hops, _ := cm.Get("hops").(List)
		for _, h := range hops {
			hm, ok := h.(*Map)
			if !ok {
				continue
			}
			l := ladder.Line{At: Text(hm.Get("t_us")), Src: Text(hm.Get("src")), Dst: Text(hm.Get("dst")), Message: Text(hm.Get("message"))}
			if corr, ok := hm.Get("correction").(*Map); ok {
				l.OffsetUS = Text(corr.Get("offset_us"))
			}
			l.Write(&b)
		}
	}
	return b.String()
}

// SideBySide lays out two renderings in columns, marking differing lines.
func SideBySide(nameA, a, nameB, b string) string {
	la, lb := splitLines(a), splitLines(b)
	width := utf8.RuneCountInString(nameA)
	for _, l := range la {
		width = max(width, utf8.RuneCountInString(l))
	}
	var out strings.Builder
	pad := func(s string) string { return s + strings.Repeat(" ", width-utf8.RuneCountInString(s)) }
	fmt.Fprintf(&out, "  %s | %s\n", pad(nameA), nameB)
	for i := range max(len(la), len(lb)) {
		var x, y string
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		mark := " "
		if x != y {
			mark = "!"
		}
		fmt.Fprintf(&out, "%s %s | %s\n", mark, pad(x), y)
	}
	return out.String()
}
