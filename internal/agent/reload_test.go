// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/bpf"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/capture"
)

// filterSource is a source with no packets that records the filters
// attached to it.
type filterSource struct {
	mu      sync.Mutex
	filters [][]bpf.RawInstruction
}

func (s *filterSource) Name() string     { return "test0" }
func (s *filterSource) LinkType() uint16 { return 1 }
func (s *filterSource) Wait(ctx context.Context) (capture.Block, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (s *filterSource) Stats() capture.Stats { return capture.Stats{} }
func (s *filterSource) Close() error         { return nil }
func (s *filterSource) SetFilter(f []bpf.RawInstruction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.filters = append(s.filters, f)
	return nil
}

func (s *filterSource) attached() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.filters)
}

const reloadBase = `collector:
  addresses: ["192.0.2.1:4433"]
capture:
  interfaces: [test0]
  sip:
    ports: [5060]
limits:
  dialogs: 1000
`

func writeConfig(t *testing.T, path, yaml string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A changed restart key is logged with AZ-1042 and keeps its running
// value; sighup keys take their new value; an invalid file changes
// nothing.
//
// Requirements: 001/FR-026
func TestReloadRestartKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	writeConfig(t, path, reloadBase)
	old, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var logs syncBuf
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	writeConfig(t, path, strings.Replace(strings.Replace(reloadBase, "dialogs: 1000", "dialogs: 5000", 1), "[5060]", "[5060, 5080]", 1))
	c, err := Reload(path, log, old)
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.Dialogs != 1000 || len(c.Capture.SIP.Ports) != 2 {
		t.Errorf("dialogs %d (restart key), ports %v (sighup key)", c.Limits.Dialogs, c.Capture.SIP.Ports)
	}
	if out := logs.String(); !strings.Contains(out, "AZ-1042") || !strings.Contains(out, `"key":"limits.dialogs"`) || strings.Contains(out, "capture.sip.ports") {
		t.Errorf("log:\n%s", out)
	}
	writeConfig(t, path, reloadBase+"  bogus: 1\n")
	if got, err := Reload(path, log, c); err == nil || got != c {
		t.Error("an invalid file was applied")
	}
}

// The runtime applies a reload between blocks: pipeline values change,
// the filter is re-attached only when its inputs changed, and the log
// level follows log.level.
//
// Requirements: 001/FR-026
func TestReloadApplies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	writeConfig(t, path, reloadBase)
	cfg, _ := config.Load(path)
	src := &filterSource{}
	level := new(slog.LevelVar)
	rt, err := NewRuntime(cfg, Deps{Registry: metrics.New(), Sources: []Source{src}, Level: level}, "n", "boot")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- rt.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitUntil(t, func() bool { return src.attached() == 1 }) // at start

	// Not a filter input: no new filter.
	writeConfig(t, path, reloadBase+"sip:\n  non_invite:\n    mode: full\nbatch:\n  interval: 2s\nlog:\n  level: debug\n")
	c1, err := Reload(path, nil, rt.config())
	if err != nil {
		t.Fatal(err)
	}
	rt.Reload(c1)
	waitUntil(t, func() bool { return rt.config() == c1 })
	if src.attached() != 1 {
		t.Errorf("%d filters after a change that does not affect it", src.attached())
	}
	if level.Level() != slog.LevelDebug {
		t.Errorf("log level %v", level.Level())
	}

	// A filter input: the filter is rebuilt and re-attached.
	writeConfig(t, path, strings.Replace(reloadBase, "[5060]", "[5060, 5080]", 1)+"sip:\n  non_invite:\n    mode: full\n")
	c2, _ := Reload(path, nil, rt.config())
	rt.Reload(c2)
	waitUntil(t, func() bool { return src.attached() == 2 })

	cancel()
	<-done
	done <- nil
	p := rt.pipe.Config()
	if len(p.SIPPorts) != 2 || p.NonInvite != summary.ModeFull || p.BatchInterval != time.Second || p.Dialogs != 1000 {
		t.Errorf("pipeline config %+v", p)
	}
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond) //aztarn:allow-sleep polls the runtime goroutine
	}
}
