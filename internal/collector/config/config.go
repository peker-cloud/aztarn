// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"io/fs"
	"os"
	"runtime"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/peker-cloud/aztarn/internal/conf"
)

// DefaultPath is the configuration file of a packaged collector.
const DefaultPath = "/etc/aztarn/collector.yaml"

// StandalonePath is the configuration file of `aztarn standalone` (spec 003
// R-22). It has the same keys, with other defaults.
const StandalonePath = "/etc/aztarn/standalone.yaml"

// EnvPrefix starts the environment variable of every key.
const EnvPrefix = "AZTARN_COLLECTOR_"

// Shared types of internal/conf.
type (
	Duration = conf.Duration
	Bytes    = conf.Bytes
	Error    = conf.Error
	Errors   = conf.Errors
)

// Schema is the collector's configuration schema.
var Schema = conf.Schema{EnvPrefix: EnvPrefix, InvalidCode: codeInvalid}

// HEPSource is one allowed HEP sender (contracts/hep-input.md).
type HEPSource struct {
	Name      string   `yaml:"name"`
	Addresses []string `yaml:"addresses"` // CIDRs
	NodeIDs   []uint32 `yaml:"node_ids"`
	KeyEnv    string   `yaml:"key_env"`  // environment variable holding the key; read at start
	KeyFile   string   `yaml:"key_file"` // file holding the key (mode 0600); read at start and on SIGHUP
	NoKey     bool     `yaml:"no_key"`

	// Key is the resolved key, never written anywhere.
	Key []byte `yaml:"-" json:"-"`
}

