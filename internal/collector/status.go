// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"math"
	"slices"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// StatusVersion is the `v` of the status JSON (contracts/cli.md).
const StatusVersion = 1

// Status is the status view of `aztarn collector status`. JSON field
// names are stable and never translated.
type Status struct {
	V       int             `json:"v"`
	Version string          `json:"version"`
	UptimeS int64           `json:"uptime_s"`
	Ready   bool            `json:"ready"`
	Failing []string        `json:"failing,omitempty"`
	Agents  AgentCounts     `json:"agents"`
	HEP     []HEPSource     `json:"hep_sources"`
	Calls   CallCounts      `json:"calls"`
	WriteQ  WriteQueue      `json:"write_queue"`
	Storage *StorageStatus  `json:"storage"`
	Events  []observe.Event `json:"events"`
}

// AgentCounts counts enrolled agents by state.
type AgentCounts struct {
	Connected int `json:"connected"`
	Enrolled  int `json:"enrolled"`
	Revoked   int `json:"revoked"`
}

// HEPSource is one HEP node in the status view.
type HEPSource struct {
	Name  string           `json:"name"`
	Auth  nodes.Auth       `json:"auth"`
	State nodes.Connection `json:"state"`
}

// CallCounts are the active calls and their cap.
type CallCounts struct {
	Active int `json:"active"`
	Cap    int `json:"cap"`
}

// WriteQueue is the queue in front of storage.
type WriteQueue struct {
	Bytes     int64 `json:"bytes"`
	MaxBytes  int64 `json:"max_bytes"`
	SinkReady bool  `json:"sink_ready"`
}

// StatusEvents is the number of recent events in the status view.
const StatusEvents = 20

// failing lists what keeps the collector from being ready (/readyz): the
// sink, the write queue above observe.ready_queue_pct, the agent listener,
// the disk limit.
func (rt *Runtime) failing() []string {
	r := observe.Readiness{
		QueuePct: func() int { return rt.Config().Observe.ReadyQueuePct },
		Agents:   func() bool { return rt.Agents != nil && rt.Agents.Ready() },
	}
	if rt.Queue != nil {
		r.Sink, r.QueueFill = rt.Queue.Ready, rt.Queue.Fill
	}
	if rt.disk != nil {
		r.Paused = rt.disk.Paused
	}
	return r.Failing()
}

// StatusView builds the status view.
func (rt *Runtime) StatusView() Status {
	cfg := rt.Config()
	s := Status{
		V: StatusVersion, Version: cli.Version(), UptimeS: int64(rt.Clock.Now().Sub(rt.Started).Seconds()),
		HEP: []HEPSource{}, Events: rt.Events.Recent(StatusEvents),
		Calls: CallCounts{Active: int(math.Round(rt.Metrics.Gauge("collector_active_calls").Value())), Cap: cfg.Limits.ActiveCalls},
	}
	s.Failing = rt.failing()
	s.Ready = len(s.Failing) == 0
	s.WriteQ = WriteQueue{
		Bytes:    int64(math.Round(rt.Metrics.Gauge("collector_write_queue_bytes").Value())),
		MaxBytes: int64(cfg.WriteQ.MaxBytes), SinkReady: !slices.Contains(s.Failing, observe.ReadySink),
	}
	s.Storage = rt.storageStatus(s.WriteQ.SinkReady)
	for _, r := range rt.NodeStore.List() {
		if r.Revoked != nil {
			s.Agents.Revoked++
			continue
		}
		s.Agents.Enrolled++
	}
	for _, n := range rt.Nodes.List() {
		switch {
		case n.Kind == nodes.KindAgent && n.Connection == nodes.Connected:
			s.Agents.Connected++
		case n.Kind == nodes.KindHEP:
			s.HEP = append(s.HEP, HEPSource{Name: n.ID, Auth: n.Auth, State: n.Connection})
		}
	}
	if s.Events == nil {
		s.Events = []observe.Event{}
	}
	return s
}

// DiagView builds the diagnostic bundle of `status --diag`.
func (rt *Runtime) DiagView() observe.Diag {
	st := rt.StatusView()
	return observe.BuildDiag(observe.DiagSource{
		V: StatusVersion, Version: st.Version, UptimeS: st.UptimeS, Status: st, Config: rt.Config(), Nodes: rt.Nodes.List(),
		Metrics: rt.Metrics, Events: rt.Events, Audit: admin.VerifyAudit(rt.Config().State.Dir),
	})
}
