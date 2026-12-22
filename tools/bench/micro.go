// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MicroCount is the -count of micro benchmark runs (enough samples for
// the significance test).
const MicroCount = 6

// microArgs is the go test invocation of the micro benchmarks (R-16).
func microArgs(pkgs []string) []string {
	return append([]string{"test", "-run", "^$", "-bench", ".", "-benchmem", "-count=" + strconv.Itoa(MicroCount)}, pkgs...)
}

// benchLine matches a result line of the Go benchmark format:
// name, iterations, then value/unit pairs.
var benchLine = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s+(\d+)\s+(.+)$`)

// microSamples are the samples of one benchmark by unit.
type microSamples map[string][]float64

// ParseBench reads `go test -bench` output. The GOMAXPROCS suffix is
// dropped from names so runs on different core counts compare.
func ParseBench(r io.Reader, echo io.Writer) (map[string]microSamples, []string, error) {
	out := map[string]microSamples{}
	var order []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if echo != nil {
			io.WriteString(echo, line+"\n")
		}
		m := benchLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		f := strings.Fields(m[3])
		if len(f)%2 != 0 {
			continue
		}
		name := m[1]
		s, ok := out[name]
		if !ok {
			s = microSamples{}
			out[name] = s
			order = append(order, name)
		}
		for i := 0; i < len(f); i += 2 {
			v, err := strconv.ParseFloat(f[i], 64)
			if err != nil {
				continue
			}
			s[f[i+1]] = append(s[f[i+1]], v)
		}
	}
	sort.Strings(order)
	return out, order, sc.Err()
}

// MicroResults turns parsed samples into report results: the median
// ns/op, with allocs/op alongside.
func MicroResults(samples map[string]microSamples, order []string) []Result {
	var out []Result
	for _, name := range order {
		s := samples[name]
		ns := s["ns/op"]
		if len(ns) == 0 {
			continue
		}
		r := Result{Micro: name, Measured: median(ns), Unit: "ns/op", Samples: len(ns), Values: ns, Result: ResultInfo}
		if a := s["allocs/op"]; len(a) > 0 {
			m := median(a)
			r.Allocs = &m
		}
		out = append(out, r)
	}
	return out
}

// RunMicro runs the micro benchmarks in root and echoes their output.
func RunMicro(ctx context.Context, root string, pkgs []string, echo io.Writer) ([]Result, error) {
	cmd := exec.CommandContext(ctx, "go", microArgs(pkgs)...)
	cmd.Dir = root
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	samples, order, perr := ParseBench(pipe, echo)
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	if perr != nil {
		return nil, perr
	}
	return MicroResults(samples, order), nil
}
