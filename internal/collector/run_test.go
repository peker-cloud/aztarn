// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func testConfig(t *testing.T, extra string) (*config.Config, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	y := "storage: {backend: memory}\nstate: {dir: " + filepath.ToSlash(dir) + "}\nassembly: {shards: 1}\nobserve: {listen: '127.0.0.1:19062'}\n" + extra
	path := filepath.Join(t.TempDir(), "collector.yaml")
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if errs := config.Check(c, config.HostEnv(), 0); len(errs) > 0 {
		t.Fatal(errs)
	}
	c.Observe.Listen = "127.0.0.1:0" // restart keys: a reload keeps them
	c.API.Listen = "127.0.0.1:0"
	c.Agents.Listen = "127.0.0.1:0"
	c.Admin.Socket = filepath.Join(t.TempDir(), "admin.sock")
	return c, path
}

// Requirements: 002/FR-031, 002/FR-022
func TestStartReloadStop(t *testing.T) {
	cfg, path := testConfig(t, "")
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		t.Fatalf("not started: %v\n%s", err, logs.String())
	}
	if err := rt.Router.Route(ctx, ingest.Item{Kind: ingest.KindSIP, Source: ingest.SourceAgent, CallID: []byte("c1")}); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + rt.Observe.Addr().String() + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v", err)
	}
	_ = resp.Body.Close()

	// Reload: a sighup key applies, a restart key keeps its value.
	y, _ := os.ReadFile(path)
	y = append(y, []byte("limits: {active_calls: 77}\nagents: {listen: ':9999'}\n")...)
	if err := os.WriteFile(path, y, 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := rt.Reload()
	if err != nil || next.Limits.ActiveCalls != 77 || next.Agents.Listen != "127.0.0.1:0" || rt.Config() != next {
		t.Fatalf("reload: %v %+v", err, next)
	}
	if !strings.Contains(logs.String(), `"code":"AZ-1142","key":"agents.listen"`) {
		t.Errorf("no AZ-1142 line:\n%s", logs.String())
	}
	// An invalid file is refused and the running configuration kept.
	if err := os.WriteFile(path, []byte("storage: {backend: memory}\nlimits: {active_calls: 0}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); !errors.Is(err, ErrReload) || rt.Config() != next {
		t.Errorf("invalid reload: %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := rt.Metrics.Counter("collector_ingest_items_total", "sip", "agent").Value(); n != 1 {
		t.Errorf("items counted: %d", n)
	}
	if !strings.Contains(logs.String(), "collector stopped") {
		t.Errorf("no stop line:\n%s", logs.String())
	}
}

// Requirements: 002/FR-025
func TestStateDirRequired(t *testing.T) {
	cfg, path := testConfig(t, "")
	cfg.State.Dir = filepath.Join(t.TempDir(), "missing")
	_, err := New(cfg, path, io.Discard, clock.Real())
	if e, ok := errors.AsType[*errcode.Error](err); !ok || e.Code != errcode.CollectorStateDir {
		t.Errorf("err = %v", err)
	}
}

// A backend that this program does not know is refused at start instead of
// keeping its calls in memory.
//
// Requirements: 003/FR-008
func TestUnknownBackendIsRefused(t *testing.T) {
	cfg, path := testConfig(t, "")
	cfg.Storage.Backend = "other"
	if _, err := New(cfg, path, io.Discard, clock.Real()); !errcode.Is(err, errcode.StorageUnreachable) {
		t.Errorf("started with %v", err)
	}
}
