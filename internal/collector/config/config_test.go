// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testEnv(vars map[string]string, files map[string]string) Env {
	return Env{
		Getenv: func(k string) string { return vars[k] },
		ReadFile: func(p string) ([]byte, error) {
			if v, ok := files[p]; ok {
				return []byte(v), nil
			}
			return nil, fs.ErrNotExist
		},
		Hostname: func() (string, error) { return "collector-1.example.net", nil },
	}
}

func mustParse(t *testing.T, y string, env Env) *Config {
	t.Helper()
	c, err := Parse([]byte(y), env)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return c
}

func keys(errs Errors) string {
	var b strings.Builder
	for _, e := range errs {
		b.WriteString(e.Code + " " + e.Key + "\n")
	}
	return b.String()
}

// Requirements: 002/FR-031
func TestDefaults(t *testing.T) {
	c := mustParse(t, "", testEnv(nil, nil))
	checks := []struct {
		name string
		ok   bool
	}{
		{"agents.listen", c.Agents.Listen == ":9060"},
		{"agents.server_names", len(c.Agents.ServerNames) == 1 && c.Agents.ServerNames[0] == "collector-1.example.net"},
		{"agents.cert_validity", c.Agents.CertValidity.D() == 90*24*time.Hour},
		{"agents.token_ttl", c.Agents.TokenTTL.D() == 24*time.Hour},
		{"agents.max_connections", c.Agents.MaxConnections == 2000},
		{"state.dir", c.State.Dir == "/var/lib/aztarn/collector"},
		{"assembly.shards", c.Assembly.Shards == 4},
		{"assembly.inbox", c.Assembly.Inbox == 16384},
		{"assembly.dedup_window", c.Assembly.DedupWindow.D() == 2*time.Second},
		{"assembly.late_window", c.Assembly.LateWindow.D() == 5*time.Minute},
		{"timeouts.close_grace", c.Timeouts.CloseGrace.D() == 32*time.Second},
		{"timeouts.no_media", c.Timeouts.NoMedia.D() == 5*time.Minute},
		{"timeouts.session_timer_extra", c.Timeouts.SessionTimerExtra.D() == 32*time.Second},
		{"timeouts.max_duration", c.Timeouts.MaxDuration.D() == 24*time.Hour},
		{"timeouts.unanswered", c.Timeouts.Unanswered.D() == 3*time.Minute},
		{"limits.active_calls", c.Limits.ActiveCalls == 20000},
		{"limits.hops_per_call", c.Limits.HopsPerCall == 1000},
		{"limits.raw_bytes_per_call", c.Limits.RawBytesPerCall == 1<<20},
		{"limits.flows_per_call", c.Limits.FlowsPerCall == 32},
		{"limits.rtcp_per_call", c.Limits.RTCPPerCall == 2000},
		{"limits.dialogs_per_call", c.Limits.DialogsPerCall == 16},
		{"limits.late_index", c.Limits.LateIndex == 200000},
		{"limits.aggregate_keys", c.Limits.AggregateKeys == 100000},
		{"clock.offset_threshold", c.Clock.OffsetThreshold.D() == 50*time.Millisecond},
		{"clock.step_threshold", c.Clock.StepThreshold.D() == 50*time.Millisecond},
		{"clock.min_confidence", c.Clock.MinConfidence == 0.3},
		{"hep.listen", c.HEP.Listen.UDP == "" && c.HEP.Listen.TCP == "" && c.HEP.Listen.TLS == ""},
		{"hep.queue", c.HEP.Queue == 65536},
		{"non_invite.store_full", !c.NonInvite.StoreFull},
		{"writeq.max_bytes", c.WriteQ.MaxBytes == 256<<20},
		{"writeq.batch", c.WriteQ.Batch == 500},
		{"live.max_subscribers", c.Live.MaxSubscribers == 256},
		{"live.ring", c.Live.Ring == 8192},
		{"observe.listen", c.Observe.Listen == "127.0.0.1:9062"},
		{"observe.ready_queue_pct", c.Observe.ReadyQueuePct == 80},
		{"admin.socket", c.Admin.Socket == "/run/aztarn/collector.sock"},
		{"admin.group", c.Admin.Group == "aztarn"},
		{"shutdown.timeout", c.Shutdown.Timeout.D() == 30*time.Second},
		{"log.level", c.Log.Level == "info"},
	}
	for _, ch := range checks {
		if !ch.ok {
			t.Errorf("default of %s is wrong", ch.name)
		}
	}
	c.Storage.Backend = BackendMemory // the default needs credentials (003)
	if errs := Check(c, testEnv(nil, nil), 4); len(errs) > 0 {
		t.Errorf("defaults do not validate:\n%s", keys(errs))
	}
}

