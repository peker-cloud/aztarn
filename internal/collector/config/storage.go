// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Storage backends (storage.backend).
const (
	BackendPostgres = "postgres"
	BackendSQLite   = "sqlite"
	BackendMemory   = "memory" // tests and evaluation: calls are lost at stop
)

// Storage is the storage section (spec 003 contracts/configuration.md).
// Credentials are never part of it: a key names the environment variable or
// the file that holds one, and ReadSecret reads it when it is needed.
type Storage struct {
	Backend     string   `yaml:"backend" default:"postgres" reload:"restart" doc:"cfg.collector.storage.backend"`
	ReadTimeout Duration `yaml:"read_timeout" default:"5s" reload:"sighup" doc:"cfg.collector.storage.read_timeout"`
	Postgres    struct {
		Writer struct {
			DSNEnv  string `yaml:"dsn_env" reload:"restart" doc:"cfg.collector.storage.postgres.writer.dsn_env"`
			DSNFile string `yaml:"dsn_file" reload:"restart" doc:"cfg.collector.storage.postgres.writer.dsn_file"`
		} `yaml:"writer"`
		Reader struct {
			DSNEnv  string `yaml:"dsn_env" reload:"restart" doc:"cfg.collector.storage.postgres.reader.dsn_env"`
			DSNFile string `yaml:"dsn_file" reload:"restart" doc:"cfg.collector.storage.postgres.reader.dsn_file"`
		} `yaml:"reader"`
		Maintenance struct {
			DSNEnv  string `yaml:"dsn_env" reload:"restart" doc:"cfg.collector.storage.postgres.maintenance.dsn_env"`
			DSNFile string `yaml:"dsn_file" reload:"restart" doc:"cfg.collector.storage.postgres.maintenance.dsn_file"`
		} `yaml:"maintenance"`
		Roles struct {
			Writer string `yaml:"writer" default:"aztarn_writer" reload:"restart" doc:"cfg.collector.storage.postgres.roles.writer"`
			Reader string `yaml:"reader" default:"aztarn_reader" reload:"restart" doc:"cfg.collector.storage.postgres.roles.reader"`
		} `yaml:"roles"`
		ReaderConnections int  `yaml:"reader_connections" default:"4" reload:"restart" doc:"cfg.collector.storage.postgres.reader_connections"`
		AsyncCommit       bool `yaml:"async_commit" default:"true" reload:"sighup" doc:"cfg.collector.storage.postgres.async_commit"`
		AllowInsecureTLS  bool `yaml:"allow_insecure_tls" default:"false" reload:"restart" doc:"cfg.collector.storage.postgres.allow_insecure_tls"`
	} `yaml:"postgres"`
	SQLite struct {
		Dir string `yaml:"dir" default:"/var/lib/aztarn/data" reload:"restart" doc:"cfg.collector.storage.sqlite.dir"`
	} `yaml:"sqlite"`
	Disk struct {
		Path             string `yaml:"path" reload:"restart" doc:"cfg.collector.storage.disk.path"`
		MinFreePct       int    `yaml:"min_free_pct" default:"10" reload:"sighup" doc:"cfg.collector.storage.disk.min_free_pct"`
		MaxBytes         Bytes  `yaml:"max_bytes" default:"0" reload:"sighup" doc:"cfg.collector.storage.disk.max_bytes"`
		EarlyDrop        bool   `yaml:"early_drop" default:"false" reload:"sighup" doc:"cfg.collector.storage.disk.early_drop"`
		EarlyDropMinDays int    `yaml:"early_drop_min_days" default:"3" reload:"sighup" doc:"cfg.collector.storage.disk.early_drop_min_days"`
	} `yaml:"disk"`
	Retention struct {
		Calls               Duration `yaml:"calls" default:"30d" reload:"sighup" doc:"cfg.collector.storage.retention.calls"`
		Details             Duration `yaml:"details" default:"15d" reload:"sighup" doc:"cfg.collector.storage.retention.details"`
		MinuteAggregates    Duration `yaml:"minute_aggregates" default:"396d" reload:"sighup" doc:"cfg.collector.storage.retention.minute_aggregates"`
		QualityMinute       Duration `yaml:"quality_minute" default:"30d" reload:"sighup" doc:"cfg.collector.storage.retention.quality_minute"`
		NonInviteAggregates Duration `yaml:"non_invite_aggregates" default:"7d" reload:"sighup" doc:"cfg.collector.storage.retention.non_invite_aggregates"`
		NonInviteTx         Duration `yaml:"non_invite_tx" default:"3d" reload:"sighup" doc:"cfg.collector.storage.retention.non_invite_tx"`
		Audit               Duration `yaml:"audit" default:"365d" reload:"sighup" doc:"cfg.collector.storage.retention.audit"`
		Rehydrated          Duration `yaml:"rehydrated" default:"7d" reload:"sighup" doc:"cfg.collector.storage.retention.rehydrated"`
		Alerts              Duration `yaml:"alerts" default:"90d" reload:"sighup" doc:"cfg.collector.storage.retention.alerts"`
	} `yaml:"retention"`
	NonInviteTx struct {
		MaxPerDay int `yaml:"max_per_day" default:"1000000" reload:"sighup" doc:"cfg.collector.storage.non_invite_tx.max_per_day"`
	} `yaml:"non_invite_tx"`
	Maintenance struct {
		At          string `yaml:"at" default:"03:30" reload:"sighup" doc:"cfg.collector.storage.maintenance.at"`
		PrepareDays int    `yaml:"prepare_days" default:"7" reload:"sighup" doc:"cfg.collector.storage.maintenance.prepare_days"`
	} `yaml:"maintenance"`
	Archive struct {
		Enabled           bool              `yaml:"enabled" default:"false" reload:"sighup" doc:"cfg.collector.storage.archive.enabled"`
		Endpoint          string            `yaml:"endpoint" reload:"sighup" doc:"cfg.collector.storage.archive.endpoint"`
		Region            string            `yaml:"region" reload:"sighup" doc:"cfg.collector.storage.archive.region"`
		Bucket            string            `yaml:"bucket" reload:"sighup" doc:"cfg.collector.storage.archive.bucket"`
		Prefix            string            `yaml:"prefix" reload:"sighup" doc:"cfg.collector.storage.archive.prefix"`
		PathStyle         bool              `yaml:"path_style" default:"false" reload:"sighup" doc:"cfg.collector.storage.archive.path_style"`
		AccessKeyEnv      string            `yaml:"access_key_env" reload:"sighup" doc:"cfg.collector.storage.archive.access_key_env"`
		AccessKeyFile     string            `yaml:"access_key_file" reload:"sighup" doc:"cfg.collector.storage.archive.access_key_file"`
		SecretKeyEnv      string            `yaml:"secret_key_env" reload:"sighup" doc:"cfg.collector.storage.archive.secret_key_env"`
		SecretKeyFile     string            `yaml:"secret_key_file" reload:"sighup" doc:"cfg.collector.storage.archive.secret_key_file"`
		ReadAccessKeyEnv  string            `yaml:"read_access_key_env" reload:"sighup" doc:"cfg.collector.storage.archive.read_access_key_env"`
		ReadAccessKeyFile string            `yaml:"read_access_key_file" reload:"sighup" doc:"cfg.collector.storage.archive.read_access_key_file"`
		ReadSecretKeyEnv  string            `yaml:"read_secret_key_env" reload:"sighup" doc:"cfg.collector.storage.archive.read_secret_key_env"`
		ReadSecretKeyFile string            `yaml:"read_secret_key_file" reload:"sighup" doc:"cfg.collector.storage.archive.read_secret_key_file"`
		Types             []string          `yaml:"types" default:"calls,details,minute_aggregates" reload:"sighup" doc:"cfg.collector.storage.archive.types"`
		BeforeDrop        bool              `yaml:"before_drop" default:"true" reload:"sighup" doc:"cfg.collector.storage.archive.before_drop"`
		Compression       string            `yaml:"compression" default:"zstd" reload:"sighup" doc:"cfg.collector.storage.archive.compression"`
		ObjectTags        map[string]string `yaml:"object_tags" reload:"sighup" doc:"cfg.collector.storage.archive.object_tags"`
		SpoolDir          string            `yaml:"spool_dir" reload:"sighup" doc:"cfg.collector.storage.archive.spool_dir"`
		SpoolMaxBytes     Bytes             `yaml:"spool_max_bytes" default:"1GiB" reload:"sighup" doc:"cfg.collector.storage.archive.spool_max_bytes"`
	} `yaml:"archive"`
}

