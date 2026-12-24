// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/conf"
)

// API is the api section (spec 004 contracts/configuration.md).
type API struct {
	Enabled bool   `yaml:"enabled" default:"true" reload:"restart" doc:"cfg.collector.api.enabled"`
	Listen  string `yaml:"listen" default:"127.0.0.1:9063" reload:"restart" doc:"cfg.collector.api.listen"`
	TLS     struct {
		CertFile string `yaml:"cert_file" reload:"sighup" doc:"cfg.collector.api.tls.cert_file"`
		KeyFile  string `yaml:"key_file" reload:"sighup" doc:"cfg.collector.api.tls.key_file"`
	} `yaml:"tls"`
	TrustedProxies        []string `yaml:"trusted_proxies" reload:"sighup" doc:"cfg.collector.api.trusted_proxies"`
	MaxConnections        int      `yaml:"max_connections" default:"512" reload:"sighup" doc:"cfg.collector.api.max_connections"`
	MaxStreams            int      `yaml:"max_streams" default:"128" reload:"sighup" doc:"cfg.collector.api.max_streams"`
	MaxStreamsPerIdentity int      `yaml:"max_streams_per_identity" default:"4" reload:"sighup" doc:"cfg.collector.api.max_streams_per_identity"`
	StreamMax             Duration `yaml:"stream_max" default:"1h" reload:"sighup" doc:"cfg.collector.api.stream_max"`
	MaxTokens             int      `yaml:"max_tokens" default:"200" reload:"sighup" doc:"cfg.collector.api.max_tokens"`
	Rate                  struct {
		PerIdentity       int `yaml:"per_identity" default:"20" reload:"sighup" doc:"cfg.collector.api.rate.per_identity"`
		PerAddress        int `yaml:"per_address" default:"100" reload:"sighup" doc:"cfg.collector.api.rate.per_address"`
		FailuresPerMinute int `yaml:"failures_per_minute" default:"10" reload:"sighup" doc:"cfg.collector.api.rate.failures_per_minute"`
	} `yaml:"rate"`
}

// Search is the search section.
type Search struct {
	DefaultRange   Duration `yaml:"default_range" default:"1h" reload:"sighup" doc:"cfg.collector.search.default_range"`
	MaxRange       Duration `yaml:"max_range" default:"7d" reload:"sighup" doc:"cfg.collector.search.max_range"`
	Timeout        Duration `yaml:"timeout" default:"10s" reload:"sighup" doc:"cfg.collector.search.timeout"`
	MaxConcurrent  int      `yaml:"max_concurrent" default:"3" reload:"sighup" doc:"cfg.collector.search.max_concurrent"`
	MaxPerIdentity int      `yaml:"max_per_identity" default:"2" reload:"sighup" doc:"cfg.collector.search.max_per_identity"`
}

// DeepSearch is the deep_search section.
type DeepSearch struct {
	Enabled        bool     `yaml:"enabled" default:"true" reload:"sighup" doc:"cfg.collector.deep_search.enabled"`
	CPUCores       float64  `yaml:"cpu_cores" default:"0.5" reload:"sighup" doc:"cfg.collector.deep_search.cpu_cores"`
	ReadRate       Bytes    `yaml:"read_rate" default:"32MiB" reload:"sighup" doc:"cfg.collector.deep_search.read_rate"`
	MaxRunning     int      `yaml:"max_running" default:"2" reload:"sighup" doc:"cfg.collector.deep_search.max_running"`
	MaxPerIdentity int      `yaml:"max_per_identity" default:"1" reload:"sighup" doc:"cfg.collector.deep_search.max_per_identity"`
	MaxQueued      int      `yaml:"max_queued" default:"20" reload:"sighup" doc:"cfg.collector.deep_search.max_queued"`
	MaxRange       Duration `yaml:"max_range" default:"7d" reload:"sighup" doc:"cfg.collector.deep_search.max_range"`
	MaxDuration    Duration `yaml:"max_duration" default:"30m" reload:"sighup" doc:"cfg.collector.deep_search.max_duration"`
	MaxResults     int      `yaml:"max_results" default:"10000" reload:"sighup" doc:"cfg.collector.deep_search.max_results"`
	Expire         Duration `yaml:"expire" default:"24h" reload:"sighup" doc:"cfg.collector.deep_search.expire"`
	PauseQueuePct  int      `yaml:"pause_queue_pct" default:"10" reload:"sighup" doc:"cfg.collector.deep_search.pause_queue_pct"`
}

// SourceURL is the address of the source code of an unmodified version.
const SourceURL = "https://github.com/peker-cloud/aztarn"

// sqliteReaders is the fixed number of simultaneous reads of the SQLite
// backend; one stays free to open calls (R-09).
const sqliteReaders = 4

