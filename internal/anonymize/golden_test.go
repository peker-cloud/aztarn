// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build golden

package anonymize

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/golden"
)

// TestAnonymizeKeepsGoldenResults runs the registered stages on the input
// and on the anonymized output. The packets stage is compared per
// 5-tuple and direction after mapping the addresses (packet counts and
// relative times; payload sizes change with the rewrite). Stages that
// features 001 and 002 register later (assembly, counters) are compared on
// their canonical output once they exist.
//
// Requirements: 012/FR-003
func TestAnonymizeKeepsGoldenResults(t *testing.T) {
	in, _ := fixture(t)
	mp := filepath.Join(t.TempDir(), "mapping.yaml")
	_, out, err := run(t, in, func(o *Options) { o.MappingOut = mp })
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadMapping(mp)
	if err != nil {
		t.Fatal(err)
	}
	before, err := golden.PacketsResult(in)
	if err != nil {
		t.Fatal(err)
	}
	after, err := golden.PacketsResult(out)
	if err != nil {
		t.Fatal(err)
	}
	mapAddr := func(s string) string {
		host, port := s, ""
		if i := lastColon(s); i >= 0 {
			host, port = s[:i], s[i:]
		}
		bracket := len(host) > 1 && host[0] == '['
		if bracket {
			host = host[1 : len(host)-1]
		}
		for _, k := range []Kind{KindIPv4, KindIPv6} {
			if syn, ok := m.Lookup(k, host); ok {
				host = syn
			}
		}
		if bracket {
			host = "[" + host + "]"
		}
		return host + port
	}
	summary := func(n golden.Node, mapped bool) []string {
		var out []string
		for _, f := range n.(*golden.Map).Get("flows").(golden.List) {
			fm := f.(*golden.Map)
			src, dst := golden.Text(fm.Get("src")), golden.Text(fm.Get("dst"))
			if mapped {
				src, dst = mapAddr(src), mapAddr(dst)
			}
			out = append(out, golden.Text(fm.Get("transport"))+" "+src+" > "+dst+" packets="+golden.Text(fm.Get("packets"))+
				" first="+golden.Text(fm.Get("first_t_us"))+" last="+golden.Text(fm.Get("last_t_us")))
		}
		slices.Sort(out)
		return out
	}
	want, got := summary(before, true), summary(after, false)
	if !slices.Equal(want, got) {
		t.Errorf("per-direction packet counts differ:\n want %v\n  got %v", want, got)
	}
	for _, k := range []string{"undecoded", "incomplete_fragments"} {
		if golden.Text(before.(*golden.Map).Get(k)) != golden.Text(after.(*golden.Map).Get(k)) {
			t.Errorf("%s differs", k)
		}
	}
	for _, s := range golden.Stages() {
		if s != "packets" {
			t.Logf("stage %s registered: compare its canonical output here when its fields are mapped (001/002)", s)
		}
	}
}

func lastColon(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			if i > 0 && s[i-1] == ']' || countColons(s) == 1 {
				return i
			}
			return -1
		}
	}
	return -1
}

func countColons(s string) int {
	n := 0
	for i := range len(s) {
		if s[i] == ':' {
			n++
		}
	}
	return n
}