// Config is collector.yaml (contracts/configuration.md).
type Config struct {
	Agents struct {
		Listen         string   `yaml:"listen" default:":9060" reload:"restart" doc:"cfg.collector.agents.listen"`
		ServerNames    []string `yaml:"server_names" reload:"restart" doc:"cfg.collector.agents.server_names"`
		CertValidity   Duration `yaml:"cert_validity" default:"90d" reload:"sighup" doc:"cfg.collector.agents.cert_validity"`
		TokenTTL       Duration `yaml:"token_ttl" default:"24h" reload:"sighup" doc:"cfg.collector.agents.token_ttl"`
		MaxConnections int      `yaml:"max_connections" default:"2000" reload:"sighup" doc:"cfg.collector.agents.max_connections"`
	} `yaml:"agents"`
	State struct {
		Dir string `yaml:"dir" default:"/var/lib/aztarn/collector" reload:"restart" doc:"cfg.collector.state.dir"`
	} `yaml:"state"`
	Assembly struct {
		Shards      int      `yaml:"shards" default:"4" reload:"restart" doc:"cfg.collector.assembly.shards"`
		Inbox       int      `yaml:"inbox" default:"16384" reload:"restart" doc:"cfg.collector.assembly.inbox"`
		DedupWindow Duration `yaml:"dedup_window" default:"2s" reload:"sighup" doc:"cfg.collector.assembly.dedup_window"`
		LateWindow  Duration `yaml:"late_window" default:"5m" reload:"sighup" doc:"cfg.collector.assembly.late_window"`
	} `yaml:"assembly"`
	Timeouts struct {
		CloseGrace        Duration `yaml:"close_grace" default:"32s" reload:"sighup" doc:"cfg.collector.timeouts.close_grace"`
		NoMedia           Duration `yaml:"no_media" default:"5m" reload:"sighup" doc:"cfg.collector.timeouts.no_media"`
		SessionTimerExtra Duration `yaml:"session_timer_extra" default:"32s" reload:"sighup" doc:"cfg.collector.timeouts.session_timer_extra"`
		MaxDuration       Duration `yaml:"max_duration" default:"24h" reload:"sighup" doc:"cfg.collector.timeouts.max_duration"`
		Unanswered        Duration `yaml:"unanswered" default:"3m" reload:"sighup" doc:"cfg.collector.timeouts.unanswered"`
	} `yaml:"timeouts"`
	Limits struct {
		ActiveCalls     int   `yaml:"active_calls" default:"20000" reload:"sighup" doc:"cfg.collector.limits.active_calls"`
		HopsPerCall     int   `yaml:"hops_per_call" default:"1000" reload:"sighup" doc:"cfg.collector.limits.hops_per_call"`
		RawBytesPerCall Bytes `yaml:"raw_bytes_per_call" default:"1MiB" reload:"sighup" doc:"cfg.collector.limits.raw_bytes_per_call"`
		FlowsPerCall    int   `yaml:"flows_per_call" default:"32" reload:"sighup" doc:"cfg.collector.limits.flows_per_call"`
		RTCPPerCall     int   `yaml:"rtcp_per_call" default:"2000" reload:"sighup" doc:"cfg.collector.limits.rtcp_per_call"`
		DialogsPerCall  int   `yaml:"dialogs_per_call" default:"16" reload:"sighup" doc:"cfg.collector.limits.dialogs_per_call"`
		LateIndex       int   `yaml:"late_index" default:"200000" reload:"sighup" doc:"cfg.collector.limits.late_index"`
		AggregateKeys   int   `yaml:"aggregate_keys" default:"100000" reload:"sighup" doc:"cfg.collector.limits.aggregate_keys"`
		QualityKeys     int   `yaml:"quality_keys" default:"5000" reload:"sighup" doc:"cfg.collector.limits.quality_keys"`
	} `yaml:"limits"`
	Clock struct {
		OffsetThreshold Duration `yaml:"offset_threshold" default:"50ms" reload:"sighup" doc:"cfg.collector.clock.offset_threshold"`
		StepThreshold   Duration `yaml:"step_threshold" default:"50ms" reload:"sighup" doc:"cfg.collector.clock.step_threshold"`
		MinConfidence   float64  `yaml:"min_confidence" default:"0.3" reload:"sighup" doc:"cfg.collector.clock.min_confidence"`
	} `yaml:"clock"`
	HEP struct {
		Listen struct {
			UDP string `yaml:"udp" reload:"restart" doc:"cfg.collector.hep.listen.udp"`
			TCP string `yaml:"tcp" reload:"restart" doc:"cfg.collector.hep.listen.tcp"`
			TLS string `yaml:"tls" reload:"restart" doc:"cfg.collector.hep.listen.tls"`
		} `yaml:"listen"`
		TLS struct {
			CertFile string `yaml:"cert_file" reload:"restart" doc:"cfg.collector.hep.tls.cert_file"`
			KeyFile  string `yaml:"key_file" reload:"restart" doc:"cfg.collector.hep.tls.key_file"`
		} `yaml:"tls"`
		Queue   int         `yaml:"queue" default:"65536" reload:"restart" doc:"cfg.collector.hep.queue"`
		Sources []HEPSource `yaml:"sources" reload:"sighup" doc:"cfg.collector.hep.sources"`
	} `yaml:"hep"`
	Storage   Storage `yaml:"storage"`
	NonInvite struct {
		StoreFull bool `yaml:"store_full" default:"false" reload:"sighup" doc:"cfg.collector.non_invite.store_full"`
	} `yaml:"non_invite"`
	WriteQ struct {
		MaxBytes Bytes `yaml:"max_bytes" default:"256MiB" reload:"sighup" doc:"cfg.collector.writeq.max_bytes"`
		Batch    int   `yaml:"batch" default:"500" reload:"sighup" doc:"cfg.collector.writeq.batch"`
	} `yaml:"writeq"`
	Live struct {
		MaxSubscribers int `yaml:"max_subscribers" default:"256" reload:"sighup" doc:"cfg.collector.live.max_subscribers"`
		Ring           int `yaml:"ring" default:"8192" reload:"sighup" doc:"cfg.collector.live.ring"`
	} `yaml:"live"`
	API           API        `yaml:"api"`
	Search        Search     `yaml:"search"`
	DeepSearch    DeepSearch `yaml:"deep_search"`
	SavedSearches struct {
		MaxPerOwner int `yaml:"max_per_owner" default:"100" reload:"sighup" doc:"cfg.collector.saved_searches.max_per_owner"`
	} `yaml:"saved_searches"`
	AccessLog struct {
		Retention Duration `yaml:"retention" default:"90d" reload:"sighup" doc:"cfg.collector.access_log.retention"`
		MaxBytes  Bytes    `yaml:"max_bytes" default:"256MiB" reload:"sighup" doc:"cfg.collector.access_log.max_bytes"`
	} `yaml:"access_log"`
	UI          UI          `yaml:"ui"`
	Analysis    Analysis    `yaml:"analysis"`
	Correlation Correlation `yaml:"correlation"`
	SignIn      SignIn      `yaml:"sign_in"`
	SSO         SSO         `yaml:"sso"`
	Audit       Audit       `yaml:"audit"`
	Alerts      Alerts      `yaml:"alerts"`
	Server      struct {
		SourceURL string `yaml:"source_url" default:"https://github.com/peker-cloud/aztarn" reload:"restart" doc:"cfg.collector.server.source_url"`
	} `yaml:"server"`
	Observe struct {
		Listen        string `yaml:"listen" default:"127.0.0.1:9062" reload:"restart" doc:"cfg.collector.observe.listen"`
		ReadyQueuePct int    `yaml:"ready_queue_pct" default:"80" reload:"sighup" doc:"cfg.collector.observe.ready_queue_pct"`
		Names         string `yaml:"names" default:"local" reload:"sighup" doc:"cfg.collector.observe.names"`
		TokenEnv      string `yaml:"token_env" reload:"sighup" doc:"cfg.collector.observe.token_env"`
		TokenFile     string `yaml:"token_file" reload:"sighup" doc:"cfg.collector.observe.token_file"`
		MaxSeries     int    `yaml:"max_series" default:"25000" reload:"sighup" doc:"cfg.collector.observe.max_series"`
	} `yaml:"observe"`
	Admin struct {
		Socket string `yaml:"socket" default:"/run/aztarn/collector.sock" reload:"restart" doc:"cfg.collector.admin.socket"`
		Group  string `yaml:"group" default:"aztarn" reload:"restart" doc:"cfg.collector.admin.group"`
	} `yaml:"admin"`
	Shutdown struct {
		Timeout Duration `yaml:"timeout" default:"30s" reload:"sighup" doc:"cfg.collector.shutdown.timeout"`
	} `yaml:"shutdown"`
	Log struct {
		Level string `yaml:"level" default:"info" reload:"sighup" doc:"cfg.collector.log.level"`
	} `yaml:"log"`

	// Standalone tells that the defaults are those of standalone mode. It is
	// not a key.
	Standalone bool `yaml:"-" json:"-"`
}

