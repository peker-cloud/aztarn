// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"io/fs"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/build"
)

// Requirements: 004/FR-027, 004/FR-032
func TestAPIDefaults(t *testing.T) {
	c := mustParse(t, "", testEnv(nil, nil))
	a, s, d := c.API, c.Search, c.DeepSearch
	for name, ok := range map[string]bool{
		"api":            a.Enabled && a.Listen == "127.0.0.1:9063" && a.TLS.CertFile == "" && a.TLS.KeyFile == "" && len(a.TrustedProxies) == 0,
		"api limits":     a.MaxConnections == 512 && a.MaxStreams == 128 && a.MaxStreamsPerIdentity == 4 && a.StreamMax.D() == time.Hour && a.MaxTokens == 200,
		"api.rate":       a.Rate.PerIdentity == 20 && a.Rate.PerAddress == 100 && a.Rate.FailuresPerMinute == 10,
		"search":         s.DefaultRange.D() == time.Hour && s.MaxRange.D() == 7*day && s.Timeout.D() == 10*time.Second && s.MaxConcurrent == 3 && s.MaxPerIdentity == 2,
		"deep_search":    d.Enabled && d.CPUCores == 0.5 && d.ReadRate == 32<<20 && d.MaxRunning == 2 && d.MaxPerIdentity == 1 && d.MaxQueued == 20,
		"deep_search 2":  d.MaxRange.D() == 7*day && d.MaxDuration.D() == 30*time.Minute && d.MaxResults == 10000 && d.Expire.D() == day && d.PauseQueuePct == 10,
		"saved_searches": c.SavedSearches.MaxPerOwner == 100,
		"access_log":     c.AccessLog.Retention.D() == 90*day && c.AccessLog.MaxBytes == 256<<20,
		"server":         c.Server.SourceURL == build.Repository,
	} {
		if !ok {
			t.Errorf("the defaults of %s are not the documented ones", name)
		}
	}
}

