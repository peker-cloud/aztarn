// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Process measurement from /proc (R-16). The parsers take file contents,
// so they are tested with fixtures on any OS; proc_linux.go reads the
// files of a running process.

// ClockTicks is USER_HZ, the unit of utime and stime in /proc/<pid>/stat.
// It is 100 on every Linux architecture Aztarn supports.
const ClockTicks = 100

// ParseStatTicks returns utime+stime from /proc/<pid>/stat. The command
// name in parentheses may contain spaces and parentheses, so fields are
// counted from the last ')'.
func ParseStatTicks(stat []byte) (uint64, error) {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, fmt.Errorf("stat: no command name")
	}
	f := strings.Fields(string(stat[i+1:]))
	// f[0] is field 3 (state); utime is field 14 and stime field 15.
	if len(f) < 13 {
		return 0, fmt.Errorf("stat: %d fields after the command name", len(f))
	}
	ut, err1 := strconv.ParseUint(f[11], 10, 64)
	st, err2 := strconv.ParseUint(f[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, fmt.Errorf("stat: utime %q stime %q", f[11], f[12])
	}
	return ut + st, nil
}

// statusField returns a "Name:  N kB" field of /proc/<pid>/status in bytes.
func statusField(status []byte, name string) (uint64, error) {
	for line := range strings.Lines(string(status)) {
		k, v, ok := strings.Cut(line, ":")
		if !ok || k != name {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			break
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("status: %s: %w", name, err)
		}
		if len(f) > 1 && f[1] == "kB" {
			n *= 1024
		}
		return n, nil
	}
	return 0, fmt.Errorf("status: no %s", name)
}

// ParseVmHWM returns the peak resident set size in bytes.
func ParseVmHWM(status []byte) (uint64, error) { return statusField(status, "VmHWM") }

// ParseVmRSS returns the current resident set size in bytes.
func ParseVmRSS(status []byte) (uint64, error) { return statusField(status, "VmRSS") }

// ParseWriteBytes returns write_bytes from /proc/<pid>/io: bytes the
// process caused to be sent to storage.
func ParseWriteBytes(io []byte) (uint64, error) {
	for line := range strings.Lines(string(io)) {
		if v, ok := strings.CutPrefix(line, "write_bytes:"); ok {
			return strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		}
	}
	return 0, fmt.Errorf("io: no write_bytes")
}

// ProcFiles reads the /proc files of one process; proc_linux.go provides
// the real one, tests provide fixtures.
type ProcFiles interface {
	Stat() ([]byte, error)
	Status() ([]byte, error)
	IO() ([]byte, error)
}

// Usage is what MeasureWindow found over a steady window.
type Usage struct {
	CPUPercent []float64 // percent of one core, per interval
	RSSMax     uint64    // VmHWM at the end, bytes
	WriteBytes uint64    // write_bytes during the window
}

// CPUPercent converts a tick difference over a wall-clock interval to
// percent of one core.
func CPUPercent(ticks uint64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(ticks) / ClockTicks / d.Seconds() * 100
}

// MeasureWindow samples p every interval for window. tick waits for the
// next interval (a real ticker in the tool, a fixture step in tests); it
// returns false when ctx ends.
func MeasureWindow(ctx context.Context, p ProcFiles, window, interval time.Duration, tick func(context.Context) bool) (*Usage, error) {
	read := func() (uint64, uint64, error) {
		st, err := p.Stat()
		if err != nil {
			return 0, 0, err
		}
		t, err := ParseStatTicks(st)
		if err != nil {
			return 0, 0, err
		}
		io, err := p.IO()
		if err != nil {
			return 0, 0, err
		}
		w, err := ParseWriteBytes(io)
		return t, w, err
	}
	t0, w0, err := read()
	if err != nil {
		return nil, err
	}
	u := &Usage{}
	prev := t0
	for elapsed := time.Duration(0); elapsed < window; elapsed += interval {
		if !tick(ctx) {
			return nil, ctx.Err()
		}
		t, w, err := read()
		if err != nil {
			return nil, err
		}
		u.CPUPercent = append(u.CPUPercent, CPUPercent(t-prev, interval))
		u.WriteBytes = w - w0
		prev = t
	}
	st, err := p.Status()
	if err != nil {
		return nil, err
	}
	if u.RSSMax, err = ParseVmHWM(st); err != nil {
		return nil, err
	}
	return u, nil
}
