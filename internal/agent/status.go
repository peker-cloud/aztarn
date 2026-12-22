// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/clocksync"
	"github.com/peker-cloud/aztarn/internal/agent/pipeline"
	"github.com/peker-cloud/aztarn/internal/agent/status"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// statusState holds what the status needs from goroutines other than the
// caller's: written by the pipeline and clock goroutines, read by the
// status server.
type statusState struct {
	mu       sync.Mutex
	started  time.Time
	usage    pipeline.Usage
	usageAt  time.Time
	rater    status.Rater
	cpuPct   *float64
	rss      *uint64
	lastCPU  float64
	lastAt   time.Time
	lastStep *clocksync.Step
}

// publishUsage stores the pipeline's table use once per second. It runs
// on the pipeline goroutine.
func (r *Runtime) publishUsage(now time.Time) {
	st := &r.status
	st.mu.Lock()
	due := now.Sub(st.usageAt) >= time.Second
	st.mu.Unlock()
	if !due {
		return
	}
	u := r.pipe.Usage()
	st.mu.Lock()
	st.usage, st.usageAt = u, now
	st.mu.Unlock()
}

// sampleSelf measures packet rates, CPU and memory once per second. It
// runs on the clock goroutine.
func (r *Runtime) sampleSelf(now time.Time) {
	c := status.FromMetrics(r.deps.Registry.Snapshot())
	u, ok := readSelf()
	st := &r.status
	st.mu.Lock()
	defer st.mu.Unlock()
	st.rater.Sample(now, c.Packets)
	if !ok {
		return
	}
	cpu := u.UserS + u.SystemS
	if !st.lastAt.IsZero() {
		if dt := now.Sub(st.lastAt).Seconds(); dt > 0 {
			st.cpuPct = status.Ptr(max(cpu-st.lastCPU, 0) / dt * 100)
		}
	}
	st.lastCPU, st.lastAt = cpu, now
	st.rss = status.Ptr(u.RSSBytes)
	r.deps.Registry.Gauge("resident_memory_bytes").Set(float64(u.RSSBytes))
}

// Status returns the status snapshot (contracts/cli.md). It is safe to
// call from any goroutine.
func (r *Runtime) Status() *status.Snapshot {
	now := r.deps.Now()
	cfg := r.cfg
	c := status.FromMetrics(r.deps.Registry.Snapshot())
	s := &status.Snapshot{
		V: status.Version, Version: r.deps.TLS.AgentVersion, BootID: r.deps.TLS.BootID,
		Enrollment: r.EnrollmentState(), Drops: c.Drops, Capture: []status.Interface{}, HEP: []status.HEP{},
	}
	if r.deps.TLS.NodeID != "" {
		s.NodeID = status.Ptr(r.deps.TLS.NodeID)
	}

	// Connection.
	fs := r.failover.State()
	s.Connection.State = fs.Phase
	if s.Connection.State == "" {
		s.Connection.State = transport.PhaseConnecting
	}
	if fs.Address != "" {
		s.Connection.Collector, s.Connection.Index = status.Ptr(fs.Address), status.Ptr(fs.Index)
	}
	if fs.Phase == transport.PhaseConnected && fs.ProtocolVersion != 0 {
		s.Connection.ProtocolVersion = status.Ptr(fs.ProtocolVersion)
	}
	if !fs.Since.IsZero() {
		s.Connection.Since = status.Ptr(fs.Since.UTC().Format(time.RFC3339))
	}
	if code, ok := codeOf(fs.LastError); ok {
		s.Connection.LastError = status.Ptr(code)
	}
	s.Connection.OfferedVersions = fs.Offered

	st := &r.status
	st.mu.Lock()
	s.UptimeS = int64(now.Sub(st.started).Seconds())
	u := st.usage
	for _, src := range r.deps.Sources {
		i := status.Interface{Interface: src.Name(), State: "up", Promiscuous: cfg.Capture.Promiscuous, PacketsPerS: st.rater.Rates(src.Name())}
		if d, ok := src.(interface{ Down() (bool, error) }); ok {
			if down, err := d.Down(); down {
				i.State = "down"
				if err != nil && !errcode.Is(err, errcode.AgentInterfaceDown) {
					i.State = "error"
				}
			}
		}
		if n, ok := c.Kernel[src.Name()]; ok {
			i.KernelDrops = status.Ptr(n)
		}
		s.Capture = append(s.Capture, i)
	}
	s.Resources = status.Resources{CPUPercentCore: st.cpuPct, RSSBytes: st.rss, MemorySoftBytes: int64(cfg.Limits.MemorySoft)}
	if st.lastStep != nil {
		s.Clock.LastStep = &status.Step{
			At:     time.Unix(0, st.lastStep.At).UTC().Format(time.RFC3339),
			SizeMs: float64(st.lastStep.Size) / 1e6,
		}
	}
	st.mu.Unlock()

	s.Tables = status.Tables{
		Dialogs: status.Use{u.Dialogs, cfg.Limits.Dialogs}, Flows: status.Use{u.Flows, cfg.Limits.Flows},
		Candidates: status.Use{u.Candidates, cfg.Limits.Candidates}, FullLength: status.Use{u.FullLength, cfg.Limits.FullLength},
		TCPStreams: status.Use{u.TCPStreams, cfg.SIP.TCP.MaxStreams},
	}

	n, size := r.queue.Len()
	s.Queue = status.Queue{Bytes: size, MaxBytes: r.queue.Max(), Batches: n}
	if at, ok := r.queue.Oldest(); ok {
		s.Queue.OldestAgeS = status.Ptr(max(float64(now.UnixNano()-at)/1e9, 0))
	}

	r.mu.Lock()
	k, off := r.kernel, r.offset
	r.mu.Unlock()
	if k.Known {
		s.Clock.Synchronized = status.Ptr(k.Synchronized)
		s.Clock.EstimatedErrorUs = status.Ptr(k.EstimatedErrorUs)
	}
	if off.Samples > 0 {
		s.Clock.CollectorOffsetMs = status.Ptr(float64(off.OffsetNs) / 1e6)
		s.Clock.RoundTripMs = status.Ptr(float64(off.RoundTripNs) / 1e6)
	}

	pol := r.policy.Load()
	s.Instructions = status.Instructions{
		Capture: status.InstructionType{Enabled: pol.Capture.Enabled, Active: u.CaptureActive},
		Live:    status.InstructionType{Enabled: pol.Live.Enabled, Active: u.LiveActive},
	}
	// HEP outputs report here once they exist (User Story 5): every
	// configured destination with its counters.
	for _, d := range cfg.HEP.Destinations {
		e := c.HEP[d.Name]
		s.HEP = append(s.HEP, status.HEP{Name: d.Name, State: "configured", Sent: e[0], Dropped: e[1]})
	}
	return s
}

// codeOf returns the error code of err, if it carries one.
func codeOf(err error) (string, bool) {
	var e *errcode.Error
	if errors.As(err, &e) {
		return e.Code.ID(), true
	}
	return "", false
}
