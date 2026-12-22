// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	hidden    = "do-not-print-me"
	verified  = "postgres://aztarn_writer:" + hidden + "@db.example.com/aztarn?sslmode=verify-full&sslrootcert=system"
	unchecked = "postgres://aztarn_writer:" + hidden + "@db.example.com/aztarn?sslmode=require"
)

var pgVars = map[string]string{"W": verified, "R": verified, "M": verified, "PLAIN": unchecked, "AK": hidden, "SK": hidden}

const pgYAML = `storage:
  postgres:
    writer: {dsn_env: W}
    reader: {dsn_env: R}
  disk: {max_bytes: 100GiB}
`

func storageErrs(t *testing.T, y string, env Env) string {
	t.Helper()
	errs := Check(mustParse(t, y, env), env, 4)
	for _, e := range errs {
		if strings.Contains(e.Error(), hidden) {
			t.Errorf("a credential is in the message: %s", e.Key)
		}
	}
	return keys(errs)
}

// Requirements: 003/FR-013, 003/FR-031
func TestStorageDefaults(t *testing.T) {
	s := mustParse(t, "", testEnv(nil, nil)).Storage
	d := func(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }
	checks := map[string]bool{
		"backend": s.Backend == "postgres", "read_timeout": s.ReadTimeout.D() == 5*time.Second,
		"postgres.roles":              s.Postgres.Roles.Writer == "aztarn_writer" && s.Postgres.Roles.Reader == "aztarn_reader",
		"postgres.reader_connections": s.Postgres.ReaderConnections == 4, "postgres.async_commit": s.Postgres.AsyncCommit,
		"postgres.allow_insecure_tls": !s.Postgres.AllowInsecureTLS, "sqlite.dir": s.SQLite.Dir == "/var/lib/aztarn/data",
		"disk.path": s.Disk.Path == "" && s.DiskPath() == "", "disk.min_free_pct": s.Disk.MinFreePct == 10, "disk.max_bytes": s.Disk.MaxBytes == 0,
		"disk.early_drop": !s.Disk.EarlyDrop && s.Disk.EarlyDropMinDays == 3,
		"retention.calls": s.Retention.Calls.D() == d(30), "retention.details": s.Retention.Details.D() == d(15),
		"retention.minute_aggregates":     s.Retention.MinuteAggregates.D() == d(396),
		"retention.non_invite_aggregates": s.Retention.NonInviteAggregates.D() == d(7),
		"retention.non_invite_tx":         s.Retention.NonInviteTx.D() == d(3), "retention.audit": s.Retention.Audit.D() == d(365),
		"retention.rehydrated": s.Retention.Rehydrated.D() == d(7), "non_invite_tx.max_per_day": s.NonInviteTx.MaxPerDay == 1_000_000,
		"maintenance":   s.Maintenance.At == "03:30" && s.Maintenance.PrepareDays == 7,
		"archive":       !s.Archive.Enabled && !s.Archive.PathStyle && s.Archive.BeforeDrop && s.Archive.Compression == "zstd" && s.Archive.SpoolMaxBytes == 1<<30,
		"archive.types": slices.Equal(s.Archive.Types, []string{"calls", "details", "minute_aggregates"}),
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("default of storage.%s is not the documented one", name)
		}
	}
	s.Backend = BackendSQLite
	if s.DiskPath() != s.SQLite.Dir {
		t.Errorf("disk path %q", s.DiskPath())
	}
}

// Requirements: 003/FR-013, 003/FR-031, 003/FR-032
func TestStorageAccepted(t *testing.T) {
	env := testEnv(pgVars, map[string]string{"/etc/aztarn/w.dsn": "host=/run/postgresql dbname=aztarn user=aztarn_writer\n"})
	for name, y := range map[string]string{
		"postgres":             pgYAML,
		"with maintenance":     pgYAML + "    path: /var/lib/postgresql\n",
		"local socket in file": strings.Replace(pgYAML, "dsn_env: W", "dsn_file: /etc/aztarn/w.dsn", 1),
		"sqlite":               "storage: {backend: sqlite}\n",
		"memory":               "storage: {backend: memory}\n",
		"insecure on request":  strings.Replace(strings.Replace(pgYAML, "dsn_env: W", "dsn_env: PLAIN", 1), "    reader:", "    allow_insecure_tls: true\n    reader:", 1),
		"archive": `storage:
  backend: sqlite
  archive: {enabled: true, endpoint: "https://s3.example.com", bucket: calls-archive, prefix: aztarn/site-1, access_key_env: AK, secret_key_env: SK,
    types: [calls, non_invite_tx], object_tags: {class: calls}}
`,
		"archive on loopback": "storage: {backend: sqlite, archive: {enabled: true, endpoint: 'http://127.0.0.1:9000', bucket: calls, access_key_env: AK, secret_key_env: SK}}\n",
	} {
		if name == "with maintenance" {
			y = strings.Replace(pgYAML, "    reader:", "    maintenance: {dsn_env: M}\n    reader:", 1)
		}
		if got := storageErrs(t, y, env); got != "" {
			t.Errorf("%s:\n%s", name, got)
		}
	}
}