// Defaults returns a configuration with every default applied.
// agents.server_names stays empty here; Parse fills it with the host name.
func Defaults() *Config {
	c := &Config{}
	Schema.ApplyDefaults(c)
	return c
}

// StandaloneDefaults returns the defaults of `aztarn standalone`: local
// files, and shorter retentions for a small disk.
func StandaloneDefaults() *Config {
	c := Defaults()
	c.Standalone = true
	c.Storage.Backend = BackendSQLite
	r := &c.Storage.Retention
	r.Calls, r.Details, r.MinuteAggregates = Duration(7*day), Duration(7*day), Duration(90*day)
	return c
}

// Env is what Parse reads from the host: environment variables, files
// and the host name. Tests replace it.
type Env struct {
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
	Hostname func() (string, error)
	// FileMode returns the permissions of a credential file; nil skips the
	// check.
	FileMode func(string) (fs.FileMode, error)
	// CPUs is the number of CPUs; 0 is the host's.
	CPUs int
}

func (e Env) cpus() int {
	if e.CPUs > 0 {
		return e.CPUs
	}
	return runtime.NumCPU()
}

// HostEnv reads the running host.
func HostEnv() Env {
	e := Env{Getenv: os.Getenv, ReadFile: os.ReadFile, Hostname: os.Hostname}
	if runtime.GOOS != "windows" { // no permission bits there
		e.FileMode = func(p string) (fs.FileMode, error) {
			st, err := os.Stat(p)
			if err != nil {
				return 0, err
			}
			return st.Mode(), nil
		}
	}
	return e
}

// Parse decodes YAML over the defaults, applies environment overrides and
// fills the host-name default. Check validates it and resolves keys.
func Parse(data []byte, env Env) (*Config, error) { return parse(Defaults(), data, env) }

// ParseStandalone is Parse over the defaults of standalone mode.
func ParseStandalone(data []byte, env Env) (*Config, error) {
	return parse(StandaloneDefaults(), data, env)
}