// The default shard count validates on hosts with fewer than four CPUs; a
// configured count above the CPUs does not.
//
// Requirements: 002/FR-031
func TestDefaultShardsFitCPUs(t *testing.T) {
	env := testEnv(nil, nil)
	for cpus, want := range map[int]int{1: 1, 2: 2, 4: 4, 16: 4} {
		env.CPUs = cpus
		c, err := Parse([]byte("storage: {backend: memory}\n"), env)
		if err != nil || c.Assembly.Shards != want {
			t.Fatalf("%d CPUs: %d shards, %v", cpus, c.Assembly.Shards, err)
		}
		if errs := Check(c, env, cpus); len(errs) > 0 {
			t.Errorf("%d CPUs: %v", cpus, errs)
		}
	}
	env.CPUs = 2
	c, _ := Parse([]byte("storage: {backend: memory}\nassembly: {shards: 4}\n"), env)
	if errs := Validate(c, 2); len(errs) != 1 || errs[0].Key != "assembly.shards" {
		t.Errorf("4 configured shards on 2 CPUs: %v", errs)
	}
}

// Requirements: 002/FR-031, 003/FR-031, 004/FR-032, 005/FR-031, 006/FR-004, 007/FR-023, 008/FR-018
func TestReloadClasses(t *testing.T) {
	restart := map[string]bool{
		"agents.listen": true, "agents.server_names": true, "state.dir": true, "assembly.shards": true,
		"assembly.inbox": true, "hep.listen.udp": true, "hep.listen.tcp": true, "hep.listen.tls": true,
		"hep.tls.cert_file": true, "hep.tls.key_file": true, "hep.queue": true, "observe.listen": true,
		"admin.socket": true, "admin.group": true,

		"storage.backend": true, "storage.postgres.writer.dsn_env": true, "storage.postgres.writer.dsn_file": true,
		"storage.postgres.reader.dsn_env": true, "storage.postgres.reader.dsn_file": true,
		"storage.postgres.maintenance.dsn_env": true, "storage.postgres.maintenance.dsn_file": true,
		"storage.postgres.roles.writer": true, "storage.postgres.roles.reader": true,
		"storage.postgres.reader_connections": true, "storage.postgres.allow_insecure_tls": true,
		"storage.sqlite.dir": true, "storage.disk.path": true,

		"api.enabled": true, "ui.enabled": true, "api.listen": true, "server.source_url": true, "correlation.queue": true,
		"sso.public_url": true, "sso.oidc": true, "sso.ldap": true,
	}
	fields := Schema.Fields(Defaults())
	if len(fields) != 44+49+33+3+4+6+11+12 {
		t.Errorf("%d keys, want 44 of 002, 49 of 003, 33 of 004, 3 of 005, 4 of 006, 6 of 007, 11 of 008 and 12 of 009 contracts/configuration.md", len(fields))
	}
	for _, f := range fields {
		want := "sighup"
		if restart[f.Key] {
			want = "restart"
		}
		if f.Reload != want {
			t.Errorf("%s reload %q, want %q", f.Key, f.Reload, want)
		}
		if f.Tag.Get("doc") != "cfg.collector."+f.Key {
			t.Errorf("%s has doc tag %q", f.Key, f.Tag.Get("doc"))
		}
	}
}

// Requirements: 002/FR-031
func TestEnvOverridesAndUnknownKeys(t *testing.T) {
	env := testEnv(map[string]string{"AZTARN_COLLECTOR_LIMITS_ACTIVE_CALLS": "500", "AZTARN_COLLECTOR_AGENTS_SERVER_NAMES": "a.example.net,b.example.net"}, nil)
	c := mustParse(t, "limits:\n  active_calls: 100\n", env)
	if c.Limits.ActiveCalls != 500 || len(c.Agents.ServerNames) != 2 {
		t.Errorf("override not applied: %d %v", c.Limits.ActiveCalls, c.Agents.ServerNames)
	}
	_, err := Parse([]byte("limits:\n  active_call: 1\n"), env)
	var errs Errors
	if !errors.As(err, &errs) || errs[0].Code != "AZ-1140" || !strings.Contains(errs[0].Msg, "active_call") {
		t.Errorf("unknown key: %v", err)
	}
	_, err = Parse(nil, testEnv(map[string]string{"AZTARN_COLLECTOR_ASSEMBLY_DEDUP_WINDOW": "soon"}, nil))
	if !errors.As(err, &errs) || errs[0].Key != "assembly.dedup_window" {
		t.Errorf("bad env value: %v", err)
	}
}

