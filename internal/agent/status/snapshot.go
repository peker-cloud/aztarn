// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/metrics"
)

// Version is the version of the status protocol (request and response
// field "v").
const Version = 1

// Snapshot is the status response (contracts/cli.md). Fields that are not
// known are nil and encode as null, never 0. No field carries a secret.
type Snapshot struct {
	V            int          `json:"v"`
	Version      string       `json:"version"`
	NodeID       *string      `json:"node_id"`
	BootID       string       `json:"boot_id"`
	UptimeS      int64        `json:"uptime_s"`
	Enrollment   string       `json:"enrollment"`
	Connection   Connection   `json:"connection"`
	Capture      []Interface  `json:"capture"`
	Tables       Tables       `json:"tables"`
	Queue        Queue        `json:"queue"`
	Drops        Drops        `json:"drops"`
	Clock        Clock        `json:"clock"`
	Instructions Instructions `json:"instructions"`
	HEP          []HEP        `json:"hep"`
	Resources    Resources    `json:"resources"`
}

// Connection is the collector connection.
type Connection struct {
	State           string  `json:"state"` // connected, connecting, backoff, idle
	Collector       *string `json:"collector"`
	Index           *int    `json:"index"`
	ProtocolVersion *uint32 `json:"protocol_version"`
	Since           *string `json:"since"`      // RFC 3339
	LastError       *string `json:"last_error"` // AZ-NNNN
	// OfferedVersions is set while idle with no common version (FR-020).
	OfferedVersions []uint32 `json:"offered_versions,omitempty"`
}

// Interface is one capture interface.
type Interface struct {
	Interface   string  `json:"interface"`
	State       string  `json:"state"` // up, down, error
	Promiscuous bool    `json:"promiscuous"`
	PacketsPerS *Rates  `json:"packets_per_s"`
	KernelDrops *uint64 `json:"kernel_drops"`
}

// Rates are packets per second over the last measurement interval.
type Rates struct {
	SIP  float64 `json:"sip"`
	RTP  float64 `json:"rtp"`
	RTCP float64 `json:"rtcp"`
}

// Use is a table's [used, cap].
type Use [2]int

// Tables are the bounded tables.
type Tables struct {
	Dialogs    Use `json:"dialogs"`
	Flows      Use `json:"flows"`
	Candidates Use `json:"candidates"`
	FullLength Use `json:"full_length"`
	TCPStreams Use `json:"tcp_streams"`
}

// Queue is the batch queue.
type Queue struct {
	Bytes      int      `json:"bytes"`
	MaxBytes   int      `json:"max_bytes"`
	Batches    int      `json:"batches"`
	OldestAgeS *float64 `json:"oldest_age_s"`
}

// Drops are cumulative counts since the agent started.
type Drops struct {
	KernelRing uint64 `json:"kernel_ring"`
	QueueFull  uint64 `json:"queue_full"`
	TableFull  uint64 `json:"table_full"`
	Evicted    uint64 `json:"evicted"`
}

// Clock is the host clock and the collector offset.
type Clock struct {
	Synchronized      *bool    `json:"synchronized"`
	EstimatedErrorUs  *int64   `json:"estimated_error_us"`
	CollectorOffsetMs *float64 `json:"collector_offset_ms"`
	RoundTripMs       *float64 `json:"round_trip_ms"`
	LastStep          *Step    `json:"last_step"`
}

// Step is a detected step of the host clock.
type Step struct {
	At     string  `json:"at"` // RFC 3339
	SizeMs float64 `json:"size_ms"`
}

// Instructions are the two instruction types.
type Instructions struct {
	Capture InstructionType `json:"capture"`
	Live    InstructionType `json:"live"`
}

// InstructionType is one instruction type's local setting and use.
type InstructionType struct {
	Enabled bool `json:"enabled"`
	Active  int  `json:"active"`
}

// HEP is one HEP output destination.
type HEP struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Sent    uint64 `json:"sent"`
	Dropped uint64 `json:"dropped"`
	Errors  uint64 `json:"errors"`
}

// Resources are the agent's own CPU and memory.
type Resources struct {
	CPUPercentCore  *float64 `json:"cpu_percent_core"`
	RSSBytes        *uint64  `json:"rss_bytes"`
	MemorySoftBytes int64    `json:"memory_soft_bytes"`
}

// Ptr returns a pointer to v, for the nullable fields.
func Ptr[T any](v T) *T { return &v }

// Counters are the cumulative values the status takes from the metrics
// registry.
type Counters struct {
	Drops   Drops
	Packets map[string]map[string]uint64 // interface → type → packets
	Kernel  map[string]uint64            // interface → kernel drops
	HEP     map[string][2]uint64         // destination → sent, dropped
}

// FromMetrics sums the registry's counters into the status groups.
func FromMetrics(samples []metrics.Sample) Counters {
	c := Counters{Packets: map[string]map[string]uint64{}, Kernel: map[string]uint64{}, HEP: map[string][2]uint64{}}
	label := func(s metrics.Sample, name string) string {
		for _, l := range s.Labels {
			if l.Name == name {
				return l.Value
			}
		}
		return ""
	}
	for _, s := range samples {
		v := uint64(s.Value)
		switch s.Name {
		case "drops_total":
			switch label(s, "reason") {
			case "queue_full":
				c.Drops.QueueFull += v
			case "table_full":
				c.Drops.TableFull += v
			}
		case "evictions_total":
			c.Drops.Evicted += v
		case "kernel_drops_total":
			c.Drops.KernelRing += v
			c.Kernel[label(s, "interface")] += v
		case "packets_total":
			iface := label(s, "interface")
			if c.Packets[iface] == nil {
				c.Packets[iface] = map[string]uint64{}
			}
			c.Packets[iface][label(s, "type")] += v
		case "hep_sent_total", "hep_dropped_total":
			d := label(s, "destination")
			e := c.HEP[d]
			if s.Name == "hep_sent_total" {
				e[0] += v
			} else {
				e[1] += v
			}
			c.HEP[d] = e
		}
	}
	return c
}

// Rater turns cumulative packet counters into per-second rates. Sample is
// called about once per second; Rates returns the last measurement.
type Rater struct {
	last  map[string]map[string]uint64
	at    time.Time
	rates map[string]Rates
}

// Sample takes a measurement at now.
func (r *Rater) Sample(now time.Time, packets map[string]map[string]uint64) {
	if r.last != nil {
		dt := now.Sub(r.at).Seconds()
		if dt > 0 {
			rates := map[string]Rates{}
			for iface, cur := range packets {
				prev := r.last[iface]
				rate := func(t string) float64 {
					if cur[t] < prev[t] {
						return 0
					}
					return float64(cur[t]-prev[t]) / dt
				}
				rates[iface] = Rates{SIP: rate("sip"), RTP: rate("rtp"), RTCP: rate("rtcp")}
			}
			r.rates = rates
		}
	}
	r.last = map[string]map[string]uint64{}
	for iface, m := range packets {
		r.last[iface] = map[string]uint64{}
		for k, v := range m {
			r.last[iface][k] = v
		}
	}
	r.at = now
}

// Rates returns the rates of an interface, or nil before two samples.
func (r *Rater) Rates(iface string) *Rates {
	if v, ok := r.rates[iface]; ok {
		return &v
	}
	return nil
}
