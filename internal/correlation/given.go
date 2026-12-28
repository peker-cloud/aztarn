// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// Given is what another system says: the calls with these Call-IDs belong to
// one call.
type Given struct {
	Method  Method // ByPlatform or ByExternal
	Source  string // the name of who says it
	Basis   string // of ByPlatform: Linkedid or Bridge
	Key     string // a later one of the source with the same key takes its place; empty: none does
	At      time.Time
	CallIDs []string // at least two different ones
}

// What joins the channels of a platform.
const (
	Linkedid = "linkedid"
	Bridge   = "bridge"
)

// MaxGiven bounds, for each method, what waits for calls that are not known.
const MaxGiven = 10_000

// Wait is a Given of which a call is not in memory. A pair is looked for in
// the storage too, and waits from then on.
type Wait struct {
	Given
	until  int64
	stored map[string]Ref // calls that are not in memory any more
	linked bool
	over   bool
}

type givenKey struct{ source, key string }

// GivenCount is what a platform gave since the start.
type GivenCount struct{ Linked, Unmatched uint64 }

// Sender is who sent pairs since the start.
type Sender struct {
	Name        string
	First, Last time.Time
	GivenCount
}

// maxSenders bounds the names; each one is that of a token.
const maxSenders = 100

type givens struct {
	byCallID map[string][]*Wait
	byKey    map[givenKey]*Wait
	lists    map[Method][]*Wait     // the oldest first
	counts   map[string]*GivenCount // of each platform
	senders  map[string]*Sender

	platforms int  // that are configured
	down      bool // one of them is not connected
}

func (g *givens) empty() {
	g.byCallID, g.byKey, g.lists = map[string][]*Wait{}, map[givenKey]*Wait{}, map[Method][]*Wait{}
	if g.counts == nil {
		g.counts, g.senders = map[string]*GivenCount{}, map[string]*Sender{}
	}
}

func (g *givens) count(source string) *GivenCount {
	c := g.counts[source]
	if c == nil {
		c = &GivenCount{}
		g.counts[source] = c
	}
	return c
}

// SetPlatforms says how many platforms the configuration has, and whether
// one of them is not connected now.
func (e *Engine) SetPlatforms(n int, down bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.given.platforms, e.given.down = n, n > 0 && down
	if !e.given.down {
		return
	}
	for _, x := range e.legs {
		if !x.Closed {
			x.sourceDown = true
		}
	}
}

// PlatformCount returns what a platform gave since the start.
func (e *Engine) PlatformCount(source string) GivenCount {
	e.mu.Lock()
	defer e.mu.Unlock()
	return *e.given.count(source)
}

// Senders returns who sent pairs since the start, by name.
func (e *Engine) Senders() []Sender {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Sender, 0, len(e.given.senders))
	for _, s := range e.given.senders {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b Sender) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// GivenRoom is how many more of a method can wait.
func (e *Engine) GivenRoom(m Method) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return MaxGiven - len(e.given.lists[m])
}

// Give links the calls that are in memory. When some are not, it waits for
// them as long as closed legs are compared, and returns the wait.
func (e *Engine) Give(g *Given, now time.Time) *Wait {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.on(g.Method) {
		e.countGiven(g, "disabled")
		return nil
	}
	x := &Wait{Given: *g, until: now.Add(e.o.Window).UnixNano()}
	if g.Method == ByExternal {
		x.until = math.MaxInt64 // until Searched
		s := e.given.senders[g.Source]
		if s == nil && len(e.given.senders) < maxSenders {
			s = &Sender{Name: g.Source, First: now}
			e.given.senders[g.Source] = s
		}
		if s != nil {
			s.Last = now
		}
	}
	if g.Key != "" {
		k := givenKey{g.Source, g.Key}
		if old := e.given.byKey[k]; old != nil {
			x.linked = old.linked
			e.forget(old)
		}
	}
	missing := e.resolve(x, now)
	if len(missing) == 0 {
		return nil
	}
	list := e.given.lists[g.Method]
	if len(list) >= MaxGiven {
		e.o.Count("collector_correlation_dropped_total", "given")
		e.unmatched(list[0])
	}
	e.given.lists[g.Method] = append(e.given.lists[g.Method], x)
	for _, id := range missing {
		e.given.byCallID[id] = append(e.given.byCallID[id], x)
	}
	if g.Key != "" {
		e.given.byKey[givenKey{g.Source, g.Key}] = x
	}
	return x
}

// Refs returns the calls of a wait that are known, and the Call-IDs of the
// others. over tells that it ended.
func (e *Engine) Refs(x *Wait) (known []Ref, missing []string, over bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if x.over {
		return nil, nil, true
	}
	for _, id := range x.CallIDs {
		if list := e.byCallID[id]; len(list) > 0 {
			known = append(known, list[len(list)-1].ref())
		} else {
			missing = append(missing, id)
		}
	}
	return known, missing, false
}

