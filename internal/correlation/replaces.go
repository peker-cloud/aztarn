// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/sip"
)

// replaced is a dialog that the INVITE of a leg takes the place of.
type replaced struct {
	sip.Replaces
	seq  uint32
	done bool
}

// maxReplaces bounds those of a leg; an INVITE has one.
const maxReplaces = 4

// replaces remembers the dialog that a message names.
func (e *Engine) replaces(x *member, m *sip.Message, seq uint32) {
	r, ok := sip.ParseReplaces(m.Get("Replaces"))
	if !ok || len(x.replaces) >= maxReplaces || slices.ContainsFunc(x.replaces, func(o replaced) bool { return o.Replaces == r }) {
		return
	}
	x.replaces = append(x.replaces, replaced{Replaces: r, seq: seq})
	e.waiting[r.CallID] = append(e.waiting[r.CallID], x)
}

// replace links a leg with the one whose dialog it takes over (R-03).
func (e *Engine) replace(x *member, now time.Time) {
	for i := range x.replaces {
		for _, y := range e.byCallID[x.replaces[i].CallID] {
			e.takeOver(x, y, &x.replaces[i], now)
		}
	}
	// The dialog that others named may be this one.
	for _, y := range slices.Clone(e.waiting[x.CallID]) {
		for i := range y.replaces {
			if y.replaces[i].CallID == x.CallID {
				e.takeOver(y, x, &y.replaces[i], now)
			}
		}
	}
}

func (e *Engine) takeOver(x, y *member, r *replaced, now time.Time) {
	if r.done || x == y || !slices.ContainsFunc(y.Dialogs, func(t Tags) bool {
		return t.From == r.FromTag && t.To == r.ToTag || t.From == r.ToTag && t.To == r.FromTag
	}) {
		return
	}
	r.done = true
	e.join(x, y.ref(), Evidence{Method: ByReplaces, Message: r.seq, CallID: r.CallID}, 0, true, now)
	if !slices.ContainsFunc(x.replaces, func(r replaced) bool { return !r.done }) {
		e.unwait(x)
	}
}

func (e *Engine) unwait(x *member) {
	for _, r := range x.replaces {
		list := slices.DeleteFunc(e.waiting[r.CallID], func(m *member) bool { return m == x })
		if len(list) == 0 {
			delete(e.waiting, r.CallID)
		} else {
			e.waiting[r.CallID] = list
		}
	}
}
