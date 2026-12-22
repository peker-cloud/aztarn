// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"bytes"
	"runtime"
	"runtime/debug"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
)

// Diag is the diagnostic bundle of `aztarn collector status --diag`
// (FR-029): one JSON document to attach to a report. It never carries CA
// or server keys, tokens, HEP keys or passwords.
type Diag struct {
	V       int            `json:"v"`
	Status  any            `json:"status"`
	Config  map[string]any `json:"config"` // effective, keyed as in the file, secrets redacted
	Nodes   []nodes.Status `json:"nodes"`
	Metrics string         `json:"metrics"` // Prometheus text
	Events  []Event        `json:"events"`  // newest first
	Audit   any            `json:"audit"`   // verification of the audit chain
	Build   Build          `json:"build"`
	Runtime Runtime        `json:"runtime"`
}

// Build describes the binary.
type Build struct {
	Version  string `json:"version"`
	Go       string `json:"go"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Revision string `json:"revision,omitempty"`
	Modified bool   `json:"modified,omitempty"`
}

// Runtime are statistics of the running process.
type Runtime struct {
	UptimeS        int64  `json:"uptime_s"`
	CPUs           int    `json:"cpus"`
	MaxProcs       int    `json:"max_procs"`
	Goroutines     int    `json:"goroutines"`
	HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	HeapSysBytes   uint64 `json:"heap_sys_bytes"`
	HeapObjects    uint64 `json:"heap_objects"`
	GCCount        uint32 `json:"gc_count"`
	GCPauseTotalNS uint64 `json:"gc_pause_total_ns"`
	MemoryLimit    int64  `json:"memory_limit_bytes"`
}

// DiagEvents is the number of recent events in the bundle.
const DiagEvents = 200

// DiagSource is what the collector provides to build the bundle.
type DiagSource struct {
	V       int
	Version string
	UptimeS int64
	Status  any
	Config  *config.Config
	Nodes   []nodes.Status
	Metrics *metrics.Registry
	Events  Events
	Audit   any
}

// BuildDiag assembles the bundle.
func BuildDiag(s DiagSource) Diag {
	d := Diag{V: s.V, Status: s.Status, Nodes: s.Nodes, Audit: s.Audit, Build: buildInfo(s.Version), Runtime: runtimeStats(s.UptimeS), Events: []Event{}}
	if d.Nodes == nil {
		d.Nodes = []nodes.Status{}
	}
	if s.Config != nil {
		d.Config = config.RedactedMap(s.Config)
	}
	if s.Metrics != nil {
		var m bytes.Buffer
		_ = s.Metrics.WriteText(&m)
		d.Metrics = m.String()
	}
	if s.Events != nil {
		d.Events = append(d.Events, s.Events.Recent(DiagEvents)...)
	}
	return d
}

func buildInfo(version string) Build {
	b := Build{Version: version, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				b.Revision = s.Value
			case "vcs.modified":
				b.Modified = s.Value == "true"
			}
		}
	}
	return b
}

func runtimeStats(uptime int64) Runtime {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return Runtime{
		UptimeS: uptime, CPUs: runtime.NumCPU(), MaxProcs: runtime.GOMAXPROCS(0), Goroutines: runtime.NumGoroutine(),
		HeapAllocBytes: m.HeapAlloc, HeapSysBytes: m.HeapSys, HeapObjects: m.HeapObjects, GCCount: m.NumGC,
		GCPauseTotalNS: m.PauseTotalNs, MemoryLimit: debug.SetMemoryLimit(-1),
	}
}
