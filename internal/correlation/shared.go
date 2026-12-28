// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"container/list"
	"slices"
	"strings"
	"time"
)

// When a value of a header identifies nothing (R-02).
const (
	// returnAfter covers messages that arrive late: a value that comes back
	// later than this is that of another call.
	returnAfter = 5 * time.Second
	// valueLife is how long a value is remembered since it was last seen.
	valueLife = 24 * time.Hour
	maxSeen   = 65_536
)

// Why a value was set aside.
const (
	TooMany  = "many_legs" // more legs than a group can have
	Returned = "returned"  // after every leg that had it ended
)

// Value is one that was set aside.
type Value struct {
	Name, Text      string
	Trunk           string // of the leg with which it was noticed; empty without one
	Reason          string
	Since, LastSeen time.Time
	First           Ref // every link of the value leads to it
}

// value is one that was seen.
type value struct {
	name, text string
	first      Ref
	message    uint32 // of the first leg
	legs, open int
	lastEnd    int64
	lastSeen   time.Time
	at         *list.Element

	reason string // set aside
	trunk  string
	since  time.Time
}

func (v *value) shared() Value {
	return Value{Name: v.name, Text: v.text, Trunk: v.trunk, Reason: v.reason, Since: v.since, LastSeen: v.lastSeen, First: v.first}
}

func (v *value) key() string { return strings.ToLower(v.name) + "\x00" + v.text }

// values are those seen, the one seen last in front.
type values struct {
	byKey map[string]*value
	order *list.List
	bytes int64
	aside int
}

func newValues() values { return values{byKey: map[string]*value{}, order: list.New()} }

func (s *values) has(name, text string) bool {
	return s.byKey[(&value{name: name, text: text}).key()] != nil
}

func (s *values) get(name, text string, now time.Time) *value {
	v := &value{name: name, text: text}
	if known := s.byKey[v.key()]; known != nil {
		known.lastSeen = now
		s.order.MoveToFront(known.at)
		return known
	}
	if len(s.byKey) >= maxSeen {
		s.forget(s.order.Back().Value.(*value))
	}
	v.lastSeen, v.at = now, s.order.PushFront(v)
	s.byKey[v.key()] = v
	s.bytes += v.size()
	return v
}

func (v *value) size() int64 { return int64(valueSize + 2*len(v.text)) }

func (s *values) forget(v *value) {
	delete(s.byKey, v.key())
	s.order.Remove(v.at)
	s.bytes -= v.size()
	if v.reason != "" {
		s.aside--
	}
}

func (s *values) expire(now time.Time) {
	for b := s.order.Back(); b != nil && now.Sub(b.Value.(*value).lastSeen) >= valueLife; b = s.order.Back() {
		s.forget(b.Value.(*value))
	}
}

// discard forgets a leg that nobody stores: the next one is the first.
func (s *values) discard(x *member) {
	for _, v := range x.values {
		v.legs--
		if !x.ended {
			v.open--
		}
		if v.first.ID == x.ID {
			v.first = Ref{}
		}
	}
}

// setAside stops the use of a value and withdraws the links that it made.
// Those of legs that left the memory are found through its first leg.
func (e *Engine) setAside(v *value, by *member, reason string, now time.Time) {
	v.reason, v.trunk, v.since = reason, by.Trunk, now
	if y := e.legs[v.first.ID]; y != nil {
		v.first = y.ref()
	}
	e.values.aside++
	ev := Evidence{Method: ByHeader, Name: v.name, Value: v.text}
	for _, x := range e.legs {
		if slices.Contains(x.values, v) {
			x.reasons[ByHeader] = SharedValue
		}
		for _, k := range x.links {
			if k.side(x.ID) == 1 && e.legs[k.A.ID] != nil {
				continue // it is looked at from the other side
			}
			if i := slices.IndexFunc(k.Evidence, func(o Evidence) bool { return o.same(&ev) }); i >= 0 {
				e.doubt(k, i)
			}
		}
	}
	e.changes = append(e.changes, Change{Kind: SetAside, Value: v.shared()})
}

// doubt takes a piece of evidence from a link. Without any other the link is
// withdrawn, unless a person confirmed it.
func (e *Engine) doubt(k *link, i int) {
	if len(k.Evidence) == 1 {
		if k.State == Automatic {
			e.withdraw(k, SharedValue)
		}
		return
	}
	k.Evidence = slices.Delete(slices.Clone(k.Evidence), i, i+1)
	e.rows(k)
}

// SetAside lists the values that are not used, the last one that was noticed
// first.
func (e *Engine) SetAside() (out []Value) {
	e.mu.Lock()
	for _, v := range e.values.byKey {
		if v.reason != "" {
			out = append(out, v.shared())
		}
	}
	e.mu.Unlock()
	slices.SortFunc(out, func(a, b Value) int {
		if c := b.Since.Compare(a.Since); c != 0 {
			return c
		}
		return strings.Compare(a.Name+a.Text, b.Name+b.Text)
	})
	return out
}