// Searched says that the storage does not have every call of a pair: from
// now on it waits as long as closed legs are compared.
func (e *Engine) Searched(x *Wait, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	x.until = now.Add(e.o.Window).UnixNano()
}

// Stored says where the storage has a call that something given names, once
// it left the memory.
func (e *Engine) Stored(r Ref, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, x := range slices.Clone(e.given.byCallID[r.CallID]) {
		if x.stored == nil {
			x.stored = map[string]Ref{}
		}
		x.stored[r.CallID] = r
		if len(e.resolve(x, now)) == 0 {
			e.forget(x)
		}
	}
}

// Matched ends the wait of a pair that somebody else linked.
func (e *Engine) Matched(x *Wait) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !x.over {
		e.countLinked(x)
		e.forget(x)
	}
}

// expect links a leg that something given was waiting for.
func (e *Engine) expect(x *member, now time.Time) {
	for _, g := range slices.Clone(e.given.byCallID[x.CallID]) {
		if len(e.resolve(g, now)) == 0 {
			e.forget(g)
		}
	}
}

// resolve joins what is known with the call that started first, and returns
// the Call-IDs that are not known.
func (e *Engine) resolve(g *Wait, now time.Time) (missing []string) {
	var legs []*member
	var refs []Ref
	for _, id := range g.CallIDs {
		if list := e.byCallID[id]; len(list) > 0 {
			legs = append(legs, list[len(list)-1])
			refs = append(refs, list[len(list)-1].ref())
		} else if r, ok := g.stored[id]; ok {
			refs = append(refs, r)
		} else {
			missing = append(missing, id)
		}
	}
	if len(refs) < 2 {
		return missing
	}
	first := refs[0]
	for _, r := range refs[1:] {
		if r.Before(first) {
			first = r
		}
	}
	at := g.At.UTC()
	ev := Evidence{Method: g.Method, Source: g.Source, Basis: g.Basis, At: &at}
	for _, x := range legs {
		if x.ID == first.ID || e.together(x, first.ID, &ev) {
			continue
		}
		if e.join(x, first, ev, 0, false, now) != nil {
			e.countLinked(g)
		}
	}
	if y := e.legs[first.ID]; y != nil {
		for _, r := range refs {
			if e.legs[r.ID] == nil && !e.together(y, r.ID, &ev) && e.join(y, r, ev, 0, false, now) != nil {
				e.countLinked(g)
			}
		}
	}
	return missing
}

// together tells whether a leg reaches another one through links that the
// same source gave.
func (e *Engine) together(x *member, id ID, ev *Evidence) bool {
	seen, todo := map[ID]bool{x.ID: true}, []*member{x}
	for len(todo) > 0 {
		m := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, k := range m.links {
			o := k.Other(m.ID).ID
			if seen[o] || k.State == Withdrawn || !slices.ContainsFunc(k.Evidence, func(o Evidence) bool { return o.same(ev) }) {
				continue
			}
			if o == id {
				return true
			}
			seen[o] = true
			if y := e.legs[o]; y != nil {
				todo = append(todo, y)
			}
		}
	}
	return false
}

func (e *Engine) countLinked(g *Wait) {
	g.linked = true
	e.countGiven(&g.Given, "linked")
}

func (e *Engine) countGiven(g *Given, result string) {
	var c *GivenCount
	if g.Method == ByExternal {
		e.o.Count("collector_pairs_total", result)
		s := e.given.senders[g.Source]
		if s == nil {
			return
		}
		c = &s.GivenCount
	} else {
		c = e.given.count(g.Source)
	}
	switch result {
	case "linked":
		c.Linked++
	case "unmatched":
		c.Unmatched++
	}
}

// forget stops waiting.
func (e *Engine) forget(x *Wait) {
	x.over = true
	for _, id := range x.CallIDs {
		list := slices.DeleteFunc(e.given.byCallID[id], func(o *Wait) bool { return o == x })
		if len(list) == 0 {
			delete(e.given.byCallID, id)
		} else {
			e.given.byCallID[id] = list
		}
	}
	list := e.given.lists[x.Method]
	if i := slices.Index(list, x); i == 0 {
		list[0] = nil
		e.given.lists[x.Method] = list[1:]
	} else if i > 0 {
		e.given.lists[x.Method] = slices.Delete(list, i, i+1)
	}
	if k := (givenKey{x.Source, x.Key}); e.given.byKey[k] == x {
		delete(e.given.byKey, k)
	}
}

func (e *Engine) unmatched(x *Wait) {
	if !x.linked {
		e.countGiven(&x.Given, "unmatched")
	}
	e.forget(x)
}

func (e *Engine) expireGiven(now time.Time) {
	for _, m := range []Method{ByPlatform, ByExternal} {
		for len(e.given.lists[m]) > 0 && e.given.lists[m][0].until <= now.UnixNano() {
			e.unmatched(e.given.lists[m][0])
		}
	}
}
