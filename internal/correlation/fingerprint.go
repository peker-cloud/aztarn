// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"cmp"
	"net/netip"
	"slices"
	"time"
)

const (
	// maxApart is how far apart equal payloads can be seen in two legs.
	maxApart = 5 * time.Second
	// maxPayloads bounds the payloads of a fingerprint that are compared.
	maxPayloads = 64
	// maxNeighbours bounds the legs that are looked at to say why a leg has
	// no link.
	maxNeighbours = 1024
)

// SetNode keeps the addresses of a node: audio that enters by one of them
// and leaves by another goes through one host.
func (e *Engine) SetNode(node string, addresses []netip.Addr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hosts.setNode(node, addresses)
}

// hear compares the fingerprints that arrived with those of the last seconds.
func (e *Engine) hear(x *member, list []Print, now time.Time) {
	if len(list) == 0 || !e.on(ByFingerprint) {
		return
	}
	e.prints.expire(now)
	for i := range list {
		p := &print{Print: list[i], of: x, at: now.UnixNano()}
		// A payload equal to the one before it is silence, or as good as it.
		p.Hashes = slices.Compact(slices.Clone(p.Hashes))
		p.Hashes = p.Hashes[:min(len(p.Hashes), maxPayloads)]
		if p.First == 0 {
			p.First = p.at
		}
		x.heard = max(x.heard, len(p.Hashes))
		x.leftOut = x.leftOut || p.NotLookedAt > 0
		if len(p.Hashes) < e.o.Settings.Fingerprint.Minimum {
			continue
		}
		for _, o := range e.prints.candidates(p, e.o.Settings.Fingerprint.Minimum) {
			if k := e.pair(p, o); k != nil {
				p.pairs, o.pairs = append(p.pairs, k), append(o.pairs, k)
			}
		}
		e.prints.add(p)
		e.settle(p, now)
	}
}

// pair compares two fingerprints: nil when they are not the audio of two
// legs through one host.
func (e *Engine) pair(p, o *print) *pair {
	if o.of == p.of || o.of.CallID == p.of.CallID || o.InProgress && p.InProgress {
		return nil
	}
	in, out := p, o
	host, ok := e.hosts.one(in.Dst.Addr(), out.Src.Addr())
	if !ok {
		in, out = o, p
		if host, ok = e.hosts.one(in.Dst.Addr(), out.Src.Addr()); !ok {
			return nil
		}
	}
	apart := time.Duration(out.First - in.First)
	if apart.Abs() > maxApart {
		if in.Node != out.Node && (in.Uncorrected || out.Uncorrected) {
			in.of.reasons[ByFingerprint], out.of.reasons[ByFingerprint] = Clock, Clock
		}
		return nil
	}
	k := &pair{in: in, out: out, host: host, inProgress: in.InProgress || out.InProgress}
	var together bool
	k.equal, k.compared, together = align(in.Hashes, out.Hashes)
	if s := &e.o.Settings.Fingerprint; k.equal < s.Minimum || k.equal*100 < s.Threshold*k.compared {
		return nil
	}
	if together { // else the time of the first equal payload is not known
		k.delay = new(apart.Milliseconds())
	}
	return k
}

// align counts the payloads that are equal, in the same order, and those of
// the stretch that both lists cover. together tells whether both lists begin
// with the same audio.
func align(a, b []uint64) (equal, compared int, together bool) {
	var most [maxPayloads + 1][maxPayloads + 1]uint8 // of a[i:] and b[j:]
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				most[i][j] = most[i+1][j+1] + 1
			} else {
				most[i][j] = max(most[i+1][j], most[i][j+1])
			}
		}
	}
	if equal = int(most[0][0]); equal == 0 {
		return 0, 0, false
	}
	var first, last [2]int
	for i, j, n := 0, 0, 0; n < equal; {
		switch {
		case a[i] == b[j]:
			if last = [2]int{i, j}; n == 0 {
				first = last
			}
			i, j, n = i+1, j+1, n+1
		case most[i+1][j] >= most[i][j+1]:
			i++
		default:
			j++
		}
	}
	before := min(first[0], first[1])
	between := max(last[0]-first[0], last[1]-first[1]) + 1
	after := min(len(a)-1-last[0], len(b)-1-last[1])
	return equal, before + between + after, first[0] == first[1]
}

