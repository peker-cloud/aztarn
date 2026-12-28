// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/conf"
)

// MaxPlatforms is the number of platforms that the collector connects to.
const MaxPlatforms = 16

// Correlation is the correlation section (spec 007
// contracts/configuration.md). Methods, headers and thresholds are in the
// definitions (decision D23).
type Correlation struct {
	Enabled     bool       `yaml:"enabled" default:"true" reload:"sighup" doc:"cfg.collector.correlation.enabled"`
	Window      Duration   `yaml:"window" default:"5m" reload:"sighup" doc:"cfg.collector.correlation.window"`
	MaxBytes    Bytes      `yaml:"max_bytes" default:"64MiB" reload:"sighup" doc:"cfg.collector.correlation.max_bytes"`
	Queue       int        `yaml:"queue" default:"65536" reload:"restart" doc:"cfg.collector.correlation.queue"`
	PairsMaxAge Duration   `yaml:"pairs_max_age" default:"24h" reload:"sighup" doc:"cfg.collector.correlation.pairs_max_age"`
	Platforms   []Platform `yaml:"platforms" reload:"sighup" doc:"cfg.collector.correlation.platforms"`
}

// Platform is a PBX that the collector reads events from, with an account
// that can only read.
type Platform struct {
	Name       string `yaml:"name"`
	Address    string `yaml:"address"` // host:port
	CAFile     string `yaml:"ca_file"` // authority of its certificate; empty: those of the system
	Insecure   bool   `yaml:"insecure"`
	User       string `yaml:"user"`
	SecretEnv  string `yaml:"secret_env"`
	SecretFile string `yaml:"secret_file"`
}

func platformPath(i int) string { return fmt.Sprintf("correlation.platforms[%d]", i) }

func validateCorrelation(c *Config, bad func(string, string, ...any), rng func(string, bool, string, ...any), between func(string, Duration, time.Duration, time.Duration, string)) {
	r := &c.Correlation
	between("correlation.window", r.Window, 10*time.Second, time.Hour, "10s–1h")
	rng("correlation.max_bytes", r.MaxBytes >= 4<<20 && r.MaxBytes <= 4<<30, "must be 4MiB–4GiB")
	rng("correlation.queue", r.Queue >= 1024 && r.Queue <= 1<<20, "must be 1024–1048576")
	between("correlation.pairs_max_age", r.PairsMaxAge, 5*time.Minute, 30*day, "5m–30d")
	rng("correlation.platforms", len(r.Platforms) <= MaxPlatforms, "must have at most %d entries", MaxPlatforms)
	names := map[string]bool{}
	for i, p := range r.Platforms {
		key := platformPath(i)
		switch {
		case !sourceName().MatchString(p.Name):
			bad(key+".name", "%q is not a name of 1–64 characters a-z, 0-9 and -", p.Name)
		case names[p.Name]:
			bad(key+".name", "name %q is used twice", p.Name)
		}
		names[p.Name] = true
		if err := conf.HostPort(p.Address, false); err != nil {
			bad(key+".address", "%v", err)
		}
		if p.User == "" || strings.ContainsAny(p.User, "\r\n") {
			bad(key+".user", "a user is required")
		}
		if p.CAFile != "" && p.Insecure {
			bad(key+".ca_file", "not used with insecure: true")
		}
		if (p.SecretEnv == "") == (p.SecretFile == "") {
			bad(key, "set exactly one of secret_env and secret_file")
		}
	}
}

// checkPlatforms reads the secret of each platform and says which cannot be
// read. Nothing keeps it: the connection reads it again.
func checkPlatforms(c *Config, env Env) Errors {
	var errs Errors
	for i, p := range c.Correlation.Platforms {
		if (p.SecretEnv == "") == (p.SecretFile == "") {
			continue // reported by Validate
		}
		if _, err := p.Secret(env); err != nil {
			k := ".secret_env"
			if p.SecretFile != "" {
				k = ".secret_file"
			}
			errs = append(errs, Error{Key: platformPath(i) + k, Code: codeInvalid, Msg: err.Error()})
		}
	}
	return errs
}

// Secret reads the secret of the platform.
func (p Platform) Secret(env Env) (string, error) {
	s, err := ReadSecret(env, p.SecretEnv, p.SecretFile)
	if err == nil && strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("the secret has more than one line")
	}
	return s, err
}

// UnencryptedPlatforms names the platforms that are read without TLS over a
// network.
func UnencryptedPlatforms(c *Config) []string {
	var out []string
	for _, p := range c.Correlation.Platforms {
		host, _, _ := strings.Cut(p.Address, ":")
		if a, err := netip.ParseAddrPort(p.Address); err == nil {
			host = a.Addr().String()
			if a.Addr().IsLoopback() {
				continue
			}
		}
		if p.Insecure && host != "localhost" {
			out = append(out, p.Name)
		}
	}
	return out
}