// Requirements: 002/FR-031
func TestRangesAndCrossChecks(t *testing.T) {
	c := mustParse(t, `
agents: {cert_validity: 1d, token_ttl: 31d}
assembly: {shards: 9, dedup_window: 50ms, late_window: 2h}
clock: {min_confidence: 1.5}
observe: {ready_queue_pct: 0}
hep:
  listen: {udp: "192.0.2.5:9064", tls: "192.0.2.5:9065"}
  tls: {cert_file: /etc/aztarn/hep.crt}
`, testEnv(nil, nil))
	got := keys(Validate(c, 8))
	for _, want := range []string{
		"AZ-1141 agents.cert_validity", "AZ-1141 agents.token_ttl", "AZ-1141 assembly.shards",
		"AZ-1141 assembly.dedup_window", "AZ-1141 assembly.late_window", "AZ-1141 clock.min_confidence",
		"AZ-1141 observe.ready_queue_pct", "AZ-1140 hep.listen.udp", "AZ-1140 hep.listen.tls", "AZ-1140 hep.tls",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

// Requirements: 002/FR-031, 002/FR-009
func TestHEPSources(t *testing.T) {
	y := `
hep:
  listen: {udp: "192.0.2.5:9064"}
  sources:
    - {name: edge-proxy, addresses: [192.0.2.0/24], key_env: AZTARN_HEP_KEY_EDGE}
    - {name: pbx, addresses: [192.0.2.128/25], key_file: /etc/aztarn/pbx.key}
    - {name: old-pbx, addresses: [198.51.100.0/28]}
    - {name: both, addresses: [203.0.113.0/28], key_env: X, no_key: true}
    - {name: edge-proxy, addresses: [bogus]}
`
	c := mustParse(t, y, testEnv(nil, nil))
	got := keys(Validate(c, 4))
	for _, want := range []string{
		"AZ-1140 hep.sources[1].addresses[0]", // overlaps edge-proxy
		"AZ-1140 hep.sources[2]",              // neither key nor no_key
		"AZ-1140 hep.sources[3]",              // both
		"AZ-1140 hep.sources[4].name",         // used twice
		"AZ-1140 hep.sources[4].addresses[0]", // not a CIDR
		"AZ-1140 hep.sources[4]",              // neither
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "hep.sources[0]") {
		t.Errorf("valid source reported:\n%s", got)
	}

	// Key resolution: a missing variable or file is an error with its key.
	env := testEnv(map[string]string{"AZTARN_HEP_KEY_EDGE": " s3cret\n"}, map[string]string{"/etc/aztarn/pbx.key": "k1\n"})
	ok := mustParse(t, `
storage: {backend: memory}
hep:
  sources:
    - {name: edge-proxy, addresses: [192.0.2.0/25], key_env: AZTARN_HEP_KEY_EDGE}
    - {name: pbx, addresses: [192.0.2.128/25], key_file: /etc/aztarn/pbx.key}
    - {name: old-pbx, addresses: [198.51.100.0/28], no_key: true}
`, env)
	if errs := Check(ok, env, 4); len(errs) > 0 {
		t.Fatalf("check: %s", keys(errs))
	}
	if string(ok.HEP.Sources[0].Key) != "s3cret" || string(ok.HEP.Sources[1].Key) != "k1" || ok.HEP.Sources[2].Key != nil {
		t.Errorf("keys not resolved")
	}
	// A rotated key file applies on the next resolution (SIGHUP).
	env.ReadFile = func(string) ([]byte, error) { return []byte("k2"), nil }
	if errs := ResolveKeys(ok, env); len(errs) > 0 || string(ok.HEP.Sources[1].Key) != "k2" {
		t.Errorf("rotation: %v %q", errs, ok.HEP.Sources[1].Key)
	}
	if r := Redacted(ok); r.HEP.Sources[0].Key != nil || ok.HEP.Sources[0].Key == nil {
		t.Error("Redacted must drop keys without touching the original")
	}
	errs := ResolveKeys(ok, testEnv(nil, nil))
	if got := keys(errs); !strings.Contains(got, "hep.sources[0].key_env") || !strings.Contains(got, "hep.sources[1].key_file") {
		t.Errorf("missing key errors:\n%s", got)
	}
}

// Requirements: 002/FR-031
func TestKeepRestartKeys(t *testing.T) {
	old := mustParse(t, "", testEnv(nil, nil))
	cur := mustParse(t, "agents: {listen: ':9070'}\nlimits: {active_calls: 10}\n", testEnv(nil, nil))
	if got := KeepRestartKeys(old, cur); len(got) != 1 || got[0] != "agents.listen" {
		t.Fatalf("reverted %v", got)
	}
	if cur.Agents.Listen != ":9060" || cur.Limits.ActiveCalls != 10 {
		t.Errorf("after revert: %s %d", cur.Agents.Listen, cur.Limits.ActiveCalls)
	}
}

// Requirements: 002/FR-031
func TestTestdataFiles(t *testing.T) {
	root := filepath.Join("..", "..", "..", "testdata", "collector")
	b, err := os.ReadFile(filepath.Join(root, "valid.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	c := mustParse(t, string(b), testEnv(nil, nil))
	if errs := Check(c, testEnv(nil, nil), runtime.NumCPU()); len(errs) > 0 {
		t.Errorf("valid.yaml:\n%s", keys(errs))
	}
	b, err = os.ReadFile(filepath.Join(root, "invalid.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	c = mustParse(t, string(b), testEnv(nil, nil))
	if errs := Check(c, testEnv(nil, nil), runtime.NumCPU()); len(errs) != 22 {
		t.Errorf("invalid.yaml: %d errors, want 22:\n%s", len(errs), keys(errs))
	}
}