// ArchiveTypes are the values of storage.archive.types.
var ArchiveTypes = []string{"calls", "details", "minute_aggregates", "non_invite_aggregates", "non_invite_tx"}

// Limits of storage.archive.object_tags, those of the S3 API.
const (
	maxObjectTags = 10
	maxTagKey     = 128
	maxTagValue   = 256
)

const (
	day          = 24 * time.Hour
	maxRetention = 36500 * day
	// minAudit keeps the audit log long enough to be of use.
	minAudit = 30 * day
)

var (
	roleName   = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`) })
	bucketName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`) })
	prefixName = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.=-]*(/[A-Za-z0-9_-][A-Za-z0-9_.=-]*)*$`)
	})
	regionName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9-]{1,64}$`) })
)

// DiskPath returns the path whose volume is watched, or an empty text.
func (s *Storage) DiskPath() string {
	if s.Disk.Path == "" && s.Backend == BackendSQLite {
		return s.SQLite.Dir
	}
	return s.Disk.Path
}

// ReadSecret reads a credential from the variable envName or the file path,
// whichever is set. Errors name the variable or file, never its content. A
// file must not be readable by the group or others.
func ReadSecret(env Env, envName, file string) (string, error) {
	if envName != "" {
		if env.Getenv != nil {
			if v := strings.TrimSpace(env.Getenv(envName)); v != "" {
				return v, nil
			}
		}
		return "", fmt.Errorf("environment variable %s is empty or not set", envName)
	}
	if env.FileMode != nil {
		m, err := env.FileMode(file)
		if err != nil {
			return "", err
		}
		if m.Perm()&^0o600 != 0 {
			return "", fmt.Errorf("file %s has mode %04o; it must be 0600 or stricter", file, m.Perm())
		}
	}
	if env.ReadFile == nil {
		return "", fmt.Errorf("file %s cannot be read", file)
	}
	b, err := env.ReadFile(file)
	if err != nil {
		return "", err
	}
	if v := strings.TrimSpace(string(b)); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("file %s is empty", file)
}

