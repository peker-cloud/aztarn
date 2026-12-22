// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/ratelog"
	"github.com/peker-cloud/aztarn/internal/clock"
)

const procStatus = `Name:	aztarn
Uid:	998	998	998	998
Gid:	998	998	998	998
CapInh:	0000000000000000
CapPrm:	0000000000002000
CapEff:	0000000000002000
CapBnd:	0000000000002000
CapAmb:	0000000000000000
NoNewPrivs:	1
`

// The diag bundle carries status, effective configuration, version,
// kernel, capabilities and the last 100 log lines, and no secret.
//
// Requirements: 001/FR-025, 001/FR-030
func TestDiag(t *testing.T) {
	const token, password = "dG9rZW4tc2VjcmV0LXZhbHVl", "hep-password-value"
	cfg := config.Defaults()
	cfg.Enrollment.Token = token
	cfg.HEP.Destinations = []config.HEPDestination{{Name: "migration", Address: "192.0.2.10:9060", Password: password}}

	ring := ratelog.NewRing(slog.NewTextHandler(io.Discard, nil))
	log := slog.New(ring)
	for i := range 150 {
		log.Info("line", "n", i)
	}
	d := BuildDiag(DiagSource{
		Version: "1.2.3", Kernel: "6.1.0-18-amd64",
		Config:     func() *config.Config { return cfg },
		Status:     func() *Snapshot { return &Snapshot{V: 1, Version: "1.2.3"} },
		Logs:       ring.Lines,
		ProcStatus: func() ([]byte, error) { return []byte(procStatus), nil },
	})
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, secret := range []string{token, password, "PRIVATE KEY"} {
		if strings.Contains(out, secret) {
			t.Errorf("the bundle carries %q", secret)
		}
	}
	if cfg.Enrollment.Token != token {
		t.Error("redaction changed the configuration in effect")
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	conf := m["config"].(map[string]any)
	if conf["enrollment"].(map[string]any)["token"] != "(redacted)" {
		t.Errorf("token %v", conf["enrollment"])
	}
	if _, ok := conf["collector"].(map[string]any)["addresses"]; !ok {
		t.Error("configuration keys are not the file's keys")
	}
	if d.Version != "1.2.3" || d.Kernel != "6.1.0-18-amd64" || d.Status == nil {
		t.Errorf("bundle %+v", d)
	}
	if c := d.Capabilities; c.CapEff == nil || *c.CapEff != "0000000000002000" || *c.NoNewPrivs != "1" || *c.UID != "998 998 998 998" {
		t.Errorf("capabilities %+v", c)
	}
	if len(d.Logs) != ratelog.RingLines || !strings.Contains(d.Logs[0], `"n":50`) || !strings.Contains(d.Logs[99], `"n":149`) {
		t.Errorf("%d log lines, first %q", len(d.Logs), d.Logs[0])
	}
}

// Logs held back by the rate limiter are not in the ring: it keeps what
// was actually logged.
//
// Requirements: 001/FR-030
func TestRingAfterRateLimit(t *testing.T) {
	ring := ratelog.NewRing(slog.NewTextHandler(io.Discard, nil))
	log := slog.New(ratelog.New(ring, clock.Real()))
	for i := range 50 {
		log.Warn("same message", "n", i)
	}
	if n := len(ring.Lines()); n != ratelog.PerWindow {
		t.Errorf("%d lines kept, want %d", n, ratelog.PerWindow)
	}
	log.With("component", "x").WithGroup("g").Info("other", "k", "v")
	if l := ring.Lines(); !strings.Contains(l[len(l)-1], `"component":"x"`) || !strings.Contains(l[len(l)-1], `"g":{"k":"v"}`) {
		t.Errorf("attributes lost: %s", l[len(l)-1])
	}
}
