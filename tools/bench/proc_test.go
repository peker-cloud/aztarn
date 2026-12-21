// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// statLine builds /proc/<pid>/stat content with the given utime and stime;
// the command name has spaces and a parenthesis on purpose.
func statLine(utime, stime uint64) []byte {
	fields := []string{
		"S", "1", "4242", "4242", "0", "-1", "4194560", "120", "0", "0", "0",
		fmt.Sprint(utime), fmt.Sprint(stime), "0", "0", "20", "0", "1", "0", "100",
	}
	return []byte("4242 (aztarn agent (x)) " + strings.Join(fields, " ") + "\n")
}

const statusFixture = "Name:\taztarn\nVmPeak:\t  812345 kB\nVmHWM:\t   24576 kB\nVmRSS:\t   20480 kB\nThreads:\t9\n"

func ioFixture(w uint64) []byte {
	return fmt.Appendf(nil, "rchar: 100\nwchar: 200\nsyscr: 3\nsyscw: 4\nread_bytes: 0\nwrite_bytes: %d\ncancelled_write_bytes: 0\n", w)
}

// Requirements: 012/FR-005
func TestProcParsers(t *testing.T) {
	ticks, err := ParseStatTicks(statLine(150, 50))
	if err != nil || ticks != 200 {
		t.Errorf("ticks %d %v", ticks, err)
	}
	if _, err := ParseStatTicks([]byte("4242 (x) S 1 2")); err == nil {
		t.Error("short stat accepted")
	}
	if hwm, err := ParseVmHWM([]byte(statusFixture)); err != nil || hwm != 24576*1024 {
		t.Errorf("VmHWM %d %v", hwm, err)
	}
	if rss, err := ParseVmRSS([]byte(statusFixture)); err != nil || rss != 20480*1024 {
		t.Errorf("VmRSS %d %v", rss, err)
	}
	if _, err := ParseVmHWM([]byte("Name:\tx\n")); err == nil {
		t.Error("missing VmHWM accepted")
	}
	if w, err := ParseWriteBytes(ioFixture(4096)); err != nil || w != 4096 {
		t.Errorf("write_bytes %d %v", w, err)
	}
	// 50 ticks (0.5 s of CPU) in 10 s is 5 % of one core.
	if p := CPUPercent(50, 10*time.Second); p != 5 {
		t.Errorf("cpu %v", p)
	}
}

// fixtureProc returns /proc contents that advance one step per tick.
type fixtureProc struct {
	step   int
	ticks  []uint64
	writes []uint64
}

func (p *fixtureProc) Stat() ([]byte, error)   { return statLine(p.ticks[p.step], 0), nil }
func (p *fixtureProc) Status() ([]byte, error) { return []byte(statusFixture), nil }
func (p *fixtureProc) IO() ([]byte, error)     { return ioFixture(p.writes[p.step]), nil }

// Requirements: 012/FR-005
func TestMeasureWindow(t *testing.T) {
	p := &fixtureProc{
		ticks:  []uint64{1000, 1001, 1001, 1003, 1004}, // 1, 0, 2, 1 ticks per 1 s interval
		writes: []uint64{7, 7, 7, 7, 7},                // no writes during the window
	}
	tick := func(context.Context) bool { p.step++; return true }
	u, err := MeasureWindow(context.Background(), p, 4*time.Second, time.Second, tick)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(u.CPUPercent, []float64{1, 0, 2, 1}) || u.RSSMax != 24576*1024 || u.WriteBytes != 0 {
		t.Errorf("usage %+v", u)
	}
	if reduce(Measurement{Values: u.CPUPercent, Reduce: "mean"}) != 1 {
		t.Error("mean CPU")
	}
	p2 := &fixtureProc{ticks: []uint64{0, 0, 0}, writes: []uint64{0, 512, 4096}}
	u, _ = MeasureWindow(context.Background(), p2, 2*time.Second, time.Second, func(context.Context) bool { p2.step++; return true })
	if u.WriteBytes != 4096 {
		t.Errorf("writes %d", u.WriteBytes)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := MeasureWindow(ctx, &fixtureProc{ticks: []uint64{0}, writes: []uint64{0}}, time.Second, time.Second,
		func(ctx context.Context) bool { return ctx.Err() == nil }); err == nil {
		t.Error("cancelled window returned no error")
	}
}

// Requirements: 012/FR-005
func TestCgroupLimits(t *testing.T) {
	l := CollectorLimits{CPUs: 2, MemoryGB: 4}
	found := func(string) (string, error) { return "/usr/bin/systemd-run", nil }
	got := strings.Join(CgroupCommand(l, []string{"aztarn", "collector"}, found), " ")
	if got != "systemd-run --user --scope --quiet -p CPUQuota=200% -p MemoryMax=4G -- aztarn collector" {
		t.Errorf("cgroup command %q", got)
	}
	missing := func(string) (string, error) { return "", fmt.Errorf("not found") }
	if CgroupCommand(l, []string{"aztarn"}, missing) != nil {
		t.Error("command without systemd-run")
	}
	if strings.Join(ContainerFlags(l), " ") != "--cpus 2 --memory 4g" {
		t.Errorf("container flags %v", ContainerFlags(l))
	}
}

// Requirements: 012/FR-005
func TestSystemRegistry(t *testing.T) {
	saved := systemRegistry
	t.Cleanup(func() { systemRegistry = saved })
	systemRegistry = map[string]SystemBench{}
	RegisterSystem(SystemBench{Name: "agent", Budgets: []string{"agent.cpu", "agent.rss"}, Run: func(context.Context, *SystemEnv) ([]Measurement, error) {
		return []Measurement{
			{BudgetID: "agent.cpu", Values: []float64{0.4, 0.6}, Reduce: "mean"},
			{BudgetID: "agent.rss", Values: []float64{20, 24}},
		}, nil
	}})
	budgets, err := LoadBudgets(repo + "/bench/budgets.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rs, nm, err := RunSystem(context.Background(), &SystemEnv{}, budgets)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].Measured != 0.5 || rs[0].Result != ResultPass || rs[1].Measured != 24 || rs[1].Threshold != "< 30" || len(nm) != 8 {
		t.Errorf("results %+v, not measured %v", rs, nm)
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate registration accepted")
		}
	}()
	RegisterSystem(SystemBench{Name: "agent"})
}