// settle links the legs of the pairs that a new fingerprint has, or takes
// back what it makes doubtful: the same audio in more than one pair, such as
// a recording that several calls hear (FR-005).
func (e *Engine) settle(p *print, now time.Time) {
	touched := []*print{p}
	for _, k := range p.pairs {
		touched = append(touched, k.other(p))
	}
	var pairs []*pair
	for _, t := range touched {
		for _, k := range t.pairs {
			if !slices.Contains(pairs, k) {
				pairs = append(pairs, k)
			}
		}
	}
	slices.SortStableFunc(pairs, func(a, b *pair) int { return cmp.Compare(b.percent(), a.percent()) })
	sure := map[[2]ID]bool{}
	for _, k := range pairs {
		if e.best(k, k.in) && e.best(k, k.out) {
			sure[k.legs()] = true
			e.heard(k, now)
		}
	}
	for _, k := range pairs {
		if sure[k.legs()] {
			continue
		}
		for _, x := range []*member{k.in.of, k.out.of} {
			x.reasons[ByFingerprint] = Ambiguous
		}
		if l := k.in.of.link(k.out.of.ID); l != nil && l.State == Automatic && len(l.Evidence) == 1 && l.Method() == ByFingerprint {
			e.withdraw(l, Ambiguous)
		}
	}
}

func (p *pair) legs() [2]ID {
	a, b := p.in.of.ref(), p.out.of.ref()
	if b.Before(a) {
		a, b = b, a
	}
	return [2]ID{a.ID, b.ID}
}

// best tells whether a pair is the clear best one of a stream: no other leg
// is within the margin, unless it is known to belong to the same call.
func (e *Engine) best(k *pair, p *print) bool {
	other := k.other(p).of
	for _, o := range p.pairs {
		rival := o.other(p).of
		if rival == other || (o.in == p) != (k.in == p) || o.percent() < k.percent()-e.o.Settings.Fingerprint.Margin {
			continue
		}
		if l := rival.link(other.ID); l != nil && l.State.Joins() && l.Confidence == 0 {
			continue
		}
		return false
	}
	return true
}

// heard links the two legs of a pair.
func (e *Engine) heard(k *pair, now time.Time) {
	x, y := k.in, k.out
	if y.of.ref().Before(x.of.ref()) {
		x, y = y, x
	}
	e.join(y.of, x.of.ref(), Evidence{
		Method: ByFingerprint, Host: k.host, Nodes: []string{x.Node, y.Node}, Equal: k.equal, Compared: k.compared, DelayMS: k.delay, InProgress: k.inProgress,
	}, k.percent(), false, now)
}

// unheard says why no audio could be compared, or nothing when it could.
func (e *Engine) unheard(x *member) Reason {
	plain := slices.ContainsFunc(x.Flows, func(f Flow) bool { return !f.Encrypted })
	switch {
	case len(x.Flows) == 0:
		return NoMedia
	case !plain:
		return Encrypted
	case x.heard > 0 && x.heard < e.o.Settings.Fingerprint.Minimum:
		return Silence
	case x.leftOut:
		return Limit
	case x.heard == 0:
		return NoCommonNode
	}
	why, n := NoCommonNode, 0
	for _, f := range x.Flows {
		if f.Encrypted {
			continue
		}
		for side, at := range [2]netip.Addr{f.Dst.Addr(), f.Src.Addr()} {
			for _, a := range e.hosts.all(at) {
				for y := range e.hosts.legs[a] {
					if n++; n > maxNeighbours {
						return "" // so many that some were surely compared
					}
					if y.CallID == x.CallID || !x.during(y) {
						continue
					}
					for _, g := range y.Flows {
						if [2]netip.Addr{g.Src.Addr(), g.Dst.Addr()}[side] != a {
							continue
						}
						switch {
						case g.Encrypted:
							if why == NoCommonNode {
								why = Encrypted
							}
						case f.Codec != "" && g.Codec != "" && f.Codec != g.Codec:
							why = Transcoded
						default:
							return ""
						}
					}
				}
			}
		}
	}
	return why
}

// during tells whether two legs were in progress at the same time.
func (m *member) during(o *member) bool {
	return (o.End == 0 || o.End >= m.Start) && (m.End == 0 || m.End >= o.Start)
}