// Requirements: 003/FR-013, 003/FR-031, 003/FR-032, 003/FR-020
func TestStorageRefused(t *testing.T) {
	arch := func(rest string) string {
		return "storage: {backend: sqlite, archive: {enabled: true, bucket: calls, endpoint: 'https://s3.example.com', access_key_env: AK, secret_key_env: SK, " + rest + "}}\n"
	}
	sq := func(rest string) string { return "storage: {backend: sqlite, " + rest + "}\n" }
	files := map[string]string{"/etc/aztarn/open.dsn": verified, "/etc/aztarn/empty.dsn": "\n", "/etc/aztarn/bad.dsn": "postgres://u:" + hidden + "@[::1/x"}
	env := testEnv(pgVars, files)
	env.FileMode = func(p string) (fs.FileMode, error) {
		switch p {
		case "/etc/aztarn/open.dsn":
			return 0o640, nil
		case "/etc/aztarn/missing.dsn":
			return 0, fs.ErrNotExist
		}
		return 0o600, nil
	}
	pg := func(old, new string) string { return strings.Replace(pgYAML, old, new, 1) }
	const inv, rng = "AZ-1140 storage.", "AZ-1141 storage."
	for _, c := range []struct{ name, yaml, want string }{
		{"no storage section", "", inv + "disk\n" + inv + "postgres.writer\n" + inv + "postgres.reader\n"},
		{"unknown backend", "storage: {backend: mysql}\n", inv + "backend\n"},
		{"both env and file", pg("dsn_env: W", "dsn_env: W, dsn_file: /x"), inv + "postgres.writer\n"},
		{"variable not set", pg("dsn_env: W", "dsn_env: NOPE"), inv + "postgres.writer.dsn_env\n"},
		{"file missing", pg("dsn_env: W", "dsn_file: /etc/aztarn/missing.dsn"), inv + "postgres.writer.dsn_file\n"},
		{"file empty", pg("dsn_env: W", "dsn_file: /etc/aztarn/empty.dsn"), inv + "postgres.writer.dsn_file\n"},
		{"file open to the group", pg("dsn_env: W", "dsn_file: /etc/aztarn/open.dsn"), inv + "postgres.writer.dsn_file\n"},
		{"not a connection string", pg("dsn_env: W", "dsn_file: /etc/aztarn/bad.dsn"), inv + "postgres.writer\n"},
		{"named maintenance variable not set", pg("    reader:", "    maintenance: {dsn_env: NOPE}\n    reader:"), inv + "postgres.maintenance.dsn_env\n"},
		{"remote without verify-full", pg("dsn_env: R", "dsn_env: PLAIN"), inv + "postgres.reader\n"},
		{"postgres without a disk limit", pg("  disk: {max_bytes: 100GiB}\n", ""), inv + "disk\n"},
		{"role name", pg("    reader:", "    roles: {writer: 'a\"b'}\n    reader:"), inv + "postgres.roles.writer\n"},
		{"one role for both", pg("    reader:", "    roles: {writer: x, reader: x}\n    reader:"), inv + "postgres.roles\n"},
		{"reader connections", pg("    reader:", "    reader_connections: 33\n    reader:"), rng + "postgres.reader_connections\n"},
		{"read timeout", sq("read_timeout: 50ms"), rng + "read_timeout\n"},
		{"relative directories", sq("sqlite: {dir: data}, disk: {path: data}"), inv + "sqlite.dir\n" + inv + "disk.path\n"},
		{"disk ranges", sq("disk: {min_free_pct: 51, early_drop_min_days: 0}"), rng + "disk.min_free_pct\n" + rng + "disk.early_drop_min_days\n"},
		{"details longer than calls", sq("retention: {calls: 10d, details: 11d}"), rng + "retention.details\n"},
		{"part of a day", sq("retention: {calls: 732h}"), inv + "retention.calls\n"},
		{"short retentions", sq("retention: {non_invite_tx: 1h, audit: 29d}"), rng + "retention.non_invite_tx\n" + rng + "retention.audit\n"},
		{"transactions per day", sq("non_invite_tx: {max_per_day: -1}"), rng + "non_invite_tx.max_per_day\n"},
		{"maintenance", sq("maintenance: {at: '3:30', prepare_days: 1}"), inv + "maintenance.at\n" + rng + "maintenance.prepare_days\n"},
		{"archive without its settings", sq("archive: {enabled: true}"), inv + "archive.endpoint\n" + inv + "archive.bucket\n" + inv + "archive\n" + inv + "archive\n"},
		{"archive over HTTP", sq("archive: {endpoint: 'http://s3.example.com'}"), inv + "archive.endpoint\n"},
		{"credentials in the endpoint", sq("archive: {endpoint: 'https://a:" + hidden + "@s3.example.com'}"), inv + "archive.endpoint\n"},
		{"bucket in the endpoint", sq("archive: {endpoint: 'https://s3.example.com/calls'}"), inv + "archive.endpoint\n"},
		{"half of the read credentials", arch("read_access_key_env: AK"), inv + "archive\n"},
		{"archive types", arch("types: [calls, calls, sms]"), inv + "archive.types[1]\n" + inv + "archive.types[2]\n"},
		{"no archive types", arch("types: []"), inv + "archive.types\n"},
		{"archive names", arch("prefix: /a/, region: 'x y', compression: gzip"), inv + "archive.region\n" + inv + "archive.prefix\n" + inv + "archive.compression\n"},
		{"spool", arch("spool_dir: tmp, spool_max_bytes: 1MiB"), inv + "archive.spool_dir\n" + rng + "archive.spool_max_bytes\n"},
	} {
		if got := storageErrs(t, c.yaml, env); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
	tags := map[string]string{}
	for i := range 11 {
		tags[fmt.Sprintf("k%d", i)] = "v"
	}
	c := mustParse(t, "storage: {backend: sqlite}\n", env)
	c.Storage.Archive.ObjectTags = maps.Clone(tags)
	if got := keys(Validate(c, 4)); got != rng+"archive.object_tags\n" {
		t.Errorf("11 tags:\n%s", got)
	}
	c.Storage.Archive.ObjectTags = map[string]string{strings.Repeat("k", 129): "v"}
	if got := keys(Validate(c, 4)); got != inv+"archive.object_tags\n" {
		t.Errorf("long tag:\n%s", got)
	}
}

// Requirements: 003/FR-032
func TestCheckDSN(t *testing.T) {
	for dsn, ok := range map[string]bool{
		verified:                                                    true,
		unchecked:                                                   false,
		"host=db.example.com sslmode=verify-ca":                     false,
		"host=db.example.com sslmode=prefer":                        false,
		"host=db.example.com sslmode=disable":                       false,
		"host=db.example.com":                                       false,
		"host=127.0.0.1 sslmode=disable":                            true,
		"host=localhost sslmode=prefer":                             true,
		"postgres://[::1]:5432/aztarn?sslmode=disable":              true,
		"host=/run/postgresql":                                      true,
		"host=db.example.com hostaddr=192.0.2.1 sslmode=disable":    false,
		"postgres://localhost,db.example.com/aztarn?sslmode=prefer": false,
		"postgres://a.example.com,b.example.com/aztarn?sslmode=verify-full&sslrootcert=system":     true,
		"postgres://db.example.com/aztarn?sslmode=verify-full&sslrootcert=/nonexistent/aztarn.crt": false,
		"port=many password=" + hidden: false,
	} {
		err := CheckDSN(dsn, false)
		if (err == nil) != ok {
			t.Errorf("%s: %v", strings.ReplaceAll(dsn, hidden, "…"), err)
		}
		if err != nil && strings.Contains(err.Error(), hidden) {
			t.Error("a password is in the message")
		}
	}
	if err := CheckDSN(unchecked, true); err != nil {
		t.Errorf("allowed on request: %v", err)
	}
	if err := CheckDSN("port=many", true); err == nil {
		t.Error("invalid string accepted")
	}
}

// Requirements: 003/FR-032
func TestReadSecretAgain(t *testing.T) {
	files := map[string]string{"/f": "one\n"}
	env := testEnv(nil, files)
	for _, want := range []string{"one", "two"} {
		files["/f"] = want
		if got, err := ReadSecret(env, "", "/f"); err != nil || got != want {
			t.Errorf("%q %v", got, err)
		}
	}
	if m := RedactedMap(mustParse(t, pgYAML, testEnv(pgVars, nil))); strings.Contains(fmt.Sprint(m), hidden) || m["storage"] == nil {
		t.Error("the diagnostic view holds a credential")
	}
}
