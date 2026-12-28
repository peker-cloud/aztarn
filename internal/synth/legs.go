// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package synth

import (
	"fmt"
	"math"
	"math/rand/v2"
	"net/netip"
	"slices"
	"time"
)

// Leg is one side of a call through a server, as a collector would know it
// when it ended. A time that is zero was not observed.
type Leg struct {
	Caller, Callee              string
	Src, Dst                    netip.AddrPort // of the signaling
	Start, Ringing, Answer, End time.Time
	MediaSrc, MediaDst          netip.AddrPort // of the audio; not valid when it was not observed
	Pauses                      []time.Time
}

// LegSet is a labeled set: which legs belong to one call is known.
type LegSet struct {
	Legs  []Leg
	Pairs [][2]int // the leg that enters the server, and the one that leaves it
}

// LegServer is the server that every call of a LegSet goes through.
var LegServer = netip.MustParseAddr("192.0.2.10")

// NewLegSet generates calls through one server that keeps no identifier
// (007 R-19): different delays, several simultaneous calls to one number,
// queues and menus, numbers that the server rewrites, messages that were not
// observed, and calls that the server answers itself. It is the same for the
// same seed. gap is the mean time between arrivals; some bring several calls.
func NewLegSet(seed uint64, pairs int, start time.Time, gap time.Duration) *LegSet {
	g := &legGen{rng: rand.New(rand.NewPCG(seed, 7)), set: &LegSet{}, at: start}
	for len(g.set.Pairs) < pairs {
		g.at = g.at.Add(time.Duration(g.rng.ExpFloat64() * float64(gap)))
		callee := g.number("555")
		n := 1
		if g.chance(0.15) { // several persons call one number at the same moment
			n = 2 + g.rng.IntN(5)
		}
		caller := "" // each one has its number
		if g.chance(0.3) {
			caller = g.number("555") // or they share one, as those of an office
		}
		for range n {
			at := g.at.Add(g.between(0, 1500*time.Millisecond))
			if g.chance(0.15) {
				g.alone(at, caller, callee)
			} else if len(g.set.Pairs) < pairs {
				g.pair(at, caller, callee)
			}
		}
	}
	return g.set
}

type legGen struct {
	rng *rand.Rand
	set *LegSet
	at  time.Time
}

func (g *legGen) chance(p float64) bool { return g.rng.Float64() < p }

func (g *legGen) between(a, b time.Duration) time.Duration {
	return a + time.Duration(g.rng.Int64N(int64(b-a)))
}

func (g *legGen) number(prefix string) string {
	return fmt.Sprintf("%s01%05d", prefix, g.rng.IntN(100_000))
}

// lag is a delay of a server or a network: most are short, and some are not.
func (g *legGen) lag(median time.Duration) time.Duration {
	return time.Duration(float64(median) * math.Exp(g.rng.NormFloat64()*0.8))
}

func (g *legGen) port() uint16 { return uint16(10_000 + 2*g.rng.IntN(10_000)) }

func (g *legGen) far(net byte) netip.Addr {
	return netip.AddrFrom4([4]byte{[2]byte{198, 203}[net], [2]byte{51, 0}[net], [2]byte{100, 113}[net], byte(1 + g.rng.IntN(250))})
}

// incoming is a leg that enters the server, with everything observed.
func (g *legGen) incoming(at time.Time, caller, callee string, talk time.Duration) Leg {
	if caller == "" {
		caller = g.number("555")
	}
	from := g.far(0)
	l := Leg{Caller: caller, Callee: callee, Src: netip.AddrPortFrom(from, 5060), Dst: netip.AddrPortFrom(LegServer, 5060), Start: at}
	l.MediaSrc, l.MediaDst = netip.AddrPortFrom(from, g.port()), netip.AddrPortFrom(LegServer, g.port())
	l.Answer = at.Add(g.lag(200 * time.Millisecond))
	l.End = l.Answer.Add(talk)
	return l
}

func (g *legGen) talk() time.Duration {
	return 3*time.Second + time.Duration(math.Exp(4+g.rng.NormFloat64())*float64(time.Second))
}

