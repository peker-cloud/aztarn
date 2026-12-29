// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

// NodeFact is what the collector knows of a node.
type NodeFact struct {
	ID       string
	Revoked  bool
	LastData time.Time // zero: nothing since the collector started
	Offset   *float64  // of its clock, ms, with its sign
	Drops    *uint64   // packets, as a counter; nil when it does not tell
}

// PartFact is a part of Aztarn or a service that it uses. Answers is nil
// while that is not known.
type PartFact struct {
	Name    string
	Answers *bool
}

// AlteredFact is a record that was found altered.
type AlteredFact struct {
	Name string
	At   time.Time
}

// Facts are what the collector knows of itself at a moment (R-05). What is nil
// is not in use.
type Facts struct {
	Nodes        []NodeFact
	Drops        uint64   // messages and calls, as a counter
	Queue        *float64 // percent
	Unavailable  *bool    // the storage does not take writes
	Paused       *bool    // by the limit of the disk
	Free         *float64 // percent of the disk
	Maintenance  *bool    // it failed, or is overdue
	Archive      *int     // days that were not archived
	NotLooked    bool     // Maintenance and Archive are not known since the start
	Certificate  *CertificateFact
	Platforms    []PartFact
	Providers    []PartFact
	Destinations []PartFact
	Altered      []AlteredFact
}

// CertificateFact is that of the API.
type CertificateFact struct {
	NotAfter time.Time
	Usable   bool
}

const (
	// waitNodes is how long after a start the nodes have to come back, beside
	// the limit of the rule (R-03).
	waitNodes = 2 * time.Minute
	// lastingAltered is how long an alert lasts whose condition has no state.
	lastingAltered = time.Hour
)

// counter remembers what a counter was, to tell whether it grew in a window.
type counter struct {
	last uint64
	grew time.Duration // when it did last, or never
	by   uint64
}

// see returns how much it grew in the window.
func (c *counter) see(n uint64, at, window time.Duration) uint64 {
	switch {
	case n > c.last:
		if c.grew == never {
			c.by = 0
		}
		c.by += n - c.last
		c.grew = at
	case n < c.last: // it began again
		if n > 0 {
			c.by, c.grew = n, at
		}
	}
	c.last = n
	if c.grew != never && at-c.grew >= window {
		c.grew, c.by = never, 0
	}
	return c.by
}

func (r *rule) grew(name string, n uint64, at time.Duration) uint64 {
	c := r.counters[name]
	if c == nil { // what it was before the rule says nothing of now
		c = &counter{last: n, grew: never}
		r.counters[name] = c
	}
	return c.see(n, at, r.def.WindowTime())
}

