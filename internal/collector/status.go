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
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
)

// StatusVersion is the `v` of the status JSON (contracts/cli.md).
const StatusVersion = 1

// The parts of the status view.
type (
	Status          = statusview.Status
	AgentCounts     = statusview.AgentCounts
	HEPSource       = statusview.HEPSource
	CallCounts      = statusview.CallCounts
	WriteQueue      = statusview.WriteQueue
	APIStatus       = statusview.APIStatus
	UIStatus        = statusview.UIStatus
	StorageStatus   = statusview.StorageStatus
	MaintenanceDone = statusview.MaintenanceDone
	AnalysisStatus  = statusview.AnalysisStatus
	PlatformStatus  = statusview.PlatformStatus
)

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
	set := rt.Definitions.Current()
	s.Analysis = AnalysisStatus{Profile: set.Profile(), Version: set.Document().Version}
	if err := rt.Definitions.Unreadable(); err != nil {
		s.Analysis.Unreadable = err.Error()
	}
	s.Correlation = rt.correlator.status()
	s.Failing = rt.failing()
	s.Ready = len(s.Failing) == 0
	s.WriteQ = WriteQueue{
		Bytes:    int64(math.Round(rt.Metrics.Gauge("collector_write_queue_bytes").Value())),
		MaxBytes: int64(cfg.WriteQ.MaxBytes), SinkReady: !slices.Contains(s.Failing, observe.ReadySink),
	}
	s.Storage = rt.storageStatus(s.WriteQ.SinkReady)
	if rt.API != nil {
		s.API = rt.API.Status()
		s.API.Tokens = len(rt.APITokens.List(false))
		s.UI = &UIStatus{Enabled: rt.Sessions != nil, Sessions: map[string]int{}}
		if rt.Sessions != nil {
			for k, n := range rt.Sessions.Counts() {
				s.UI.Sessions[string(k)] = n
			}
		}
	}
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
	s.Alerts = rt.alerting.status()
	s.Metrics = statusview.MetricsStatus{Names: cfg.Observe.Names, PlainToken: rt.Observe != nil && rt.Observe.PlainToken()}
	if s.Events == nil {
		s.Events = []observe.Event{}
	}
	return s
}

// StorageView is the storage part of the status view.
func (rt *Runtime) StorageView() *StorageStatus {
	return rt.storageStatus(!slices.Contains(rt.failing(), observe.ReadySink))
}

// RecentEvents returns the last n events.
func (rt *Runtime) RecentEvents(n int) []observe.Event { return rt.Events.Recent(n) }

// dropEvents say that data was lost, or deleted before its time.
var dropEvents = []observe.EventType{observe.EventWriteQueueFull, observe.EventCapReached, observe.EventEarlyDrop, observe.EventDropUnarchived}

// Notices is what every page says to whoever manages the installation.
func (rt *Runtime) Notices() statusview.Notices {
	var out statusview.Notices
	if rt.store != nil {
		out.Storage = StorageReady
		switch {
		case rt.Queue.Failing():
			out.Storage = StorageUnavailable
		case rt.disk.Paused():
			d := rt.disk.State()
			out.Storage, out.Pause = StoragePaused, statusview.Pause{Reason: d.Reason, Value: d.Value, Threshold: d.Threshold}
		}
	}
	if rt.API != nil {
		out.CertificateNotAfter, out.CertificateUnusable = rt.API.CertificateNotice()
	}
	out.Drops, out.DropsAt = rt.Events.Since(rt.Clock.Now().Add(-statusview.DropsFor), dropEvents...)
	return out
}

// SetupView is what connecting a node needs of the configuration.
func (rt *Runtime) SetupView() statusview.Setup {
	cfg := rt.Config()
	ttl, address := rt.tokenDefaults()
	return statusview.Setup{
		TokenTTL: ttl, AgentAddress: address,
		HEPUDP: cfg.HEP.Listen.UDP, HEPTCP: cfg.HEP.Listen.TCP, HEPTLS: cfg.HEP.Listen.TLS, HEPInternalCA: cfg.HEP.TLS.CertFile == "",
	}
}

// DiagView builds the diagnostic bundle of `status --diag`.
func (rt *Runtime) DiagView() observe.Diag {
	st := rt.StatusView()
	return observe.BuildDiag(observe.DiagSource{
		V: StatusVersion, Version: st.Version, UptimeS: st.UptimeS, Status: st, Config: rt.Config(), Nodes: rt.Nodes.List(),
		Metrics: rt.Metrics, Events: rt.Events, Audit: admin.VerifyAudit(rt.Config().State.Dir),
	})
}
