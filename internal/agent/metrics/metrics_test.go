// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Requirements: 001/FR-029
func TestFamiliesMatchContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "specs", "001-capture-agent", "contracts", "metrics.md"))
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("(?m)^\\| (`[a-z_]+`(?: / `[a-z_]+`)?) \\| (counter|gauge) \\| ?([^|]*) ?\\|")
	label := regexp.MustCompile("`([a-z_]+)`(?: \\([^)]*\\))?")
	contract := map[string]Family{}
	for _, m := range row.FindAllStringSubmatch(string(b), -1) {
		var labels []string
		for _, l := range label.FindAllStringSubmatch(m[3], -1) {
			labels = append(labels, l[1])
		}
		for _, n := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(m[1], -1) {
			contract[n[1]] = Family{n[1], Kind(m[2]), labels}
		}
	}
	if len(contract) != len(Families) {
		t.Errorf("contract lists %d metrics, registry %d", len(contract), len(Families))
	}
	for _, f := range Families {
		c, ok := contract[f.Name]
		if !ok {
			t.Errorf("%s is not in contracts/metrics.md", f.Name)
			continue
		}
		if c.Kind != f.Kind || !slices.Equal(c.Labels, f.Labels) {
			t.Errorf("%s: registry %s %v, contract %s %v", f.Name, f.Kind, f.Labels, c.Kind, c.Labels)
		}
		for _, l := range f.Labels {
			if strings.Contains(l, "call") || strings.Contains(l, "addr") || strings.Contains(l, "number") {
				t.Errorf("%s: label %s is not low-cardinality", f.Name, l)
			}
		}
	}
}

// Requirements: 001/FR-014, 001/FR-029
func TestNoAllocationOnIncrement(t *testing.T) {
	r := New()
	c := r.Counter("packets_total", "eth0", "rtp")
	g := r.Gauge("queue_bytes")
	if n := testing.AllocsPerRun(1000, func() { c.Inc(); c.Add(3); g.Set(42) }); n != 0 {
		t.Errorf("%v allocations per increment", n)
	}
	if c.Value() != 4004 || g.Value() != 42 {
		t.Errorf("values %d %v", c.Value(), g.Value())
	}
	if r.Counter("packets_total", "eth0", "rtp") != c {
		t.Error("the same labels returned another series")
	}
	r.Counter("drops_total", "queue_full", "batch").Add(2)
	s := r.Snapshot()
	if len(s) != 3 || s[0].Name != "packets_total" || s[0].Labels[1] != (Label{"type", "rtp"}) || s[2].Value != 2 || s[1].Kind != KindGauge {
		t.Errorf("snapshot %+v", s)
	}
}

// Requirements: 001/FR-029
func TestWrongUsePanics(t *testing.T) {
	r := New()
	for name, fn := range map[string]func(){
		"unknown":     func() { r.Counter("nope_total") },
		"wrong kind":  func() { r.Gauge("packets_total", "eth0", "rtp") },
		"label count": func() { r.Counter("packets_total", "eth0") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s did not panic", name)
				}
			}()
			fn()
		}()
	}
}
