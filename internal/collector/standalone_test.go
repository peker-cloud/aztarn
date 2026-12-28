// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

func sqliteDB(t *testing.T) *testDB {
	dir := filepath.Join(t.TempDir(), "data")
	options := func(cfg *config.Config) sqlite.Options {
		return sqlite.FromConfig(func() *config.Config { return cfg }, clock.Real(), metrics.New())
	}
	return &testDB{
		config: func(t *testing.T) (*config.Config, string) {
			cfg, path := testConfig(t, "")
			cfg.Storage.Backend, cfg.Storage.SQLite.Dir = config.BackendSQLite, dir
			cfg.Timeouts.CloseGrace = config.Duration(200 * time.Millisecond)
			return cfg, path
		},
		open: func(t *testing.T, cfg *config.Config, d storage.Date) (storage.Writer, func()) {
			s, err := sqlite.Open(t.Context(), options(cfg), sqlite.StartOptions{Days: []storage.Date{d, storage.DateOf(time.Now())}})
			if err != nil {
				t.Fatal(err)
			}
			return s, func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			}
		},
		size: func(t *testing.T, cfg *config.Config) int64 {
			r, err := sqlite.OpenReader(t.Context(), options(cfg))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			n, err := total(r.Measure(t.Context()))
			if err != nil {
				t.Fatal(err)
			}
			return n
		},
		sum: func(t *testing.T, expr, table, where string) int { return sumFiles(t, dir, expr, table, where) },
	}
}

func sumFiles(t *testing.T, dir, expr, table, where string) (n int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, map[string]string{
		"storage_day": "ops", "call": "calls-*", "call_detail": "details-*", "minute_aggregate": "aggregates-*",
		"non_invite_aggregate": "noninvite-*", "non_invite_tx": "noninvitetx-*", "leg_link": "links-*",
	}[table]+".db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range files {
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(p)+"?mode=ro&_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		var v int
		err = db.QueryRow("SELECT coalesce(sum(" + expr + "), 0) FROM " + table + " WHERE " + where).Scan(&v)
		_ = db.Close()
		if err != nil && !strings.Contains(err.Error(), "no such table") { // the file is new
			t.Fatal(err)
		}
		n += v
	}
	return n
}

// Requirements: 003/FR-012, 003/FR-016
func TestStandaloneDiskFull(t *testing.T) {
	t.Parallel()
	checkDiskFull(t, sqliteDB(t))
}

// Requirements: 003/FR-012, 003/FR-016, 003/FR-033
func TestStandaloneDiskReload(t *testing.T) {
	t.Parallel()
	checkDiskReload(t, sqliteDB(t))
}

// Requirements: 003/FR-016, 003/FR-035
func TestStandaloneDiskEarlyDrop(t *testing.T) {
	t.Parallel()
	checkDiskEarlyDrop(t, sqliteDB(t))
}

// Requirements: 003/FR-016, 003/FR-026
func TestStandaloneStoreNonInvite(t *testing.T) {
	t.Parallel()
	checkStoreNonInvite(t, sqliteDB(t))
}

// standaloneConfig is a configuration file of `aztarn standalone`.
func standaloneConfig(t *testing.T, dir string) (*config.Config, string) {
	t.Helper()
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "standalone.yaml")
	y := fmt.Sprintf("storage: {sqlite: {dir: '%s'}}\nstate: {dir: '%s'}\nassembly: {shards: 1}\nhep:\n  listen: {udp: '127.0.0.1:19064'}\n  sources: [{name: edge-proxy, addresses: [127.0.0.1/32], node_ids: [2001], no_key: true}]\n",
		filepath.ToSlash(dir), filepath.ToSlash(state))
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadMode(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if errs := config.Check(cfg, config.HostEnv(), 0); len(errs) > 0 {
		t.Fatal(errs)
	}
	cfg.Observe.Listen, cfg.Agents.Listen, cfg.HEP.Listen.UDP = "127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0"
	cfg.API.Listen = "127.0.0.1:0"
	cfg.Admin.Socket = filepath.Join(t.TempDir(), "admin.sock")
	cfg.Timeouts.CloseGrace = config.Duration(200 * time.Millisecond)
	return cfg, path
}

