// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"net/netip"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/conf"
)

const (
	codeInvalid = "AZ-1140"
	codeRange   = "AZ-1141"
)

// CodeRange is the error code of a value out of range.
const CodeRange = codeRange

var sourceName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9-]{1,64}$`) })

// isAbs accepts a Linux absolute path, or one of the OS running the check.
func isAbs(p string) bool { return path.IsAbs(p) || filepath.IsAbs(p) }

// ValidSourceName tells whether a HEP source can have a name.
func ValidSourceName(s string) bool { return sourceName().MatchString(s) }

func keyPath(i int) string { return fmt.Sprintf("hep.sources[%d]", i) }

// Validate applies the rules of contracts/configuration.md and
// contracts/hep-input.md. cpus is the number of CPUs assembly.shards may
// use (0 means runtime.NumCPU).
func Validate(c *Config, cpus int) Errors {
	if cpus <= 0 {
		cpus = runtime.NumCPU()
	}
	var errs Errors
	bad := func(key, format string, a ...any) {
		errs = append(errs, Error{Key: key, Code: codeInvalid, Msg: fmt.Sprintf(format, a...)})
	}
	rng := func(key string, ok bool, format string, a ...any) {
		if !ok {
			errs = append(errs, Error{Key: key, Code: codeRange, Msg: fmt.Sprintf(format, a...)})
		}
	}
	between := func(key string, d Duration, lo, hi time.Duration, text string) {
		rng(key, d.D() >= lo && d.D() <= hi, "must be %s", text)
	}

	if err := conf.HostPort(c.Agents.Listen, true); err != nil {
		bad("agents.listen", "%v", err)
	}
	if len(c.Agents.ServerNames) == 0 {
		bad("agents.server_names", "at least one server name is required (the host name could not be read)")
	}
	for i, n := range c.Agents.ServerNames {
		if n == "" {
			bad(fmt.Sprintf("agents.server_names[%d]", i), "empty server name")
		}
	}
	between("agents.cert_validity", c.Agents.CertValidity, 7*24*time.Hour, 365*24*time.Hour, "7d–365d")
	between("agents.token_ttl", c.Agents.TokenTTL, time.Minute, 30*24*time.Hour, "1m–30d")
	rng("agents.max_connections", c.Agents.MaxConnections >= 1 && c.Agents.MaxConnections <= 100_000, "must be 1–100000")

	if !isAbs(c.State.Dir) {
		bad("state.dir", "%q is not an absolute path", c.State.Dir)
	}

	rng("assembly.shards", c.Assembly.Shards >= 1 && c.Assembly.Shards <= cpus, "must be 1–%d (the number of CPUs)", cpus)
	rng("assembly.inbox", c.Assembly.Inbox >= 64 && c.Assembly.Inbox <= 1<<20, "must be 64–1048576")
	between("assembly.dedup_window", c.Assembly.DedupWindow, 100*time.Millisecond, 10*time.Second, "100ms–10s")
	between("assembly.late_window", c.Assembly.LateWindow, 0, time.Hour, "0–1h")

	t := c.Timeouts
	for _, d := range []struct {
		key string
		v   Duration
	}{{"timeouts.close_grace", t.CloseGrace}, {"timeouts.no_media", t.NoMedia}, {"timeouts.session_timer_extra", t.SessionTimerExtra}, {"timeouts.max_duration", t.MaxDuration}, {"timeouts.unanswered", t.Unanswered}} {
		between(d.key, d.v, time.Second, 7*24*time.Hour, "1s–7d")
	}

	l := c.Limits
	rng("limits.active_calls", l.ActiveCalls >= 1 && l.ActiveCalls <= 1_000_000, "must be 1–1000000")
	rng("limits.hops_per_call", l.HopsPerCall >= 10 && l.HopsPerCall <= 100_000, "must be 10–100000")
	rng("limits.raw_bytes_per_call", l.RawBytesPerCall >= 16<<10 && l.RawBytesPerCall <= 64<<20, "must be 16KiB–64MiB")
	rng("limits.flows_per_call", l.FlowsPerCall >= 1 && l.FlowsPerCall <= 1024, "must be 1–1024")
	rng("limits.rtcp_per_call", l.RTCPPerCall >= 0 && l.RTCPPerCall <= 100_000, "must be 0–100000")
	rng("limits.dialogs_per_call", l.DialogsPerCall >= 1 && l.DialogsPerCall <= 256, "must be 1–256")
	rng("limits.late_index", l.LateIndex >= 0 && l.LateIndex <= 10_000_000, "must be 0–10000000")
	rng("limits.aggregate_keys", l.AggregateKeys >= 100 && l.AggregateKeys <= 10_000_000, "must be 100–10000000")
	rng("limits.quality_keys", l.QualityKeys >= 100 && l.QualityKeys <= 1_000_000, "must be 100–1000000")

	between("clock.offset_threshold", c.Clock.OffsetThreshold, time.Millisecond, time.Hour, "1ms–1h")
	between("clock.step_threshold", c.Clock.StepThreshold, time.Millisecond, time.Hour, "1ms–1h")
	rng("clock.min_confidence", c.Clock.MinConfidence >= 0 && c.Clock.MinConfidence <= 1, "must be 0–1")

	validateHEP(c, bad, rng)
	validateStorage(c, bad, rng)
	validateAPI(c, cpus, bad, rng, between)
	validateUI(c, rng, between)
	validateAnalysis(c, rng, between)
	validateCorrelation(c, bad, rng, between)
	validateAccounts(c, bad, rng, between)
	validateAlerts(c, bad, rng, between)

	rng("writeq.max_bytes", c.WriteQ.MaxBytes >= 1<<20 && c.WriteQ.MaxBytes <= 64<<30, "must be 1MiB–64GiB")
	rng("writeq.batch", c.WriteQ.Batch >= 1 && c.WriteQ.Batch <= 10_000, "must be 1–10000")
	rng("live.max_subscribers", c.Live.MaxSubscribers >= 0 && c.Live.MaxSubscribers <= 100_000, "must be 0–100000")
	rng("live.ring", c.Live.Ring >= 16 && c.Live.Ring <= 1<<20, "must be 16–1048576")

	if err := conf.HostPort(c.Observe.Listen, true); err != nil {
		bad("observe.listen", "%v", err)
	}
	rng("observe.ready_queue_pct", c.Observe.ReadyQueuePct >= 1 && c.Observe.ReadyQueuePct <= 100, "must be 1–100")
	if !isAbs(c.Admin.Socket) {
		bad("admin.socket", "%q is not an absolute path", c.Admin.Socket)
	}
	if c.Admin.Group == "" {
		bad("admin.group", "a group is required")
	}
	between("shutdown.timeout", c.Shutdown.Timeout, time.Second, 10*time.Minute, "1s–10m")
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		bad("log.level", "%q is not debug, info, warn or error", c.Log.Level)
	}
	return errs
}

func validateHEP(c *Config, bad func(string, string, ...any), rng func(string, bool, string, ...any)) {
	h := c.HEP
	for _, l := range []struct{ key, addr string }{{"hep.listen.udp", h.Listen.UDP}, {"hep.listen.tcp", h.Listen.TCP}, {"hep.listen.tls", h.Listen.TLS}} {
		if l.addr == "" {
			continue
		}
		if err := conf.HostPort(l.addr, true); err != nil {
			bad(l.key, "%v", err)
		}
		if len(h.Sources) == 0 {
			bad(l.key, "a HEP listener needs at least one entry in hep.sources")
		}
	}
	if (h.TLS.CertFile == "") != (h.TLS.KeyFile == "") {
		bad("hep.tls", "set both cert_file and key_file, or neither")
	}
	rng("hep.queue", h.Queue >= 64 && h.Queue <= 1<<22, "must be 64–4194304")

	names := map[string]bool{}
	type owned struct {
		p    netip.Prefix
		name string
	}
	var prefixes []owned
	for i, s := range h.Sources {
		key := keyPath(i)
		switch {
		case !sourceName().MatchString(s.Name):
			bad(key+".name", "%q is not a name of 1–64 characters a-z, 0-9 and -", s.Name)
		case names[s.Name]:
			bad(key+".name", "name %q is used twice", s.Name)
		}
		names[s.Name] = true
		if len(s.Addresses) == 0 {
			bad(key+".addresses", "at least one CIDR is required")
		}
		for j, a := range s.Addresses {
			p, err := netip.ParsePrefix(a)
			if err != nil {
				bad(fmt.Sprintf("%s.addresses[%d]", key, j), "%q is not a CIDR prefix such as 192.0.2.10/32", a)
				continue
			}
			p = p.Masked()
			for _, o := range prefixes {
				if o.p.Overlaps(p) {
					bad(fmt.Sprintf("%s.addresses[%d]", key, j), "%s overlaps %s of source %q", p, o.p, o.name)
				}
			}
			prefixes = append(prefixes, owned{p, s.Name})
		}
		n := 0
		for _, set := range []bool{s.KeyEnv != "", s.KeyFile != "", s.NoKey} {
			if set {
				n++
			}
		}
		if n != 1 {
			bad(key, "set exactly one of key_env, key_file or no_key")
		}
	}
}