func parse(c *Config, data []byte, env Env) (*Config, error) {
	// The default shard count fits hosts with fewer CPUs; a configured
	// value is checked as written.
	c.Assembly.Shards = min(c.Assembly.Shards, env.cpus())
	if err := Schema.Decode(data, c); err != nil {
		return nil, err
	}
	errs := Schema.ApplyEnv(c, env.Getenv)
	if len(c.Agents.ServerNames) == 0 && env.Hostname != nil {
		if h, err := env.Hostname(); err == nil && h != "" {
			c.Agents.ServerNames = []string{h}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return c, nil
}

// ResolveKeys reads each HEP source's key from key_env or key_file. It is
// called again on SIGHUP, so a rotated key_file applies without a restart;
// the environment of a running process does not change, so a new key_env
// value needs a restart.
func ResolveKeys(c *Config, env Env) Errors {
	var errs Errors
	for i := range c.HEP.Sources {
		s := &c.HEP.Sources[i]
		s.Key = nil
		key := keyPath(i)
		if s.NoKey || (s.KeyEnv != "" && s.KeyFile != "") {
			continue // nothing to read, or reported by Validate
		}
		switch {
		case s.KeyEnv != "" && env.Getenv != nil:
			if v := strings.TrimSpace(env.Getenv(s.KeyEnv)); v != "" {
				s.Key = []byte(v)
			} else {
				errs = append(errs, Error{Key: key + ".key_env", Code: codeInvalid, Msg: "environment variable " + s.KeyEnv + " is empty or not set"})
			}
		case s.KeyFile != "" && env.ReadFile != nil:
			b, err := env.ReadFile(s.KeyFile)
			if v := strings.TrimSpace(string(b)); err == nil && v != "" {
				s.Key = []byte(v)
			} else {
				msg := "file " + s.KeyFile + " is empty"
				if err != nil {
					msg = err.Error()
				}
				errs = append(errs, Error{Key: key + ".key_file", Code: codeInvalid, Msg: msg})
			}
		}
	}
	return errs
}

// Check validates c, resolves its HEP source keys and tries the storage
// credentials, returning every error found.
func Check(c *Config, env Env, cpus int) Errors {
	errs := Validate(c, cpus)
	errs = append(errs, ResolveKeys(c, env)...)
	errs = append(errs, checkAPIKey(c, env)...)
	errs = append(errs, checkPlatforms(c, env)...)
	errs = append(errs, checkProviders(c, env)...)
	errs = append(errs, checkDestinations(c, env)...)
	return append(errs, checkSecrets(c, env, false)...)
}

// Load reads and parses a configuration file from the host.
func Load(path string) (*Config, error) { return LoadMode(path, false) }

// LoadMode is Load, with the defaults of standalone mode when standalone is
// true.
func LoadMode(path string, standalone bool) (*Config, error) {
	b, err := Schema.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if standalone {
		return ParseStandalone(b, HostEnv())
	}
	return Parse(b, HostEnv())
}

// RestartChanges lists the restart keys whose value differs.
func RestartChanges(old, new *Config) []string { return Schema.RestartChanges(old, new) }

// KeepRestartKeys reverts every changed restart key of new to its running
// value in old and returns the reverted keys (logged with AZ-1142).
func KeepRestartKeys(old, new *Config) []string { return Schema.KeepRestartKeys(old, new) }

// RedactedValue stands for a secret in the diag bundle.
const RedactedValue = "<redacted>"

// RedactedMap returns the configuration keyed as in the file, for the
// diag bundle: a resolved key shows as RedactedValue, never its content.
func RedactedMap(c *Config) map[string]any {
	b, err := yaml.Marshal(Redacted(c))
	if err != nil {
		return nil
	}
	var m map[string]any
	if yaml.Unmarshal(b, &m) != nil {
		return nil
	}
	hep, _ := m["hep"].(map[string]any)
	list, _ := hep["sources"].([]any)
	for i, s := range list {
		if src, ok := s.(map[string]any); ok && len(c.HEP.Sources[i].Key) > 0 {
			src["key"] = RedactedValue
		}
	}
	return m
}

// Redacted returns a copy without key material.
func Redacted(c *Config) *Config {
	r := *c
	r.HEP.Sources = make([]HEPSource, len(c.HEP.Sources))
	for i, s := range c.HEP.Sources {
		s.Key = nil
		r.HEP.Sources[i] = s
	}
	return &r
}
