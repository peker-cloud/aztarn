// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package numbers

import (
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

// maxDigits is the longest number that is stored.
const maxDigits = 64

// Rules write the numbers of the calls in one form. They never change.
type Rules struct {
	general  []definitions.NumberRule
	trunks   map[string][]definitions.NumberRule
	groups   map[string]string // by prefix
	prefixes []int             // their lengths, the longest first
}

// Compile prepares the rules and destination groups of a valid document.
func Compile(d *definitions.Document) *Rules {
	r := &Rules{general: d.Numbers, trunks: map[string][]definitions.NumberRule{}, groups: map[string]string{}}
	for i := range d.Trunks {
		if t := &d.Trunks[i]; len(t.Numbers) > 0 {
			r.trunks[t.Name] = t.Numbers
		}
	}
	for i := range d.Destinations {
		for _, p := range d.Destinations[i].Prefixes {
			r.groups[p] = d.Destinations[i].Name
			if !slices.Contains(r.prefixes, len(p)) {
				r.prefixes = append(r.prefixes, len(p))
			}
		}
	}
	slices.SortFunc(r.prefixes, func(a, b int) int { return b - a })
	return r
}

// Normalize writes the digits of a side of a call as the first rule that
// matches says: those of the incoming trunk, those of the outgoing one, and
// then the general ones. Without a match they stay as they are.
func (r *Rules) Normalize(side, digits, in, out string) string {
	for _, list := range [][]definitions.NumberRule{r.trunks[in], r.trunks[out], r.general} {
		for i := range list {
			if to, ok := apply(&list[i], side, digits); ok {
				return to
			}
		}
	}
	return digits
}

// Written returns the other form that the general rules give to the digits of
// a side, and false when it is the same one.
func (r *Rules) Written(side, digits string) (string, bool) {
	to := r.Normalize(side, digits, "", "")
	return to, to != digits
}

func apply(x *definitions.NumberRule, side, digits string) (string, bool) {
	if x.Side != definitions.SideBoth && x.Side != side || !strings.HasPrefix(digits, x.Prefix) || len(digits) < x.MinLength || x.MaxLength > 0 && len(digits) > x.MaxLength {
		return "", false
	}
	// A rule never leaves a number without digits, or with too many.
	if n := len(digits) - x.Remove + len(x.Add); len(digits) < x.Remove || n == 0 || n > maxDigits {
		return "", false
	}
	return x.Add + digits[x.Remove:], true
}

// Destination returns the group of a called number, in the form that
// Normalize gave it: that of the longest prefix. It is empty without one.
func (r *Rules) Destination(callee string) string {
	for _, n := range r.prefixes {
		if len(callee) >= n {
			if g, ok := r.groups[callee[:n]]; ok {
				return g
			}
		}
	}
	return ""
}
