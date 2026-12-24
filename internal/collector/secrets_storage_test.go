// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/klauspost/compress/zstd"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// A collector and every storage command work, and fail, with credentials of
// the database, the archive and a HEP source. None of them appears in what
// they print, log, report or write, nor in their arguments.
//
// Requirements: 003/FR-019, 003/FR-031
func TestStorageCredentialsNeverShown(t *testing.T) {
	db := pg.NewRoles(t)
	bucket := s3.NewBucket(t)
	if bucket.Server == nil {
		t.Skip("faults need the test server")
	}
	proxy, r := newProxy(t, db)
	c, err := pgconn.ParseConfig(r.Writer)
	if err != nil {
		t.Fatal(err)
	}
	const hepKey = "hep-key-never-shown"
	secrets := map[string]string{
		"database password": c.Password, "archive key": bucket.WriterKey, "archive secret": bucket.WriterSecret,
		"archive read key": bucket.ReaderKey, "archive read secret": bucket.ReaderSecret, "HEP key": hepKey,
	}
	for k, v := range map[string]string{
		"T_WRITER": r.Writer, "T_READER": r.Reader, "T_MAINTENANCE": r.Maintenance, "T_HEP": hepKey,
		"T_S3W": bucket.WriterKey, "T_S3WS": bucket.WriterSecret, "T_S3R": bucket.ReaderKey, "T_S3RS": bucket.ReaderSecret,
	} {
		t.Setenv(k, v)
	}

	// shown is everything that somebody else could see, by origin.
	shown := map[string][]byte{}
	add := func(origin string, b []byte) { shown[origin] = append(append(shown[origin], b...), '\n') }

	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "collector.yaml")
	y := fmt.Sprintf(`state: {dir: %q}
assembly: {shards: 1}
observe: {listen: "127.0.0.1:19062"}
admin: {socket: %q}
hep: {sources: [{name: gw-a, addresses: [192.0.2.1/32], key_env: T_HEP}]}
storage:
  disk: {max_bytes: 1GiB}
  postgres:
    writer: {dsn_env: T_WRITER}
    reader: {dsn_env: T_READER}
    maintenance: {dsn_env: T_MAINTENANCE}
    roles: {writer: %s, reader: %s}
  archive: {enabled: true, endpoint: %q, region: %s, bucket: %s, prefix: %s, path_style: true,
    access_key_env: T_S3W, secret_key_env: T_S3WS, read_access_key_env: T_S3R, read_secret_key_env: T_S3RS}
`, filepath.ToSlash(state), filepath.ToSlash(filepath.Join(dir, "admin.sock")), r.WriterRole, r.ReaderRole, bucket.Endpoint, bucket.Region, bucket.Name, bucket.Prefix)
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if errs := config.Check(cfg, config.HostEnv(), 0); len(errs) > 0 {
		t.Fatal(errs)
	}
	cfg.Observe.Listen, cfg.Agents.Listen, cfg.API.Listen = "127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0"
	cfg.Timeouts.CloseGrace = config.Duration(200 * time.Millisecond)

	// A complete day, so that there is something to archive.
	past := storage.DateOf(time.Now()).Add(-3)
	s, err := postgres.Open(t.Context(), postgres.Options{
		DSN: func(x postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: r.Writer, postgres.RoleReader: r.Reader, postgres.RoleMaintenance: r.Maintenance}[x], nil
		},
		WriterRole: r.WriterRole, ReaderRole: r.ReaderRole,
	}, postgres.StartOptions{Maintain: true, Days: []storage.Date{past}})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	// The collector: running, with a rejected reload and without its database.
	rt, logs, stop := serve(t, cfg, path)
	views := func() {
		t.Helper()
		for name, v := range map[string]any{"status": rt.StatusView(), "diagnostic bundle": rt.DiagView(), "events": rt.Events.Recent(200)} {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			add(name, b)
		}
		resp, err := http.Get("http://" + rt.Observe.Addr().String() + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		add("metrics", b)
	}
	busyCall(t, rt, "stored@example.com")
	eventually(t, "a call stored", func() bool { return count(t, db.Admin, "SELECT count(*) FROM calls.call") == 1 })
	views()
	t.Setenv("T_READER", "postgres://u:"+url.QueryEscape(c.Password)+"@[::1/x")
	if _, err := rt.Reload(); err != nil {
		add("log", []byte(err.Error()))
	}
	t.Setenv("T_READER", r.Reader)
	proxy.set(true)
	busyCall(t, rt, "waiting@example.com")
	eventually(t, "the queue to fail", func() bool { return rt.Queue.Failing() })
	views()
	proxy.set(false)
	eventually(t, "both calls stored", func() bool { return count(t, db.Admin, "SELECT count(*) FROM calls.call") == 2 })
	stop()
	add("log", []byte(logs.String()))

	// The commands: each one passing and failing.
	command := func(exit int, text string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		code := cli.Main(t.Context(), &cli.Env{Stdout: &out, Stderr: &out, Loc: i18n.For("en")}, args)
		if code != exit || !strings.Contains(out.String(), text) {
			t.Errorf("%v: exit %d, want %d and %q\n%s", args, code, exit, text, out.String())
		}
		add("output of "+strings.Join(args[:min(2, len(args))], " "), out.Bytes())
		add("arguments", []byte(strings.Join(args, " ")))
	}
	bucket.Server.Fail(func(s3.Request) *s3.Fault {
		return &s3.Fault{Status: 403, Code: "InvalidAccessKeyId", Message: "The key " + bucket.WriterKey + " with " + bucket.WriterSecret + " is not known"}
	})
	command(cli.CollectorExitRuntime, "AZ-1213", "storage", "maintain", "--config", path)
	bucket.Server.Fail(nil)
	command(cli.ExitOK, "Archived", "storage", "maintain", "--config", path)
	command(cli.ExitOK, "Every check passed", "storage", "check", "--config", path)
	command(cli.ExitOK, past.String(), "storage", "days", "--config", path)
	backup := filepath.Join(dir, "backup.tar.zst")
	command(cli.ExitOK, "Backup written", "backup", "--with-calls", "--out", backup, "--config", path)
	command(cli.ExitOK, "is complete", "restore", "--verify-only", "--in", backup, "--config", path)
	command(12, "AZ-1241", "restore", "--in", backup, "--config", path)
	command(cli.ExitOK, "still stored", "storage", "rehydrate", past.String(), "--types", "calls", "--config", path)
	proxy.set(true)
	for _, args := range [][]string{{"storage", "check"}, {"storage", "days"}, {"storage", "maintain"}, {"backup", "--out", backup + "2"}} {
		command(cli.CollectorExitRuntime, "", append(args, "--config", path)...)
	}
	proxy.set(false)
	f := filepath.Join(dir, "dsn")
	unknown, err := url.Parse(r.Maintenance)
	if err != nil {
		t.Fatal(err)
	}
	unknown.User = url.UserPassword("nobody", c.Password)
	if err := os.WriteFile(f, []byte(unknown.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	command(cli.CollectorExitRuntime, "AZ-1201", "storage", "maintain", "--maintenance-dsn-file", f, "--config", path)

	// What they leave behind: the audit files and a backup without
	// --with-secrets.
	audit, err := filepath.Glob(filepath.Join(state, "audit", "*.jsonl"))
	if err != nil || len(audit) == 0 {
		t.Fatalf("audit files: %v %v", audit, err)
	}
	for _, p := range audit {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		add("audit files", b)
	}
	packed, err := os.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer packed.Close()
	dec, err := zstd.NewReader(packed)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	b, err := io.ReadAll(dec)
	if err != nil {
		t.Fatal(err)
	}
	add("backup", b)

	// The search means something only where the failures were reported.
	for origin, text := range map[string]string{"log": "AZ-1160", "events": "sink_failing", "status": `"storage"`, "diagnostic bundle": "T_WRITER", "backup": "T_WRITER", "metrics": "collector_storage"} {
		if !bytes.Contains(shown[origin], []byte(text)) {
			t.Errorf("%s does not hold %q", origin, text)
		}
	}
	for origin, b := range shown {
		for name, v := range secrets {
			if i := bytes.Index(b, []byte(v)); i >= 0 {
				t.Errorf("%s in the %s", name, origin)
			}
		}
	}
}
