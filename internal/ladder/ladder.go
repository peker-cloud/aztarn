// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ladder lays out the messages of a call as text: one line per hop
// with its time, source, destination and message. The golden runner and
// `aztarn storage call` use the same layout.
package ladder

import (
	"bytes"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Line is one hop.
type Line struct {
	At       string // microseconds from the first hop
	Src, Dst string
	Message  string
	OffsetUS string // correction added to the capture time; "" for none
	Late     bool   // arrived after the call was stored
}

// Write appends the line to b.
func (l Line) Write(b *strings.Builder) {
	mark := ""
	if l.OffsetUS != "" {
		mark = " [corrected " + l.OffsetUS + " us]"
	}
	if l.Late {
		mark += " [late]"
	}
	fmt.Fprintf(b, "%10s  %s -> %s  %s%s\n", l.At, l.Src, l.Dst, l.Message, mark)
}

// Hop is a message of a stored call.
type Hop struct {
	*callv1.Hop
	Late bool // it arrived after the call was stored
}

// Merge returns the messages of a stored call. The hops keep their stored
// order; each late one goes before the first hop with a later time.
func Merge(d *callv1.CallDetail, additions []*callv1.LateAddition) []Hop {
	var hops []Hop
	for _, h := range d.GetHops() {
		if len(h.GetObservations()) > 0 {
			hops = append(hops, Hop{h, false})
		}
	}
	at := func(h *callv1.Hop) int64 { return h.GetObservations()[0].GetCorrectedNs() }
	for _, a := range additions {
		for _, h := range a.GetHops() {
			if len(h.GetObservations()) == 0 {
				continue
			}
			i := slices.IndexFunc(hops, func(x Hop) bool { return at(x.Hop) > at(h) })
			if i < 0 {
				i = len(hops)
			}
			hops = slices.Insert(hops, i, Hop{h, true})
		}
	}
	return hops
}

// Stored returns the lines of a stored call, in the order of Merge.
func Stored(d *callv1.CallDetail, additions []*callv1.LateAddition) []Line {
	type hop struct {
		obs  *callv1.Observation
		late bool
	}
	var hops []hop
	for _, h := range Merge(d, additions) {
		hops = append(hops, hop{h.GetObservations()[0], h.Late})
	}
	if len(hops) == 0 {
		return nil
	}
	base := hops[0].obs.GetCorrectedNs()
	for _, h := range hops {
		base = min(base, h.obs.GetCorrectedNs())
	}
	out := make([]Line, len(hops))
	for i, h := range hops {
		l := Line{
			At: strconv.FormatInt((h.obs.GetCorrectedNs()-base)/1000, 10), Src: endpoint(h.obs.GetSrc()), Dst: endpoint(h.obs.GetDst()),
			Message: firstLine(h.obs.GetRaw()), Late: h.late,
		}
		if off := h.obs.GetCorrection().GetOffsetNs(); off != 0 {
			l.OffsetUS = strconv.FormatInt(-off/1000, 10)
		}
		out[i] = l
	}
	return out
}

func endpoint(e *agentv1.Endpoint) string {
	a, ok := netip.AddrFromSlice(e.GetIp())
	if !ok {
		return "-"
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(e.GetPort())).String()
}

// firstLine is the method and address of a request, or the status of a
// response. It comes from the network: characters that could control a
// terminal are replaced.
func firstLine(raw []byte) string {
	raw = bytes.TrimLeft(raw, "\r\n")
	if i := bytes.IndexAny(raw, "\r\n"); i >= 0 {
		raw = raw[:i]
	}
	s := string(raw)
	if rest, ok := strings.CutPrefix(s, "SIP/2.0 "); ok {
		s = rest
	} else {
		s = strings.TrimSuffix(s, " SIP/2.0")
	}
	return Printable(s)
}

// Printable replaces control and other invisible characters, which could
// change what a terminal shows.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}
