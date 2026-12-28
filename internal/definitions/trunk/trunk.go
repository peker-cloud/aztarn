// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trunk

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// Matcher knows the trunks of a document. It never changes.
type Matcher struct {
	trunks   []one
	lengths  [2][]int // of the networks of IPv4 and IPv6, the longest first
	networks map[netip.Prefix][]match
}

type one struct {
	name     string
	priority int
}

type match struct {
	trunk, bits   int
	ports         [][2]uint16
	nodes         []string
	header        string
	equal, prefix string
}

// Compile prepares the trunks of a valid document. Those that are off match
// nothing.
func Compile(d *definitions.Document) *Matcher {
	m := &Matcher{networks: map[netip.Prefix][]match{}}
	for i := range d.Trunks {
		t := &d.Trunks[i]
		if t.Enabled != nil && !*t.Enabled {
			continue
		}
		x := one{t.Name, definitions.DefaultPriority}
		if t.Priority != nil {
			x.priority = *t.Priority
		}
		m.trunks = append(m.trunks, x)
		for j := range t.Matches {
			p, err := definitions.ParseNetwork(t.Matches[j].Network)
			if err != nil {
				continue // the document was validated
			}
			y := match{trunk: len(m.trunks) - 1, bits: p.Bits(), nodes: t.Matches[j].Nodes}
			for _, s := range t.Matches[j].Ports {
				if a, b, err := definitions.ParsePorts(s); err == nil {
					y.ports = append(y.ports, [2]uint16{a, b})
				}
			}
			if h := t.Matches[j].Header; h != nil {
				y.header, y.equal, y.prefix = h.Name, h.Equals, h.Prefix
			}
			m.networks[p] = append(m.networks[p], y)
			if l := &m.lengths[family(p.Addr())]; !slices.Contains(*l, p.Bits()) {
				*l = append(*l, p.Bits())
			}
		}
	}
	for i := range m.lengths {
		slices.SortFunc(m.lengths[i], func(a, b int) int { return b - a })
	}
	return m
}

func family(a netip.Addr) int {
	if a.Is4() {
		return 0
	}
	return 1
}

// Empty tells that there is no trunk to look for.
func (m *Matcher) Empty() bool { return len(m.trunks) == 0 }

// Hop is an INVITE between two addresses, as the nodes that captured it saw
// it.
type Hop struct {
	Src, Dst netip.AddrPort
	Nodes    []string
	Answered bool   // its branch was answered
	Raw      []byte // nil when it is not at hand: no header matches then
}

// Find returns the trunks of a call from its initial INVITE, whose hops are
// in causal order: the incoming one is that of the first sender that matches,
// and the outgoing one that of the destination that answered or, when nobody
// did, was tried last. Without a trunk a name is empty.
func (m *Matcher) Find(hops []Hop) (in, out string) {
	if m.Empty() {
		return "", ""
	}
	first := func(l []string) string {
		if len(l) == 0 {
			return ""
		}
		return l[0]
	}
	a, b := m.find(hops, true)
	return first(a), first(b)
}

// FindAll is Find with every trunk that matches the deciding addresses, the
// one that wins first.
func (m *Matcher) FindAll(hops []Hop) (in, out []string) { return m.find(hops, false) }

func (m *Matcher) find(hops []Hop, one bool) (in, out []string) {
	answered := false
	for i := range hops {
		answered = answered || hops[i].Answered
		if len(in) == 0 {
			in = m.match(hops[i].Src, &hops[i], one)
		}
	}
	for i := len(hops) - 1; i >= 0 && len(out) == 0; i-- {
		if hops[i].Answered == answered {
			out = m.match(hops[i].Dst, &hops[i], one)
		}
	}
	return in, out
}

// match returns the names of the trunks with an address, by priority, then by
// the length of the network, then by name: the order of the document does not
// matter.
func (m *Matcher) match(at netip.AddrPort, h *Hop, one bool) (names []string) {
	a := at.Addr().Unmap().WithZone("")
	if !a.IsValid() {
		return nil
	}
	var found []*match
	for _, bits := range m.lengths[family(a)] {
		p, _ := a.Prefix(bits)
		list := m.networks[p]
		for i := range list {
			// A header is only looked at when the trunk would win.
			x := &list[i]
			if one && len(found) > 0 && m.compare(x, found[0]) >= 0 || !x.at(at.Port(), h.Nodes) || x.header != "" && !x.inHeader(h.Raw) {
				continue
			}
			if one {
				found = append(found[:0], x)
			} else {
				found = append(found, x)
			}
		}
	}
	slices.SortFunc(found, m.compare)
	for _, x := range found {
		if name := m.trunks[x.trunk].name; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// compare is negative when x wins over y.
func (m *Matcher) compare(x, y *match) int {
	s, t := &m.trunks[x.trunk], &m.trunks[y.trunk]
	return cmp.Or(t.priority-s.priority, y.bits-x.bits, strings.Compare(s.name, t.name))
}

func (x *match) at(port uint16, nodes []string) bool {
	return (len(x.ports) == 0 || slices.ContainsFunc(x.ports, func(p [2]uint16) bool { return port >= p[0] && port <= p[1] })) &&
		(len(x.nodes) == 0 || slices.ContainsFunc(nodes, func(n string) bool { return slices.Contains(x.nodes, n) }))
}

var messages = sync.Pool{New: func() any { return new(sip.Message) }}

func (x *match) inHeader(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	p := messages.Get().(*sip.Message)
	defer func() {
		*p = sip.Message{} // it does not keep the message
		messages.Put(p)
	}()
	if _, err := sip.Parse(raw, p, sip.Limits{MaxMessageBytes: len(raw) + 1}, false); err != nil {
		return false
	}
	return slices.ContainsFunc(p.All(x.header), func(v []byte) bool {
		s := strings.Join(strings.Fields(string(v)), " ") // a folded header is one line
		if x.equal != "" {
			return s == x.equal
		}
		return strings.HasPrefix(s, x.prefix)
	})
}

// NeedsHeader tells whether the trunk of an address can depend on a header.
func (m *Matcher) NeedsHeader(at netip.AddrPort) bool {
	a := at.Addr().Unmap().WithZone("")
	if !a.IsValid() {
		return false
	}
	for _, bits := range m.lengths[family(a)] {
		p, _ := a.Prefix(bits)
		if slices.ContainsFunc(m.networks[p], func(x match) bool { return x.header != "" }) {
			return true
		}
	}
	return false
}

// Knows tells whether an address is in a network of any trunk, whatever the
// ports, nodes and headers of the match.
func (m *Matcher) Knows(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if !a.IsValid() {
		return false
	}
	for _, bits := range m.lengths[family(a)] {
		p, _ := a.Prefix(bits)
		if _, ok := m.networks[p]; ok {
			return true
		}
	}
	return false
}
