// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// view is the catalog prefix of the human view.
const view = "cli.agent.status.view."

// Render returns the human view of a snapshot in the localizer's
// language. It states values with their caps; it judges nothing.
func Render(loc i18n.Localizer, s *Snapshot) string {
	var b strings.Builder
	line := func(key string, args ...any) {
		b.WriteString(loc.T(view+key, args...))
		b.WriteByte('\n')
	}
	unknown := loc.T(view + "unknown")
	str := func(p *string) string {
		if p == nil {
			return unknown
		}
		return *p
	}
	state := func(v string) string {
		if v == "" {
			return unknown
		}
		return loc.T(view + "state." + v)
	}
	yesNo := func(v bool) string {
		if v {
			return loc.T(view + "yes")
		}
		return loc.T(view + "no")
	}

	line("header", s.Version, str(s.NodeID), (time.Duration(s.UptimeS) * time.Second).String())
	line("enrollment", state(s.Enrollment))

	c := s.Connection
	collector, index, proto := unknown, unknown, unknown
	if c.Collector != nil {
		collector = *c.Collector
	}
	if c.Index != nil {
		index = strconv.Itoa(*c.Index + 1)
	}
	if c.ProtocolVersion != nil {
		proto = strconv.FormatUint(uint64(*c.ProtocolVersion), 10)
	}
	line("connection", state(c.State), collector, index, proto, str(c.Since))
	if c.LastError != nil {
		line("last_error", *c.LastError)
	}
	if len(c.OfferedVersions) > 0 {
		line("offered_versions", fmt.Sprint(c.OfferedVersions))
	}

	line("capture")
	for _, i := range s.Capture {
		rates := unknown
		if i.PacketsPerS != nil {
			rates = loc.T(view+"rates", i.PacketsPerS.SIP, i.PacketsPerS.RTP, i.PacketsPerS.RTCP)
		}
		drops := unknown
		if i.KernelDrops != nil {
			drops = strconv.FormatUint(*i.KernelDrops, 10)
		}
		line("interface", i.Interface, state(i.State), yesNo(i.Promiscuous), rates, drops)
	}

	t := s.Tables
	line("tables", t.Dialogs[0], t.Dialogs[1], t.Flows[0], t.Flows[1], t.Candidates[0], t.Candidates[1],
		t.FullLength[0], t.FullLength[1], t.TCPStreams[0], t.TCPStreams[1])

	age := unknown
	if s.Queue.OldestAgeS != nil {
		age = strconv.FormatFloat(*s.Queue.OldestAgeS, 'f', 1, 64)
	}
	line("queue", s.Queue.Bytes, s.Queue.MaxBytes, s.Queue.Batches, age)
	line("drops", s.Drops.KernelRing, s.Drops.QueueFull, s.Drops.TableFull, s.Drops.Evicted)

	k := s.Clock
	sync := unknown
	if k.Synchronized != nil {
		sync = yesNo(*k.Synchronized)
	}
	num := func(p *float64, prec int) string {
		if p == nil {
			return unknown
		}
		return strconv.FormatFloat(*p, 'f', prec, 64)
	}
	errUs := unknown
	if k.EstimatedErrorUs != nil {
		errUs = strconv.FormatInt(*k.EstimatedErrorUs, 10)
	}
	step := loc.T(view + "none")
	if k.LastStep != nil {
		step = loc.T(view+"step", k.LastStep.At, k.LastStep.SizeMs)
	}
	line("clock", sync, errUs, num(k.CollectorOffsetMs, 3), num(k.RoundTripMs, 3), step)

	in := s.Instructions
	line("instructions", yesNo(in.Capture.Enabled), in.Capture.Active, yesNo(in.Live.Enabled), in.Live.Active)

	if len(s.HEP) == 0 {
		line("hep_none")
	}
	for _, h := range s.HEP {
		line("hep", h.Name, state(h.State), h.Sent, h.Dropped, h.Errors)
	}

	r := s.Resources
	rss := unknown
	if r.RSSBytes != nil {
		rss = strconv.FormatUint(*r.RSSBytes, 10)
	}
	line("resources", num(r.CPUPercentCore, 2), rss, r.MemorySoftBytes)
	return b.String()
}