// conditions reads the objects of a rule about the state of Aztarn.
func (e *Engine) conditions(r *rule, now time.Time, at time.Duration) (out []reading) {
	f := e.facts
	if f == nil {
		r.state = StateNotApplicable
		return nil
	}
	t := definitions.TypeOf(r.def.Type)
	limit := r.def.LimitInUse()
	add := func(name string, holds, known bool, value *float64) {
		rd := reading{name: name, known: known, crosses: [2]bool{holds}}
		if value != nil {
			rd.value = &Value{Value: *value, Unit: t.Unit, At: now.UTC()}
		}
		out = append(out, rd)
	}
	none := func() []reading {
		r.state = StateNotApplicable
		return nil
	}
	flag := func(b *bool) []reading {
		if b == nil {
			return none()
		}
		add("", *b, true, nil)
		return out
	}
	parts := func(list []PartFact) []reading {
		if len(list) == 0 {
			return none()
		}
		for _, p := range list {
			add(p.Name, p.Answers != nil && !*p.Answers, p.Answers != nil, nil)
		}
		return out
	}
	switch r.def.Type {
	case definitions.AlertNodeSilent, definitions.AlertClockOffset, definitions.AlertAgentDrops:
		if len(f.Nodes) == 0 && len(r.objects) == 0 {
			return none()
		}
		e.nodeConditions(r, now, at, limit, add)
		return out
	case definitions.AlertCollectorDrops:
		n := float64(r.grew("", f.Drops, at))
		add("", n > 0, true, &n)
	case definitions.AlertWriteQueue:
		if f.Queue == nil {
			return none()
		}
		add("", *f.Queue > limit, true, f.Queue)
	case definitions.AlertStorageUnavailable:
		return flag(f.Unavailable)
	case definitions.AlertStoragePaused:
		return flag(f.Paused)
	case definitions.AlertDiskSpace:
		if f.Free == nil {
			return none()
		}
		add("", *f.Free < limit, true, f.Free)
	case definitions.AlertMaintenance:
		if f.NotLooked {
			add("", false, false, nil)
			return out
		}
		return flag(f.Maintenance)
	case definitions.AlertArchive:
		if f.NotLooked {
			add("", false, false, nil)
			return out
		}
		if f.Archive == nil {
			return none()
		}
		n := float64(*f.Archive)
		add("", n > 0, true, &n)
	case definitions.AlertCertificate:
		if f.Certificate == nil {
			return none()
		}
		left := max(f.Certificate.NotAfter.Sub(now), 0).Seconds()
		if !f.Certificate.Usable {
			left = 0
		}
		add("", left < limit, true, &left)
	case definitions.AlertPlatform:
		return parts(f.Platforms)
	case definitions.AlertProvider:
		return parts(f.Providers)
	case definitions.AlertDestinationSilent:
		return parts(f.Destinations)
	case definitions.AlertRecordAltered:
		for _, x := range f.Altered {
			if now.Sub(x.At) >= lastingAltered && r.objects[x.Name] == nil {
				continue
			}
			add(x.Name, now.Sub(x.At) < lastingAltered, true, nil)
			out[len(out)-1].expires = true
		}
		for name, st := range r.objects { // one from before a restart
			if st.alert != nil && !has(out, name) {
				add(name, now.Sub(st.alert.StartedAt) < lastingAltered, true, nil)
				out[len(out)-1].expires = true
			}
		}
	}
	return out
}

func has(list []reading, name string) bool {
	for i := range list {
		if list[i].name == name {
			return true
		}
	}
	return false
}

func (e *Engine) nodeConditions(r *rule, now time.Time, at time.Duration, limit float64, add func(string, bool, bool, *float64)) {
	names := map[string]bool{}
	for _, n := range r.def.Limits.Nodes {
		names[n] = true
	}
	for _, n := range r.def.Parameters.LeaveOut {
		names[n] = false
	}
	wanted := func(n string) bool {
		in, listed := names[n]
		return in || !listed && len(r.def.Limits.Nodes) == 0
	}
	for i := range e.facts.Nodes {
		n := &e.facts.Nodes[i]
		if n.Revoked || !wanted(n.ID) {
			continue
		}
		switch r.def.Type {
		case definitions.AlertNodeSilent:
			last := n.LastData
			if last.IsZero() || last.Before(e.begin) {
				last = e.begin
			}
			silent := max(now.Sub(last), 0).Seconds()
			// After a start they get their limit and a time to come back.
			known := silent <= limit || at >= time.Duration(limit*float64(time.Second))+waitNodes
			add(n.ID, silent > limit, known, &silent)
		case definitions.AlertClockOffset:
			if n.Offset == nil {
				add(n.ID, false, false, nil)
				continue
			}
			v := max(*n.Offset, -*n.Offset)
			add(n.ID, v > limit, true, &v)
		case definitions.AlertAgentDrops:
			if n.Drops == nil {
				continue // a source without an agent does not count them
			}
			v := float64(r.grew(n.ID, *n.Drops, at))
			add(n.ID, v > 0, true, &v)
		}
	}
	// A source that was silent before a restart, and still is, is not in the
	// list until it sends something.
	for name, st := range r.objects {
		if _, ok := e.nodes[name]; !ok && st.alert != nil && wanted(name) {
			add(name, true, r.def.Type == definitions.AlertNodeSilent && at >= waitNodes, nil)
		}
	}
}

// conditionLink leads to the node or the state that an alert is about.
func conditionLink(a *Alert) Link {
	if a.Object.Kind == definitions.ByNode {
		return Link{Kind: LinkNode, Node: a.Object.Name}
	}
	return Link{Kind: LinkState}
}
