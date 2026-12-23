// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
)

// Requirements: 002/FR-029
func TestDiagBundle(t *testing.T) {
	const secret = "hep-secret-value"
	cfg, err := config.Parse([]byte(`storage: {backend: memory}
hep:
  sources:
    - {name: edge-proxy, addresses: [192.0.2.10/32], key_env: AZTARN_HEP_KEY}
    - {name: old-pbx, addresses: [198.51.100.0/28], no_key: true}
`), config.Env{CPUs: 4})
	if err != nil {
		t.Fatal(err)
	}
	if errs := config.ResolveKeys(cfg, config.Env{Getenv: func(string) string { return secret }}); len(errs) > 0 {
		t.Fatal(errs)
	}
	reg := metrics.New()
	reg.Counter("collector_drops_total", "hops_cap").Add(3)
	clk := clock.Real()
	ev := NewEventLog(nil, clk, reg)
	for range DiagEvents + 5 {
		ev.Add(Event{Type: EventClockOffset, Subject: "edge-1", Value: 62, Threshold: 50, Unit: "ms", At: time.Unix(1, 0)})
	}
	d := BuildDiag(DiagSource{
		V: 1, Version: "dev", UptimeS: 60, Status: map[string]int{"v": 1}, Config: cfg, Metrics: reg, Events: ev,
		Nodes: []nodes.Status{{ID: "edge-1"}}, Audit: map[string]bool{"verified": true},
	})
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Error("HEP key in the bundle")
	}
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	src := back["config"].(map[string]any)["hep"].(map[string]any)["sources"].([]any)
	if s := src[0].(map[string]any); s["key"] != "<redacted>" || s["key_env"] != "AZTARN_HEP_KEY" {
		t.Errorf("keyed source %v", s)
	}
	if _, ok := src[1].(map[string]any)["key"]; ok {
		t.Error("a no_key source shows a key")
	}
	if len(cfg.HEP.Sources[0].Key) == 0 {
		t.Error("redaction changed the running configuration")
	}
	if len(d.Events) != DiagEvents || !strings.Contains(d.Metrics, `collector_drops_total{reason="hops_cap"} 3`) {
		t.Errorf("%d events, metrics:\n%s", len(d.Events), d.Metrics)
	}
	if d.Build.Version != "dev" || d.Build.Go == "" || d.Build.Arch == "" || d.Runtime.CPUs == 0 || d.Runtime.HeapAllocBytes == 0 || d.Runtime.UptimeS != 60 {
		t.Errorf("build %+v, runtime %+v", d.Build, d.Runtime)
	}
}

// A bundle without parts has empty lists, not null.
//
// Requirements: 002/FR-029
func TestDiagEmpty(t *testing.T) {
	raw, _ := json.Marshal(BuildDiag(DiagSource{V: 1}))
	if !strings.Contains(string(raw), `"nodes":[]`) || !strings.Contains(string(raw), `"events":[]`) {
		t.Errorf("%s", raw)
	}
}