func validateAPI(c *Config, cpus int, bad func(string, string, ...any), rng func(string, bool, string, ...any), between func(string, Duration, time.Duration, time.Duration, string)) {
	a := &c.API
	if err := conf.HostPort(a.Listen, true); err != nil {
		bad("api.listen", "%v", err)
	} else if a.Enabled && !localListener(a.Listen) && a.TLS.CertFile == "" && len(a.TrustedProxies) == 0 {
		bad("api.listen", "AZ-1310: %s is not an address of this host only, so the API needs api.tls.cert_file and api.tls.key_file, or the reverse proxies that encrypt for it in api.trusted_proxies", a.Listen)
	}
	if (a.TLS.CertFile == "") != (a.TLS.KeyFile == "") {
		bad("api.tls", "set both cert_file and key_file, or neither")
	}
	for i, p := range a.TrustedProxies {
		if x, err := ParseProxy(p); err != nil {
			bad(fmt.Sprintf("api.trusted_proxies[%d]", i), "%q is not an address or a block such as 192.0.2.0/28", p)
		} else if x.Bits() == 0 {
			bad(fmt.Sprintf("api.trusted_proxies[%d]", i), "%s is every address: name the proxies", p)
		}
	}
	rng("api.max_connections", a.MaxConnections >= 1 && a.MaxConnections <= 10_000, "must be 1–10000")
	rng("api.max_streams", a.MaxStreams >= 0 && a.MaxStreams <= 10_000, "must be 0–10000")
	rng("api.max_streams_per_identity", a.MaxStreamsPerIdentity >= 1 && a.MaxStreamsPerIdentity <= 1000, "must be 1–1000")
	between("api.stream_max", a.StreamMax, time.Minute, day, "1m–24h")
	rng("api.max_tokens", a.MaxTokens >= 1 && a.MaxTokens <= 1000, "must be 1–1000")
	rng("api.rate.per_identity", a.Rate.PerIdentity >= 1 && a.Rate.PerIdentity <= 10_000, "must be 1–10000")
	rng("api.rate.per_address", a.Rate.PerAddress >= 1 && a.Rate.PerAddress <= 100_000, "must be 1–100000")
	rng("api.rate.failures_per_minute", a.Rate.FailuresPerMinute >= 1 && a.Rate.FailuresPerMinute <= 10_000, "must be 1–10000")

	s := &c.Search
	between("search.max_range", s.MaxRange, time.Hour, 400*day, "1h–400d")
	rng("search.default_range", s.DefaultRange.D() >= time.Minute && s.DefaultRange <= s.MaxRange, "must be at least 1m and not above search.max_range")
	between("search.timeout", s.Timeout, time.Second, 25*time.Second, "1s–25s")
	readers := 0
	switch c.Storage.Backend {
	case BackendPostgres:
		readers = c.Storage.Postgres.ReaderConnections
		rng("storage.postgres.reader_connections", !a.Enabled || readers >= 2, "must be at least 2 while the API is enabled: one stays free to open calls")
	case BackendSQLite:
		readers = sqliteReaders
	}
	rng("search.max_concurrent", s.MaxConcurrent >= 1 && s.MaxConcurrent <= 31, "must be 1–31")
	if a.Enabled && readers >= 2 && s.MaxConcurrent >= readers {
		rng("search.max_concurrent", false, "must be below the %d connections that read, so that one stays free to open calls", readers)
	}
	rng("search.max_per_identity", s.MaxPerIdentity >= 1 && s.MaxPerIdentity <= 31, "must be 1–31")

	d := &c.DeepSearch
	rng("deep_search.cpu_cores", d.CPUCores >= 0.05 && d.CPUCores <= float64(cpus), "must be 0.05–%d (the number of CPUs)", cpus)
	rng("deep_search.read_rate", d.ReadRate >= 1<<20 && d.ReadRate <= 64<<30, "must be 1MiB–64GiB")
	rng("deep_search.max_running", d.MaxRunning >= 1 && d.MaxRunning <= 16, "must be 1–16")
	rng("deep_search.max_per_identity", d.MaxPerIdentity >= 1 && d.MaxPerIdentity <= 16, "must be 1–16")
	rng("deep_search.max_queued", d.MaxQueued >= 0 && d.MaxQueued <= 80, "must be 0–80")
	between("deep_search.max_range", d.MaxRange, time.Hour, 400*day, "1h–400d")
	between("deep_search.max_duration", d.MaxDuration, time.Minute, day, "1m–24h")
	rng("deep_search.max_results", d.MaxResults >= 1 && d.MaxResults <= 100_000, "must be 1–100000")
	between("deep_search.expire", d.Expire, time.Hour, 30*day, "1h–30d")
	rng("deep_search.pause_queue_pct", d.PauseQueuePct >= 1 && d.PauseQueuePct <= 100, "must be 1–100")

	rng("saved_searches.max_per_owner", c.SavedSearches.MaxPerOwner >= 1 && c.SavedSearches.MaxPerOwner <= 1000, "must be 1–1000")
	between("access_log.retention", c.AccessLog.Retention, day, 3650*day, "1d–3650d")
	rng("access_log.max_bytes", c.AccessLog.MaxBytes >= 32<<20 && c.AccessLog.MaxBytes <= 64<<30, "must be 32MiB–64GiB")
	if u, err := url.Parse(c.Server.SourceURL); err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		bad("server.source_url", "not an address such as https://git.example.com/aztarn")
	}
}

// ParseProxy reads an address or a block of api.trusted_proxies.
func ParseProxy(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	return p.Masked(), err
}

// localListener tells whether only this host reaches a listener.
func localListener(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}

// checkAPIKey refuses a private key that every account of the host can read.
func checkAPIKey(c *Config, env Env) Errors {
	f := c.API.TLS.KeyFile
	if f == "" || env.FileMode == nil || !c.API.Enabled {
		return nil
	}
	m, err := env.FileMode(f)
	switch {
	case err != nil:
		return Errors{{Key: "api.tls.key_file", Code: codeInvalid, Msg: err.Error()}}
	case m.Perm()&0o007 != 0:
		return Errors{{Key: "api.tls.key_file", Code: codeInvalid, Msg: fmt.Sprintf("file %s has mode %04o; other accounts must not read it", f, m.Perm())}}
	}
	return nil
}
