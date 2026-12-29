// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// The benchmark of the API (spec 004 SC-008): a collector over the data of
// storage-open, whose calls are opened over HTTP with their raw SIP, one at
// a time. Each open checks the token and writes the access record.
func init() {
	RegisterSystem(SystemBench{Name: "api-open", Named: true, Budgets: []string{"api.open_p95"}, Run: runAPIOpen})
}

func runAPIOpen(ctx context.Context, env *SystemEnv) (_ []Measurement, err error) {
	d, err := fillOpenData(ctx, env)
	if err != nil {
		return nil, err
	}
	defer d.close()
	d.s.Close() // one collector at a time writes
	rt, stop, err := apiCollector(d.db, env.Profile.Dataset.Days)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, stop()) }()
	_, token, err := rt.APITokens.Create(access.NewToken{
		Name: "bench", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw}, By: state.Actor{User: "bench"},
	}, nil)
	if err != nil {
		return nil, err
	}
	var bytes int64
	open := func(ref storage.CallRef) error {
		b, err := get(ctx, rt, token, "/calls/"+ref.UUID.String())
		bytes += int64(len(b))
		return err
	}
	// The first opens the connections; it is not measured. It also shows
	// that the answer is the whole call.
	b, err := get(ctx, rt, token, "/calls/"+d.refs[0].UUID.String())
	if err != nil {
		return nil, err
	}
	var call api.CallDetail
	if err := json.Unmarshal(b, &call); err != nil {
		return nil, err
	}
	if call.State != "stored" || len(call.Messages) == 0 || len(call.Messages[0].Observations) == 0 || call.Messages[0].Observations[0].Raw == nil {
		return nil, errors.New("the answer is not a stored call with its raw SIP")
	}
	took, err := d.times(open)
	if err != nil {
		return nil, err
	}
	p95 := percentile(took, 95)
	fmt.Fprintf(os.Stderr, "bench: api-open: %s; %d opened, %d bytes each; p50 %.1f ms, p95 %.1f ms, p99 %.1f ms\n",
		d.about, len(took), bytes/int64(len(took)), percentile(took, 50), p95, percentile(took, 99))
	return []Measurement{{BudgetID: "api.open_p95", Values: []float64{p95}}}, nil
}

func get(ctx context.Context, rt *collector.Runtime, token, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+rt.API.Addr().String()+api.Base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("%s: %s", resp.Status, b)
	}
	return b, err
}

// apiCollector runs a collector on db, which keeps every day that was
// filled and does not limit the rate of the benchmark.
func apiCollector(db *benchDB, days int) (rt *collector.Runtime, stop func() error, err error) {
	for k, v := range map[string]string{"AZTARN_BENCH_WRITER": db.Writer, "AZTARN_BENCH_READER": db.Reader, "AZTARN_BENCH_MAINTENANCE": db.Maintenance} {
		if err := os.Setenv(k, v); err != nil {
			return nil, nil, err
		}
	}
	return runCollector(false, fmt.Sprintf(`  postgres:
    writer: {dsn_env: AZTARN_BENCH_WRITER}
    reader: {dsn_env: AZTARN_BENCH_READER}
    maintenance: {dsn_env: AZTARN_BENCH_MAINTENANCE}
    roles: {writer: %s, reader: %s}
`, db.WriterRole, db.ReaderRole), days)
}

// runCollector runs a collector in this process. yaml has the options of its
// backend, in the section storage.
func runCollector(standalone bool, yaml string, days int) (rt *collector.Runtime, stop func() error, err error) {
	dir, err := os.MkdirTemp("", "aztarn-bench-api")
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	if err := os.Mkdir(filepath.Join(dir, "state"), 0o700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, "collector.yaml")
	y := fmt.Sprintf(`state: {dir: '%s'}
admin: {socket: '%s'}
agents: {listen: "127.0.0.1:0"}
observe: {listen: "127.0.0.1:0"}
api: {listen: "127.0.0.1:0", rate: {per_identity: 100000, per_address: 100000}}
storage:
  disk: {max_bytes: 1000GiB, min_free_pct: 1}
  retention: {calls: %dd, details: %[3]dd}
%s`, filepath.ToSlash(filepath.Join(dir, "state")), filepath.ToSlash(filepath.Join(dir, "admin.sock")), days+10, yaml)
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		return nil, nil, err
	}
	cfg, err := config.LoadMode(path, standalone)
	if err != nil {
		return nil, nil, err
	}
	// Never the default directory: the host can have an installation.
	if cfg.Storage.SQLite.Dir == config.Defaults().Storage.SQLite.Dir {
		cfg.Storage.SQLite.Dir = filepath.Join(dir, "data")
	}
	rt, err = collector.New(cfg, path, io.Discard, clock.Real())
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		cancel()
		return nil, nil, err
	}
	return rt, func() error {
		cancel()
		return errors.Join(<-done, os.RemoveAll(dir))
	}, nil
}