// CheckDSN checks a PostgreSQL connection string: it must parse and, for a
// host reached over the network, verify the server's certificate and name.
// Errors never contain the string.
func CheckDSN(dsn string, allowInsecureTLS bool) error {
	c, err := pgconn.ParseConfig(dsn)
	if err != nil {
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			return fmt.Errorf("the connection string names a file that cannot be read: %w", pe)
		}
		return errors.New("not a valid PostgreSQL connection string")
	}
	if allowInsecureTLS {
		return nil
	}
	verified := func(host string, insecure, name bool) error {
		if localHost(host) || !insecure && name {
			return nil
		}
		return fmt.Errorf("host %s is not local, so the connection string needs sslmode=verify-full (or set storage.postgres.allow_insecure_tls)", host)
	}
	errs := []error{verified(c.Host, c.TLSConfig == nil || c.TLSConfig.InsecureSkipVerify, c.TLSConfig != nil && c.TLSConfig.ServerName != "")}
	for _, f := range c.Fallbacks {
		errs = append(errs, verified(f.Host, f.TLSConfig == nil || f.TLSConfig.InsecureSkipVerify, f.TLSConfig != nil && f.TLSConfig.ServerName != ""))
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// localHost accepts a Unix socket directory, localhost or a loopback
// address.
func localHost(h string) bool {
	if isAbs(h) || strings.HasPrefix(h, "@") || strings.EqualFold(h, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.Unmap().IsLoopback()
}

func validateStorage(c *Config, bad func(string, string, ...any), rng func(string, bool, string, ...any)) {
	s := &c.Storage
	switch s.Backend {
	case BackendPostgres, BackendSQLite, BackendMemory:
	default:
		bad("storage.backend", "%q is not postgres, sqlite or memory", s.Backend)
	}
	rng("storage.read_timeout", s.ReadTimeout.D() >= 100*time.Millisecond && s.ReadTimeout.D() <= time.Minute, "must be 100ms–60s")

	p := &s.Postgres
	for _, r := range []struct{ key, name string }{{"writer", p.Roles.Writer}, {"reader", p.Roles.Reader}} {
		if !roleName().MatchString(r.name) {
			bad("storage.postgres.roles."+r.key, "%q is not a role name of 1–63 characters a-z, 0-9 and _", r.name)
		}
	}
	if p.Roles.Writer == p.Roles.Reader {
		bad("storage.postgres.roles", "the writer and the reader must be different roles")
	}
	rng("storage.postgres.reader_connections", p.ReaderConnections >= 1 && p.ReaderConnections <= 32, "must be 1–32")
	if s.Backend == BackendPostgres && s.Disk.Path == "" && s.Disk.MaxBytes == 0 {
		bad("storage.disk", "postgres needs disk.path (a path on the database volume) or disk.max_bytes (a maximum size), so that storage cannot fill the disk")
	}
	if !isAbs(s.SQLite.Dir) {
		bad("storage.sqlite.dir", "%q is not an absolute path", s.SQLite.Dir)
	}
	if s.Disk.Path != "" && !isAbs(s.Disk.Path) {
		bad("storage.disk.path", "%q is not an absolute path", s.Disk.Path)
	}
	rng("storage.disk.min_free_pct", s.Disk.MinFreePct >= 1 && s.Disk.MinFreePct <= 50, "must be 1–50")
	rng("storage.disk.early_drop_min_days", s.Disk.EarlyDropMinDays >= 1 && s.Disk.EarlyDropMinDays <= 36500, "must be 1–36500")

	t := &s.Retention
	for _, r := range []struct {
		key string
		v   Duration
		min time.Duration
	}{
		{"calls", t.Calls, day},
		{"details", t.Details, day},
		{"minute_aggregates", t.MinuteAggregates, day},
		{"quality_minute", t.QualityMinute, day},
		{"non_invite_aggregates", t.NonInviteAggregates, day},
		{"non_invite_tx", t.NonInviteTx, day},
		{"audit", t.Audit, minAudit},
		{"rehydrated", t.Rehydrated, day},
	} {
		key := "storage.retention." + r.key
		switch d := r.v.D(); {
		case d < r.min || d > maxRetention:
			rng(key, false, "must be %d–36500 days", int(r.min/day))
		case d%day != 0:
			bad(key, "must be whole days, such as 30d")
		}
	}
	rng("storage.retention.details", t.Details <= t.Calls, "must not be longer than storage.retention.calls")
	rng("storage.non_invite_tx.max_per_day", s.NonInviteTx.MaxPerDay >= 0 && s.NonInviteTx.MaxPerDay <= 1_000_000_000, "must be 0–1000000000")
	if _, err := time.Parse("15:04", s.Maintenance.At); err != nil || len(s.Maintenance.At) != 5 {
		bad("storage.maintenance.at", "%q is not a time such as 03:30", s.Maintenance.At)
	}
	rng("storage.maintenance.prepare_days", s.Maintenance.PrepareDays >= 2 && s.Maintenance.PrepareDays <= 30, "must be 2–30")

	validateArchive(s, bad, rng)
}

func validateArchive(s *Storage, bad func(string, string, ...any), rng func(string, bool, string, ...any)) {
	const k = "storage.archive."
	a := &s.Archive
	switch {
	case a.Endpoint != "":
		if msg := checkEndpoint(a.Endpoint); msg != "" {
			bad(k+"endpoint", "%s", msg)
		}
	case a.Enabled:
		bad(k+"endpoint", "the archive needs the address of its storage service")
	}
	if (a.Bucket != "" || a.Enabled) && !bucketName().MatchString(a.Bucket) {
		bad(k+"bucket", "%q is not a bucket name", a.Bucket)
	}
	if a.Region != "" && !regionName().MatchString(a.Region) {
		bad(k+"region", "%q is not a region name", a.Region)
	}
	if a.Prefix != "" && (!prefixName().MatchString(a.Prefix) || len(a.Prefix) > 512) {
		bad(k+"prefix", "%q is not a prefix such as aztarn/site-1, without a slash at the start or end", a.Prefix)
	}
	if a.Enabled && len(a.Types) == 0 {
		bad(k+"types", "at least one data type is required")
	}
	for i, t := range a.Types {
		switch {
		case !slices.Contains(ArchiveTypes, t):
			bad(fmt.Sprintf("%stypes[%d]", k, i), "%q is not one of %s", t, strings.Join(ArchiveTypes, ", "))
		case slices.Index(a.Types, t) != i:
			bad(fmt.Sprintf("%stypes[%d]", k, i), "%q is listed twice", t)
		}
	}
	if a.Compression != "zstd" && a.Compression != "none" {
		bad(k+"compression", "%q is not zstd or none", a.Compression)
	}
	rng(k+"object_tags", len(a.ObjectTags) <= maxObjectTags, "at most %d tags are allowed", maxObjectTags)
	for key, v := range a.ObjectTags {
		if key == "" || len(key) > maxTagKey || len(v) > maxTagValue {
			bad(k+"object_tags", "tag %q: the key must have 1–%d characters and the value at most %d", key, maxTagKey, maxTagValue)
		}
	}
	if a.SpoolDir != "" && !isAbs(a.SpoolDir) {
		bad(k+"spool_dir", "%q is not an absolute path", a.SpoolDir)
	}
	rng(k+"spool_max_bytes", a.SpoolMaxBytes >= 64<<20, "must be at least 64MiB")
}

// checkEndpoint returns what is not accepted in the archive endpoint. The
// message does not repeat the value, which could hold credentials.
func checkEndpoint(s string) string {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http":
		return "not an address such as https://s3.example.com"
	case u.User != nil:
		return "credentials do not belong here; use access_key_* and secret_key_*"
	case u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "":
		return "must have only a scheme, a host and a port"
	case u.Scheme == "http" && !localHost(u.Hostname()):
		return "HTTPS is required unless the address is a loopback address"
	}
	return ""
}

// checkSecrets reads every credential that the storage section names and
// reports the ones that are missing or not accepted. The values are not
// kept. With maintenanceOnly those of the writer and the reader are left out,
// and the maintenance credential is required.
func checkSecrets(c *Config, env Env, maintenanceOnly bool) Errors {
	var errs Errors
	bad := func(key, msg string) { errs = append(errs, Error{Key: key, Code: codeInvalid, Msg: msg}) }
	// read reports the value of a secret, or false. Both keys empty is an
	// error only when it is required.
	read := func(key, name, envName, file string, required bool) (string, bool) {
		if envName != "" && file != "" || required && envName == "" && file == "" {
			bad(key, fmt.Sprintf("set exactly one of %s_env and %s_file", name, name))
			return "", false
		}
		if envName == "" && file == "" {
			return "", false
		}
		v, err := ReadSecret(env, envName, file)
		if err != nil {
			kind := "_env"
			if file != "" {
				kind = "_file"
			}
			bad(key+"."+name+kind, err.Error())
			return "", false
		}
		return v, true
	}

	if p := &c.Storage.Postgres; c.Storage.Backend == BackendPostgres {
		for _, d := range []struct {
			role, env, file string
			required        bool
		}{
			{"writer", p.Writer.DSNEnv, p.Writer.DSNFile, true},
			{"reader", p.Reader.DSNEnv, p.Reader.DSNFile, true},
			{"maintenance", p.Maintenance.DSNEnv, p.Maintenance.DSNFile, maintenanceOnly},
		} {
			if maintenanceOnly && d.role != "maintenance" {
				continue
			}
			key := "storage.postgres." + d.role
			if dsn, ok := read(key, "dsn", d.env, d.file, d.required); ok {
				if err := CheckDSN(dsn, p.AllowInsecureTLS); err != nil {
					bad(key, err.Error())
				}
			}
		}
	}
	if a := &c.Storage.Archive; a.Enabled {
		const k = "storage.archive"
		read(k, "access_key", a.AccessKeyEnv, a.AccessKeyFile, true)
		read(k, "secret_key", a.SecretKeyEnv, a.SecretKeyFile, true)
	}
	// Reading back is optional, but needs both parts. They are only named
	// here: just `aztarn storage rehydrate` needs their values (FR-020).
	if a := &c.Storage.Archive; a.ReadAccessKeyEnv+a.ReadAccessKeyFile+a.ReadSecretKeyEnv+a.ReadSecretKeyFile != "" {
		for _, x := range [][3]string{{"read_access_key", a.ReadAccessKeyEnv, a.ReadAccessKeyFile}, {"read_secret_key", a.ReadSecretKeyEnv, a.ReadSecretKeyFile}} {
			if (x[1] == "") == (x[2] == "") {
				bad("storage.archive", fmt.Sprintf("set exactly one of %s_env and %s_file", x[0], x[0]))
			}
		}
	}
	return errs
}

// CheckMaintenance is Check for a command that does only maintenance: it can
// run as a user that reads none of the service's other credentials.
func CheckMaintenance(c *Config, env Env) Errors {
	return append(Validate(c, 0), checkSecrets(c, env, true)...)
}

// RetentionChanges names the retentions that differ, as "key: old -> new".
func RetentionChanges(old, next *Config) []string {
	a, b := &old.Storage.Retention, &next.Storage.Retention
	var out []string
	for _, r := range []struct {
		key  string
		a, b Duration
	}{
		{"calls", a.Calls, b.Calls},
		{"details", a.Details, b.Details},
		{"minute_aggregates", a.MinuteAggregates, b.MinuteAggregates},
		{"quality_minute", a.QualityMinute, b.QualityMinute},
		{"non_invite_aggregates", a.NonInviteAggregates, b.NonInviteAggregates},
		{"non_invite_tx", a.NonInviteTx, b.NonInviteTx},
		{"audit", a.Audit, b.Audit},
		{"rehydrated", a.Rehydrated, b.Rehydrated},
		{"alerts", a.Alerts, b.Alerts},
	} {
		if r.a != r.b {
			out = append(out, fmt.Sprintf("storage.retention.%s: %dd -> %dd", r.key, r.a.D()/day, r.b.D()/day))
		}
	}
	return out
}
