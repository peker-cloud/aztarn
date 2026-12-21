// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Profile is bench/profiles/<name>.yaml (data-model.md Benchmark profile).
type Profile struct {
	Schema          int             `yaml:"schema"`
	Name            string          `yaml:"name"`
	Hardware        Hardware        `yaml:"hardware"`
	CollectorLimits CollectorLimits `yaml:"collector_limits"`
	Rates           Rates           `yaml:"rates"`
	Dataset         Dataset         `yaml:"dataset"`
}

// Hardware describes a machine class, never a vendor or model.
type Hardware struct {
	Arch             string  `yaml:"arch"`
	CoresPhysical    int     `yaml:"cores_physical"`
	MinBaseGHz       float64 `yaml:"min_base_ghz"`
	MicroarchMinYear int     `yaml:"microarch_min_year"`
	MemoryGB         int     `yaml:"memory_gb"`
	Disk             string  `yaml:"disk"`
	KernelMajor      int     `yaml:"kernel_major"`
}

// CollectorLimits are the cgroup limits of the collector benchmark.
type CollectorLimits struct {
	CPUs     int `yaml:"cpus"`
	MemoryGB int `yaml:"memory_gb"`
}

// Rates are the traffic rates of the system benchmarks.
type Rates struct {
	AgentConcurrentCalls     int `yaml:"agent_concurrent_calls"`
	AgentRTPPPS              int `yaml:"agent_rtp_pps"`
	CollectorConcurrentCalls int `yaml:"collector_concurrent_calls"`
	CollectorNewCPS          int `yaml:"collector_new_cps"`
	SteadyWindowS            int `yaml:"steady_window_s"`
	DurationS                int `yaml:"duration_s"`
}

// Dataset sizes the search data set (R-18).
type Dataset struct {
	Days             int     `yaml:"days"`
	CallsTargetDay   int     `yaml:"calls_target_day"`
	DensityOtherDays float64 `yaml:"density_other_days"`
	DetailSample     int     `yaml:"detail_sample"`
}

// LoadProfile reads bench/profiles/<name>.yaml.
func LoadProfile(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if p.Schema != 1 || p.Name == "" {
		return nil, fmt.Errorf("%s: schema 1 and a name are required", path)
	}
	return &p, nil
}

// SystemEnv is what a system benchmark gets.
type SystemEnv struct {
	Root    string // repository root
	Profile *Profile
	Binary  string // path of the aztarn binary built for the run
}

// Measurement is a set of samples for one budget.
type Measurement struct {
	BudgetID string
	Values   []float64
	// Reduce picks the measured value from the samples: "mean" (CPU
	// average), "max" (peak memory, drops) or "last". Default "max".
	Reduce string
}

// SystemBench is one system benchmark. Features register theirs: 001 adds
// the agent benchmark, the completion pass adds the collector, live
// latency, open-call and search benchmarks.
type SystemBench struct {
	Name    string
	Budgets []string // budget IDs it measures
	Run     func(ctx context.Context, env *SystemEnv) ([]Measurement, error)
}

var systemRegistry = map[string]SystemBench{}

// RegisterSystem adds a system benchmark.
func RegisterSystem(b SystemBench) {
	if _, dup := systemRegistry[b.Name]; dup {
		panic("bench: system benchmark registered twice: " + b.Name)
	}
	systemRegistry[b.Name] = b
}

func systemBenches() []SystemBench {
	out := make([]SystemBench, 0, len(systemRegistry))
	for _, b := range systemRegistry {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func reduce(m Measurement) float64 {
	if len(m.Values) == 0 {
		return 0
	}
	switch m.Reduce {
	case "mean":
		var s float64
		for _, v := range m.Values {
			s += v
		}
		return s / float64(len(m.Values))
	case "last":
		return m.Values[len(m.Values)-1]
	}
	mx := m.Values[0]
	for _, v := range m.Values[1:] {
		mx = max(mx, v)
	}
	return mx
}

// RunSystem runs every registered system benchmark and returns budget
// results plus the budgets nothing measured.
func RunSystem(ctx context.Context, env *SystemEnv, budgets []Budget) ([]Result, []string, error) {
	byID := map[string]Budget{}
	for _, b := range budgets {
		byID[b.ID] = b
	}
	measured := map[string]bool{}
	var out []Result
	for _, sb := range systemBenches() {
		ms, err := sb.Run(ctx, env)
		if err != nil {
			return nil, nil, fmt.Errorf("system benchmark %s: %w", sb.Name, err)
		}
		for _, m := range ms {
			b, ok := byID[m.BudgetID]
			if !ok {
				return nil, nil, fmt.Errorf("system benchmark %s: unknown budget %q", sb.Name, m.BudgetID)
			}
			v := reduce(m)
			out = append(out, Result{
				BudgetID: b.ID, Measured: v, Unit: b.Unit, Samples: len(m.Values), Values: m.Values,
				Threshold: b.Threshold(), Result: b.Result(v),
			})
			measured[b.ID] = true
		}
	}
	var notMeasured []string
	for _, b := range budgets {
		if !measured[b.ID] {
			notMeasured = append(notMeasured, b.ID)
		}
	}
	return out, notMeasured, nil
}

// CgroupCommand wraps argv so it runs under the collector limits: a
// transient systemd scope when systemd-run exists, otherwise nil (the
// caller uses ContainerFlags with a container runtime instead).
func CgroupCommand(l CollectorLimits, argv []string, lookPath func(string) (string, error)) []string {
	if _, err := lookPath("systemd-run"); err != nil {
		return nil
	}
	return append([]string{
		"systemd-run", "--user", "--scope", "--quiet",
		"-p", "CPUQuota=" + strconv.Itoa(l.CPUs*100) + "%",
		"-p", "MemoryMax=" + strconv.Itoa(l.MemoryGB) + "G",
		"--",
	}, argv...)
}

// ContainerFlags are the equivalent container runtime flags.
func ContainerFlags(l CollectorLimits) []string {
	return []string{"--cpus", strconv.Itoa(l.CPUs), "--memory", strconv.Itoa(l.MemoryGB) + "g"}
}

// StartLimited starts argv under the collector limits.
func StartLimited(ctx context.Context, l CollectorLimits, argv []string) (*exec.Cmd, error) {
	wrapped := CgroupCommand(l, argv, exec.LookPath)
	if wrapped == nil {
		return nil, fmt.Errorf("no systemd-run: run the collector benchmark in a container with %v", ContainerFlags(l))
	}
	cmd := exec.CommandContext(ctx, wrapped[0], wrapped[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd, cmd.Start()
}
