// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package html

import "github.com/peker-cloud/aztarn/internal/i18n"

// Tree is a node as data for a script, which makes the elements itself: a
// text, or a list with the name, the attributes and what is inside. Scripts
// do not write markup (005 FR-004). Texts are as they are read on a page. It
// panics with an icon, which a script takes from elsewhere.
func Tree(l i18n.Localizer, n Node) []any {
	switch x := n.(type) {
	case nil:
		return nil
	case Text:
		return []any{visible(x.In(l))}
	case group:
		out := []any{}
		for _, y := range x {
			out = append(out, Tree(l, y)...)
		}
		return out
	case *element:
		attrs := map[string]string{}
		for _, a := range x.attrs {
			attrs[a.name] = visible(a.value.In(l))
		}
		return []any{append([]any{x.name, attrs}, Tree(l, group(x.children))...)}
	}
	panic("html: only texts and elements are in a tree")
}
