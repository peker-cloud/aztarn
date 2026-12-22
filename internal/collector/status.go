// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"bytes"
	"math"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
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

// StatusEvents is the number of recent events in the status view.
const StatusEvents = 20

// failing lists what keeps the collector from being ready (/readyz): the
// sink, the write queue above observe.ready_queue_pct, the agent listener.
func (rt *Runtime) failing() []string {
	r := observe.Readiness{
		QueuePct: func() int { return rt.Config().Observe.ReadyQueuePct },
		Agents:   func() bool { return rt.Agents != nil && rt.Agents.Ready() },
	}
	if rt.Queue != nil {
		r.Sink, r.QueueFill = rt.Queue.Ready, rt.Queue.Fill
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

// Diag is the diagnostic bundle of `status --diag` (FR-029): the
// configuration without secrets, node status, counters, recent events
// and the audit chain verification. It holds no token, key or password.
type Diag struct {
	V       int                `json:"v"`
	Status  Status             `json:"status"`
	Config  *config.Config     `json:"config"`
	Nodes   []nodes.Status     `json:"nodes"`
	Metrics string             `json:"metrics"`
	Events  []observe.Event    `json:"events"`
	Audit   admin.Verification `json:"audit"`
}

// DiagEvents is the number of recent events in the diagnostic bundle.
const DiagEvents = 200

// DiagView builds the diagnostic bundle.
func (rt *Runtime) DiagView() Diag {
	var m bytes.Buffer
	_ = rt.Metrics.WriteText(&m)
	return Diag{
		V: StatusVersion, Status: rt.StatusView(), Config: config.Redacted(rt.Config()), Nodes: rt.Nodes.List(),
		Metrics: m.String(), Events: rt.Events.Recent(DiagEvents), Audit: admin.VerifyAudit(rt.Config().State.Dir),
	}
}