// Requirements: 004/FR-027, 004/FR-032
func TestAPIValidation(t *testing.T) {
	const sq = "storage: {backend: sqlite}\n"
	const inv, rng = "AZ-1140 ", "AZ-1141 "
	env := testEnv(pgVars, nil)
	env.FileMode = func(p string) (fs.FileMode, error) {
		switch p {
		case "/tls/open.key":
			return 0o644, nil
		case "/tls/none.key":
			return 0, fs.ErrNotExist
		}
		return 0o640, nil
	}
	for _, c := range []struct{ name, yaml, want string }{
		{"local", sq + "api: {listen: 'localhost:9063'}\n", ""},
		{"local IPv6", sq + "api: {listen: '[::1]:9063'}\n", ""},
		{"certificate", sq + "api: {listen: ':9063', tls: {cert_file: /tls/a.crt, key_file: /tls/a.key}}\n", ""},
		{"proxy", sq + "api: {listen: '192.0.2.5:9063', trusted_proxies: [192.0.2.7, '2001:db8::/64']}\n", ""},
		{"not enabled", sq + "api: {enabled: false, listen: ':9063'}\n", ""},
		{"network without encryption", sq + "api: {listen: '192.0.2.5:9063'}\n", inv + "api.listen\n"},
		{"every address without encryption", sq + "api: {listen: ':9063'}\n", inv + "api.listen\n"},
		{"no port", sq + "api: {listen: '127.0.0.1'}\n", inv + "api.listen\n"},
		{"certificate without key", sq + "api: {tls: {cert_file: /tls/a.crt}}\n", inv + "api.tls\n"},
		{"key open to others", sq + "api: {tls: {cert_file: /tls/a.crt, key_file: /tls/open.key}}\n", inv + "api.tls.key_file\n"},
		{"key missing", sq + "api: {tls: {cert_file: /tls/a.crt, key_file: /tls/none.key}}\n", inv + "api.tls.key_file\n"},
		{"every address as a proxy", sq + "api: {trusted_proxies: [0.0.0.0/0, '::/0', proxy]}\n", inv + "api.trusted_proxies[0]\n" + inv + "api.trusted_proxies[1]\n" + inv + "api.trusted_proxies[2]\n"},
		{
			"api ranges", sq + "api: {max_connections: 0, max_streams: -1, max_streams_per_identity: 0, stream_max: 1s, max_tokens: 1001, rate: {per_identity: 0, per_address: 0, failures_per_minute: 0}}\n",
			rng + "api.max_connections\n" + rng + "api.max_streams\n" + rng + "api.max_streams_per_identity\n" + rng + "api.stream_max\n" + rng + "api.max_tokens\n" +
				rng + "api.rate.per_identity\n" + rng + "api.rate.per_address\n" + rng + "api.rate.failures_per_minute\n",
		},
		{"search ranges", sq + "search: {max_range: 401d, timeout: 26s, max_per_identity: 0}\n", rng + "search.max_range\n" + rng + "search.timeout\n" + rng + "search.max_per_identity\n"},
		{"default range above the maximum", sq + "search: {default_range: 8d}\n", rng + "search.default_range\n"},
		{"standalone searches", sq + "search: {max_concurrent: 4}\n", rng + "search.max_concurrent\n"},
		{"as many searches as connections", pgYAML + "search: {max_concurrent: 4}\n", rng + "search.max_concurrent\n"},
		{"one connection", "storage:\n  postgres:\n    writer: {dsn_env: W}\n    reader: {dsn_env: R}\n    reader_connections: 1\n  disk: {max_bytes: 100GiB}\n", rng + "storage.postgres.reader_connections\n"},
		{"one connection without the API", "api: {enabled: false}\nstorage:\n  postgres:\n    writer: {dsn_env: W}\n    reader: {dsn_env: R}\n    reader_connections: 1\n  disk: {max_bytes: 100GiB}\n", ""},
		{
			"deep search ranges", sq + "deep_search: {cpu_cores: 5, read_rate: 1KiB, max_running: 0, max_per_identity: 0, max_queued: 81, max_range: 1m, max_duration: 1s, max_results: 0, expire: 1m, pause_queue_pct: 0}\n",
			rng + "deep_search.cpu_cores\n" + rng + "deep_search.read_rate\n" + rng + "deep_search.max_running\n" + rng + "deep_search.max_per_identity\n" + rng + "deep_search.max_queued\n" +
				rng + "deep_search.max_range\n" + rng + "deep_search.max_duration\n" + rng + "deep_search.max_results\n" + rng + "deep_search.expire\n" + rng + "deep_search.pause_queue_pct\n",
		},
		{"records", sq + "saved_searches: {max_per_owner: 0}\naccess_log: {retention: 1h, max_bytes: 1MiB}\n", rng + "saved_searches.max_per_owner\n" + rng + "access_log.retention\n" + rng + "access_log.max_bytes\n"},
		{"source address", sq + "server: {source_url: 'ftp://example.com'}\n", inv + "server.source_url\n"},
	} {
		if got := storageErrs(t, c.yaml, env); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
}

// Requirements: 004/FR-032
func TestAPIReload(t *testing.T) {
	old := mustParse(t, "", testEnv(nil, nil))
	next := mustParse(t, "api: {listen: '[::1]:9999', max_streams: 5, trusted_proxies: [192.0.2.7]}\nsearch: {timeout: 5s}\nserver: {source_url: 'https://git.example.com/x'}\n", testEnv(nil, nil))
	got := KeepRestartKeys(old, next)
	if len(got) != 2 || got[0] != "api.listen" || got[1] != "server.source_url" {
		t.Errorf("kept %v", got)
	}
	if next.API.Listen != old.API.Listen || next.API.MaxStreams != 5 || next.Search.Timeout.D() != 5*time.Second || len(next.API.TrustedProxies) != 1 {
		t.Errorf("after the reload: %+v", next.API)
	}
}