// alone is a call that the server answers itself, such as a voice mail.
func (g *legGen) alone(at time.Time, caller, callee string) {
	l := g.incoming(at, caller, callee, g.talk())
	g.set.Legs = append(g.set.Legs, g.observed(l))
}

func (g *legGen) pair(at time.Time, caller, callee string) {
	talk := g.talk()
	in := g.incoming(at, caller, callee, talk)
	to := g.far(1)
	out := Leg{Caller: in.Caller, Callee: callee, Src: netip.AddrPortFrom(LegServer, 5060), Dst: netip.AddrPortFrom(to, 5060)}
	out.MediaSrc, out.MediaDst = netip.AddrPortFrom(LegServer, g.port()), netip.AddrPortFrom(to, g.port())
	if g.chance(0.5) { // a server that takes the ports in order
		out.MediaSrc = netip.AddrPortFrom(LegServer, in.MediaDst.Port()+2*uint16(1+g.rng.IntN(4)))
	}
	if g.chance(0.15) {
		out.Caller = "5550100000" // the number of the trunk
	}
	if g.chance(0.15) {
		out.Callee = g.number("555") // an extension
	}

	queue := g.chance(0.1)
	wait := g.lag(150 * time.Millisecond)
	if queue {
		wait = g.between(5*time.Second, 2*time.Minute)
		out.Callee = g.number("555")
	}
	out.Start = at.Add(wait)
	out.Ringing = out.Start.Add(g.lag(300 * time.Millisecond))
	answer := out.Ringing.Add(g.between(time.Second, 25*time.Second))
	if !queue {
		in.Ringing = out.Ringing.Add(g.lag(15 * time.Millisecond))
	}
	if queue || g.chance(0.65) {
		out.Answer = answer
		if !queue {
			in.Answer = answer.Add(g.lag(30 * time.Millisecond))
		}
	} else {
		in.Answer, in.MediaSrc, in.MediaDst, out.MediaSrc, out.MediaDst = time.Time{}, netip.AddrPort{}, netip.AddrPort{}, netip.AddrPort{}, netip.AddrPort{}
	}
	if out.Answer.IsZero() {
		talk = 0
	}
	first, second := &in.End, &out.End // who hangs up
	if g.chance(0.5) {
		first, second = second, first
	}
	*first = answer.Add(talk)
	*second = first.Add(g.lag(40 * time.Millisecond))
	if !out.Answer.IsZero() && g.chance(0.2) { // silence suppression on both sides
		for t := out.Answer.Add(g.between(time.Second, 8*time.Second)); t.Before(answer.Add(talk)); t = t.Add(g.between(2*time.Second, 12*time.Second)) {
			in.Pauses = append(in.Pauses, t)
			out.Pauses = append(out.Pauses, t.Add(g.lag(10*time.Millisecond)))
		}
		in.Pauses, out.Pauses = in.Pauses[max(0, len(in.Pauses)-16):], out.Pauses[max(0, len(out.Pauses)-16):]
	}
	n := len(g.set.Legs)
	g.set.Legs = append(g.set.Legs, g.observed(in), g.observed(out))
	g.set.Pairs = append(g.set.Pairs, [2]int{n, n + 1})
}

// observed loses some of what a capture can lose.
func (g *legGen) observed(l Leg) Leg {
	if g.chance(0.05) {
		l.Ringing = time.Time{}
	}
	if !l.Answer.IsZero() && g.chance(0.03) {
		l.Answer = time.Time{}
	}
	if g.chance(0.03) { // the BYE: the call ends when nothing else arrives
		l.End = l.End.Add(g.between(30*time.Second, 60*time.Second))
	}
	if g.chance(0.2) { // the media goes by where nobody looks
		l.MediaSrc, l.MediaDst, l.Pauses = netip.AddrPort{}, netip.AddrPort{}, nil
	}
	return l
}

// Order returns the legs by when they end.
func (s *LegSet) Order() []int {
	out := make([]int, len(s.Legs))
	for i := range out {
		out[i] = i
	}
	slices.SortStableFunc(out, func(a, b int) int { return s.Legs[a].End.Compare(s.Legs[b].End) })
	return out
}