func command(t *testing.T, args ...string) (exit int, out, errOut string) {
	t.Helper()
	var stdout, stderr syncBuf
	exit = cli.Main(t.Context(), &cli.Env{Stdout: &stdout, Stderr: &stderr, Loc: i18n.For("en")}, args)
	return exit, stdout.String(), stderr.String()
}

// The service in standalone mode has the listeners of the collector, stores
// calls in local files, does its own maintenance and starts again on them.
//
// Requirements: 003/FR-001, 003/FR-013, 003/FR-016, 003/FR-030, 003/FR-037
func TestStandalone(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data")
	cfg, path := standaloneConfig(t, dir)
	today := storage.DateOf(time.Now())
	kept, old := today.Add(-6), today.Add(-9)
	db := sqliteDB(t)
	for _, d := range []storage.Date{kept, old} {
		_, done := db.open(t, cfg, d)
		done()
	}

	rt, logs, stop := serve(t, cfg, path)
	if udp, _, _ := rt.HEP.Addrs(); udp == nil || rt.Agents.Addr() == nil {
		t.Error("the agent or the HEP listener is not open")
	}
	const calls = 30
	for i := range calls {
		busyCall(t, rt, "standalone-"+strconv.Itoa(i)+"@example.com")
	}
	eventually(t, "calls stored", func() bool { return sumFiles(t, dir, "1", "call", "true") == calls })
	st := rt.StatusView().Storage
	if want := today.Add(cfg.Storage.Maintenance.PrepareDays).String(); st.Backend != config.BackendSQLite || st.State != StorageReady || st.Schema != sqlite.KnownSchema() ||
		st.PreparedUntil != want || st.Days[storage.TypeCall] != 2 || st.Bytes == nil || *st.Bytes == 0 || st.FreePct == nil || st.LastMaintenance == nil || st.LastMaintenance.At.Location() != time.UTC || st.LastMaintenance.Result != storage.JobOK {
		t.Errorf("status %+v", st)
	}
	// 9 days are more than the 7 of the defaults, also after a reload.
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	if r := rt.Config().Storage; r.Backend != config.BackendSQLite || time.Duration(r.Retention.Details) != 7*24*time.Hour {
		t.Errorf("after a reload: %+v", r)
	}
	if n := sumFiles(t, dir, "1", "storage_day", "state = 'dropped' AND type IN ('call', 'detail') AND day = '"+old.String()+"'"); n != 2 {
		t.Errorf("%d types of an expired day dropped, want 2", n)
	}
	if n := sumFiles(t, dir, "1", "storage_day", "state = 'dropped' AND type IN ('call', 'detail') AND day = '"+kept.String()+"'"); n != 0 {
		t.Errorf("%d types of a day within the retention dropped", n)
	}

	// The commands read while the service runs; maintenance is its own.
	flags := []string{"--standalone", "--config", path}
	exit, out, errOut := command(t, append([]string{"storage", "check", "--json"}, flags...)...)
	var check cli.StorageCheck
	if err := json.Unmarshal([]byte(out), &check); err != nil || exit != cli.ExitOK || !check.OK || check.Files == nil || check.Files.Schema != sqlite.KnownSchema() || check.Disk.Bytes == nil || check.Disk.Path == "" {
		t.Errorf("storage check: %v exit %d\n%s%s", err, exit, out, errOut)
	}
	exit, out, errOut = command(t, append([]string{"storage", "check"}, flags...)...)
	if exit != cli.ExitOK || !strings.Contains(out, filepath.ToSlash(dir)) || strings.Contains(out, "Role") {
		t.Errorf("storage check: exit %d\n%s%s", exit, out, errOut)
	}
	exit, out, errOut = command(t, append([]string{"storage", "days"}, flags...)...)
	if exit != cli.ExitOK || !strings.Contains(out, today.String()) {
		t.Errorf("storage days: exit %d\n%s%s", exit, out, errOut)
	}
	exit, _, errOut = command(t, append([]string{"storage", "maintain"}, flags...)...)
	if exit != cli.StorageExitRunning || !strings.Contains(errOut, "does its own maintenance") {
		t.Errorf("storage maintain while the service runs: exit %d\n%s", exit, errOut)
	}

	r, err := sqlite.OpenReader(t.Context(), sqlite.FromConfig(rt.Config, clock.Real(), metrics.New()))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	p, err := r.ListCalls(t.Context(), storage.CallRange{From: today.Add(-1).Time(), To: today.Add(1).Time(), Limit: 1})
	if err != nil || len(p.Rows) != 1 {
		t.Fatalf("list: %v %+v", err, p)
	}
	exit, out, errOut = command(t, append([]string{"storage", "call", p.Rows[0].UUID.String()}, flags...)...)
	if exit != cli.ExitOK || !strings.Contains(out, "486 Busy Here") {
		t.Errorf("storage call: exit %d\n%s%s", exit, out, errOut)
	}
	stop()
	if l := logs.String(); !strings.Contains(l, `"backend":"sqlite"`) || strings.Contains(l, `"level":"ERROR"`) {
		t.Errorf("log:\n%s", l)
	}

	exit, _, errOut = command(t, append([]string{"storage", "maintain"}, flags...)...)
	if exit != cli.ExitOK {
		t.Errorf("storage maintain: exit %d\n%s", exit, errOut)
	}
	rt, _, stop = serve(t, cfg, path)
	busyCall(t, rt, "again@example.com")
	stop()
	if n, a := sumFiles(t, dir, "1", "call", "true"), sumFiles(t, dir, "count", "minute_aggregate", "true"); n != calls+1 || a != n {
		t.Errorf("%d calls after a restart, %d in the counts per minute", n, a)
	}
	// Both runs count in the statistics, at both resolutions.
	stats, err := sqlite.OpenReader(t.Context(), sqlite.FromConfig(rt.Config, clock.Real(), metrics.New()))
	if err != nil {
		t.Fatal(err)
	}
	defer stats.Close()
	for _, quarters := range []bool{false, true} {
		var sum quality.Values
		if err := stats.ReadQuality(t.Context(), storage.QualityRange{Quarters: quarters, From: today.Add(-1).Time(), To: today.Add(2).Time(), Scope: writeq.ScopeTotal, Access: access.Everything()}, func(r *writeq.QualityRow) error {
			v, err := quality.Decode(r.Values)
			if err == nil {
				sum.Add(v)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if sum.Counts[quality.Attempts] != calls+1 || sum.Counts[quality.UserDecided] != calls+1 || sum.Observed == 0 || sum.Concurrency.Max == 0 {
			t.Errorf("statistics (quarters: %t): %+v", quarters, sum)
		}
	}
	if _, err := rt.recompute(t.Context(), today, 0, true); !errors.Is(err, quality.ErrNotComplete) {
		t.Errorf("a day in progress is computed again: %v", err)
	}
}

// Without its directory, or with another collector on it, the service ends
// with status 1 and opens no port.
//
// Requirements: 003/FR-016, 003/FR-034, 003/FR-036
func TestStandaloneAtStart(t *testing.T) {
	t.Parallel()
	refused := func(name, dir string, code errcode.Code) {
		t.Helper()
		cfg, path := standaloneConfig(t, dir)
		// A port that is taken shows that no listener was tried first.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		cfg.Agents.Listen, cfg.Observe.Listen = ln.Addr().String(), ln.Addr().String()
		var stderr syncBuf
		exit := Run(t.Context(), &cli.Env{Stdout: io.Discard, Stderr: &stderr, Loc: i18n.For("en")}, cfg, path)
		if exit != cli.CollectorExitRuntime || !strings.Contains(stderr.String(), code.ID()) {
			t.Errorf("%s: exit %d\n%s", name, exit, stderr.String())
		}
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	refused("the directory is a file", file, errcode.StorageUnreachable)

	dir := filepath.Join(t.TempDir(), "data")
	cfg, path := standaloneConfig(t, dir)
	_, _, stop := serve(t, cfg, path)
	refused("second collector", dir, errcode.StorageOtherWriter)
	stop()
}
