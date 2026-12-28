// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
)

// Packet types of packets_total.
const (
	typeUDP = iota
	typeTCP
	typeSIP
	typeRTP
	typeRTCP
	numTypes
)

var typeNames = [numTypes]string{"udp", "tcp", "sip", "rtp", "rtcp"}

// counters caches the metric series used on the packet path, so the path
// does not look them up (and does not allocate).
type counters struct {
	reg      *metrics.Registry
	packets  [][numTypes]*metrics.Counter // by interface
	closedBy [dialog.ReasonShutdown + 1]*metrics.Counter
}

func newCounters(reg *metrics.Registry, ifaces []string) *counters {
	if reg == nil {
		reg = metrics.New()
	}
	c := &counters{reg: reg}
	if len(ifaces) == 0 {
		ifaces = []string{"file"}
	}
	for _, name := range ifaces {
		var row [numTypes]*metrics.Counter
		for t := range numTypes {
			row[t] = reg.Counter("packets_total", name, typeNames[t])
		}
		c.packets = append(c.packets, row)
	}
	for r := dialog.ReasonBye; r <= dialog.ReasonShutdown; r++ {
		c.closedBy[r] = reg.Counter("dialogs_closed_total", r.String())
	}
	return c
}

func (c *counters) packet(iface, t int) {
	if iface < 0 || iface >= len(c.packets) {
		iface = 0
	}
	c.packets[iface][t].Inc()
}

// The rest are off the per-packet path or rare.
func (c *counters) drop(reason, kind string, n uint64) {
	if n > 0 {
		c.reg.Counter("drops_total", reason, kind).Add(n)
	}
}

func (c *counters) evict(table string, n uint64) {
	if n > 0 {
		c.reg.Counter("evictions_total", table).Add(n)
	}
}

func (c *counters) parseError(reason string, n uint64) {
	if n > 0 {
		c.reg.Counter("sip_parse_errors_total", reason).Add(n)
	}
}

func (c *counters) rtcpError(reason string) { c.reg.Counter("rtcp_parse_errors_total", reason).Inc() }
func (c *counters) resync(n uint64)         { c.reg.Counter("tcp_resync_total").Add(n) }
func (c *counters) fingerprint(result string) {
	c.reg.Counter("fingerprints_total", result).Inc()
}

func (c *counters) inProgress(result string, n uint64) {
	if n > 0 {
		c.reg.Counter("fingerprints_in_progress_total", result).Add(n)
	}
}

func (c *counters) nonInviteOverflow(n uint64) {
	if n > 0 {
		c.reg.Counter("non_invite_overflow_total").Add(n)
	}
}

func (c *counters) closed(r dialog.CloseReason) {
	if int(r) < len(c.closedBy) && c.closedBy[r] != nil {
		c.closedBy[r].Inc()
	}
}

func (c *counters) tables(dialogs, flows, candidates int, full *filter.FullLengthSet) {
	c.reg.Gauge("dialogs_active").Set(float64(dialogs))
	c.reg.Gauge("flows_active").Set(float64(flows))
	c.reg.Gauge("candidates_active").Set(float64(candidates))
	for _, p := range []filter.Purpose{filter.PurposeFingerprint, filter.PurposeCapture, filter.PurposeLive} {
		c.reg.Gauge("full_length_entries", p.String()).Set(float64(full.Count(p)))
	}
}

func (c *counters) queueBytes(q *transport.Queue) {
	_, n := q.Len()
	c.reg.Gauge("queue_bytes").Set(float64(n))
}
