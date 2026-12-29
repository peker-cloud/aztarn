// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Bounds of the destinations (spec 009 data-model.md).
const (
	MaxAlertDestinations = 16
	MaxAlertmanagers     = 8 // addresses of one cluster
	MaxReservedTenants   = 100
	MinSecret            = 32 // characters of the secret of a webhook, and of the token of the metrics
	maxLabels            = 20
)

// Alerts is the alerts section (spec 009 contracts/configuration.md). The
// rules are in the definitions (decision D26).
type Alerts struct {
	Interval        Duration           `yaml:"interval" default:"15s" reload:"sighup" doc:"cfg.collector.alerts.interval"`
	MaxBytes        Bytes              `yaml:"max_bytes" default:"64MiB" reload:"sighup" doc:"cfg.collector.alerts.max_bytes"`
	MaxPerRule      int                `yaml:"max_per_rule" default:"100" reload:"sighup" doc:"cfg.collector.alerts.max_per_rule"`
	HistoryMaxBytes Bytes              `yaml:"history_max_bytes" default:"256MiB" reload:"sighup" doc:"cfg.collector.alerts.history_max_bytes"`
	Language        string             `yaml:"language" default:"en" reload:"sighup" doc:"cfg.collector.alerts.language"`
	PublicURL       string             `yaml:"public_url" reload:"sighup" doc:"cfg.collector.alerts.public_url"`
	Destinations    []AlertDestination `yaml:"destinations" reload:"sighup" doc:"cfg.collector.alerts.destinations"`
}

// Kinds of destination.
const (
	KindAlertmanager = "alertmanager"
	KindZabbix       = "zabbix"
	KindWebhook      = "webhook"
)

// AlertDestination is where alerts are sent (data-model.md Destination).
type AlertDestination struct {
	Name          string   `yaml:"name"`
	Kind          string   `yaml:"kind"`
	Tenants       []string `yaml:"tenants"`        // reserved for them; empty: for all
	RunningSignal bool     `yaml:"running_signal"` // "Aztarn is running", each minute
	CAFile        string   `yaml:"ca_file"`        // authority of its certificate; empty: those of the system

	// Alertmanager.
	URLs         []string          `yaml:"urls"`
	Labels       map[string]string `yaml:"labels"`
	User         string            `yaml:"user"`
	PasswordEnv  string            `yaml:"password_env"`
	PasswordFile string            `yaml:"password_file"`
	TokenEnv     string            `yaml:"token_env"`
	TokenFile    string            `yaml:"token_file"`

	// Zabbix.
	Address string    `yaml:"address"` // host:port
	Host    string    `yaml:"host"`    // its name in Zabbix
	TLS     *AlertTLS `yaml:"tls"`

	// Webhook.
	URL                string `yaml:"url"`
	SecretEnv          string `yaml:"secret_env"`
	SecretFile         string `yaml:"secret_file"`
	PreviousSecretEnv  string `yaml:"previous_secret_env"`
	PreviousSecretFile string `yaml:"previous_secret_file"`
	AllowUnencrypted   bool   `yaml:"allow_unencrypted"`
}

// AlertTLS has the certificates for Zabbix.
type AlertTLS struct {
	CAFile     string `yaml:"ca_file"`
	CertFile   string `yaml:"cert_file"`
	KeyFile    string `yaml:"key_file"`
	ServerName string `yaml:"server_name"`
}

// PublicAddress is that of the installation for links, without a slash at the
// end; empty when nobody gave one.
func (c *Config) PublicAddress() string {
	return strings.TrimRight(cmp.Or(c.Alerts.PublicURL, c.SSO.PublicURL), "/")
}

// Where is the address of the destination, without what can be a secret: many
// webhooks have theirs in the path.
func (d *AlertDestination) Where() string {
	switch d.Kind {
	case KindAlertmanager:
		return strings.Join(d.URLs, ", ")
	case KindZabbix:
		return d.Address
	}
	u, err := url.Parse(d.URL)
	if err != nil {
		return ""
	}
	out := u.Scheme + "://" + u.Host
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		out += "/…"
	}
	return out
}

// Unencrypted tells whether what is sent can be read on a network.
func (d *AlertDestination) Unencrypted() bool {
	open := func(s string) bool {
		u, err := url.Parse(s)
		return err == nil && u.Scheme == "http" && !thisHost(u.Hostname())
	}
	switch d.Kind {
	case KindAlertmanager:
		return slices.ContainsFunc(d.URLs, open)
	case KindZabbix:
		host, _, _ := net.SplitHostPort(d.Address)
		return d.TLS == nil && !thisHost(host)
	}
	return open(d.URL)
}

func destinationPath(i int) string { return fmt.Sprintf("alerts.destinations[%d]", i) }

var labelName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`) })

// ownLabels are those that Aztarn writes in an alert for Alertmanager.
var ownLabels = []string{"alertname", "job", "rule", "severity", "trunk", "node", "tenant", "destination_group", "object"}

// checkWebURL says what is not accepted in an address, without repeating it:
// it could hold credentials.
func checkWebURL(s string) string {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http":
		return "must be an address such as https://alerts.example.com"
	case u.User != nil:
		return "must not have a user or password"
	case u.Fragment != "":
		return "must not have a fragment"
	}
	return ""
}

func plainText(s string, most int) bool {
	return s != "" && len(s) <= most && !strings.ContainsFunc(s, unicode.IsControl)
}

func validateAlerts(c *Config, bad func(string, string, ...any), rng func(string, bool, string, ...any), between func(string, Duration, time.Duration, time.Duration, string)) {
	a := &c.Alerts
	between("alerts.interval", a.Interval, 5*time.Second, time.Minute, "5s–1m")
	rng("alerts.max_bytes", a.MaxBytes >= 8<<20 && a.MaxBytes <= 1<<30, "must be 8MiB–1GiB")
	rng("alerts.max_per_rule", a.MaxPerRule >= 1 && a.MaxPerRule <= 1000, "must be 1–1000")
	rng("alerts.history_max_bytes", a.HistoryMaxBytes >= 16<<20, "must be at least 16MiB")
	between("storage.retention.alerts", c.Storage.Retention.Alerts, day, 5*365*day, "1d–1825d")
	if !slices.Contains(i18n.Languages, a.Language) {
		bad("alerts.language", "%q is not one of %s", a.Language, strings.Join(i18n.Languages, ", "))
	}
	if a.PublicURL != "" {
		if u, err := url.Parse(a.PublicURL); checkWebURL(a.PublicURL) != "" || err != nil || u.RawQuery != "" || strings.Trim(u.Path, "/") != "" {
			bad("alerts.public_url", "must be https://host[:port] or http://host[:port], without a path")
		}
	}
	o := &c.Observe
	if !slices.Contains([]string{NamesLocal, NamesToken, NamesOff}, o.Names) {
		bad("observe.names", "%q is not local, token or off", o.Names)
	}
	switch {
	case o.TokenEnv != "" && o.TokenFile != "":
		bad("observe", "set at most one of token_env and token_file")
	case o.Names == NamesToken && o.TokenEnv+o.TokenFile == "":
		bad("observe.names", "token needs token_env or token_file")
	}
	rng("observe.max_series", o.MaxSeries >= 1000 && o.MaxSeries <= 500_000, "must be 1000–500000")

	rng("alerts.destinations", len(a.Destinations) <= MaxAlertDestinations, "must have at most %d entries", MaxAlertDestinations)
	names := map[string]bool{}
	for i := range a.Destinations {
		d, key := &a.Destinations[i], destinationPath(i)
		switch {
		case !sourceName().MatchString(d.Name):
			bad(key+".name", "%q is not a name of 1–64 characters a-z, 0-9 and -", d.Name)
		case names[d.Name]:
			bad(key+".name", "name %q is used twice", d.Name)
		}
		names[d.Name] = true
		rng(key+".tenants", len(d.Tenants) <= MaxReservedTenants, "must have at most %d names", MaxReservedTenants)
		others := func(kind string, set map[string]bool) {
			for _, k := range slices.Sorted(maps.Keys(set)) {
				if set[k] {
					bad(key+"."+k, "it is not used with kind: %s", kind)
				}
			}
		}
		ofAlertmanager := map[string]bool{"urls": len(d.URLs) > 0, "labels": len(d.Labels) > 0, "user": d.User != "", "password": d.PasswordEnv+d.PasswordFile != "", "token": d.TokenEnv+d.TokenFile != ""}
		ofZabbix := map[string]bool{"address": d.Address != "", "host": d.Host != "", "tls": d.TLS != nil}
		ofWebhook := map[string]bool{"url": d.URL != "", "secret": d.SecretEnv+d.SecretFile != "", "previous_secret": d.PreviousSecretEnv+d.PreviousSecretFile != "", "allow_unencrypted": d.AllowUnencrypted}
		switch d.Kind {
		case KindAlertmanager:
			others(d.Kind, ofZabbix)
			others(d.Kind, ofWebhook)
			validateAlertmanager(d, key, bad, rng)
		case KindZabbix:
			others(d.Kind, ofAlertmanager)
			others(d.Kind, ofWebhook)
			if err := conf.HostPort(d.Address, false); err != nil {
				bad(key+".address", "%v", err)
			}
			if !plainText(d.Host, 128) {
				bad(key+".host", "the name of the host in Zabbix is required, with at most 128 characters")
			}
			if d.CAFile != "" {
				bad(key+".ca_file", "with kind: zabbix it goes inside tls")
			}
			if d.TLS != nil && (d.TLS.CertFile == "") != (d.TLS.KeyFile == "") {
				bad(key+".tls", "set both cert_file and key_file, or neither")
			}
		case KindWebhook:
			others(d.Kind, ofAlertmanager)
			others(d.Kind, ofZabbix)
			if why := checkWebURL(d.URL); why != "" {
				bad(key+".url", "%s", why)
			} else if strings.HasPrefix(d.URL, "http:") && !d.AllowUnencrypted {
				bad(key+".url", "https is required, or allow_unencrypted: true")
			}
			if (d.SecretEnv == "") == (d.SecretFile == "") {
				bad(key, "set exactly one of secret_env and secret_file")
			}
			if d.PreviousSecretEnv != "" && d.PreviousSecretFile != "" {
				bad(key, "set at most one of previous_secret_env and previous_secret_file")
			}
		default:
			bad(key+".kind", "%q is not %s, %s or %s", d.Kind, KindAlertmanager, KindZabbix, KindWebhook)
		}
	}
}

func validateAlertmanager(d *AlertDestination, key string, bad func(string, string, ...any), rng func(string, bool, string, ...any)) {
	rng(key+".urls", len(d.URLs) >= 1 && len(d.URLs) <= MaxAlertmanagers, "must have 1–%d addresses", MaxAlertmanagers)
	for i, s := range d.URLs {
		at := fmt.Sprintf("%s.urls[%d]", key, i)
		if why := checkWebURL(s); why != "" {
			bad(at, "%s", why)
		} else if u, _ := url.Parse(s); u.RawQuery != "" {
			bad(at, "must not have a query")
		} else if slices.Index(d.URLs, s) != i {
			bad(at, "the same address is there twice")
		}
	}
	rng(key+".labels", len(d.Labels) <= maxLabels, "must have at most %d", maxLabels)
	for _, name := range slices.Sorted(maps.Keys(d.Labels)) {
		if !labelName().MatchString(name) || slices.Contains(ownLabels, name) || !plainText(d.Labels[name], 256) {
			bad(key+".labels", "%q is not a label that can be added, or its value is not valid", name)
		}
	}
	switch {
	case d.PasswordEnv != "" && d.PasswordFile != "":
		bad(key, "set at most one of password_env and password_file")
	case d.TokenEnv != "" && d.TokenFile != "":
		bad(key, "set at most one of token_env and token_file")
	case d.User != "" && d.PasswordEnv+d.PasswordFile == "", d.User == "" && d.PasswordEnv+d.PasswordFile != "":
		bad(key, "user and its password go together")
	case d.User != "" && d.TokenEnv+d.TokenFile != "":
		bad(key, "set a user or a token, not both")
	}
}

// Who sees the names of trunks and tenants in the metrics (observe.names).
const (
	NamesLocal = "local"
	NamesToken = "token"
	NamesOff   = "off"
)

// AlertSecrets are those of a destination. Nothing keeps them but its
// connection.
type AlertSecrets struct {
	Password, Token  string
	Secret, Previous string
}

// Secrets reads those of the destination.
func (d *AlertDestination) Secrets(env Env) (out AlertSecrets, err error) {
	for _, x := range []struct {
		to                  *string
		name, envName, file string
		least               int
	}{
		{&out.Password, "password", d.PasswordEnv, d.PasswordFile, 1},
		{&out.Token, "token", d.TokenEnv, d.TokenFile, 1},
		{&out.Secret, "secret", d.SecretEnv, d.SecretFile, MinSecret},
		{&out.Previous, "previous_secret", d.PreviousSecretEnv, d.PreviousSecretFile, MinSecret},
	} {
		if (x.envName == "") == (x.file == "") {
			continue // none, or reported by Validate
		}
		if *x.to, err = longSecret(env, x.envName, x.file, x.least); err != nil {
			kind := "_env"
			if x.file != "" {
				kind = "_file"
			}
			return AlertSecrets{}, Error{Key: x.name + kind, Code: codeInvalid, Msg: err.Error()}
		}
	}
	return out, nil
}

func longSecret(env Env, envName, file string, least int) (string, error) {
	s, err := ReadSecret(env, envName, file)
	switch {
	case err != nil:
		return "", err
	case strings.ContainsAny(s, "\r\n"):
		return "", fmt.Errorf("the secret has more than one line")
	case len(s) < least:
		return "", fmt.Errorf("the secret has under %d characters", least)
	}
	return s, nil
}

// MetricsToken reads the token of the metrics; empty without one.
func (c *Config) MetricsToken(env Env) (string, error) {
	if c.Observe.TokenEnv+c.Observe.TokenFile == "" {
		return "", nil
	}
	return longSecret(env, c.Observe.TokenEnv, c.Observe.TokenFile, MinSecret)
}

func checkDestinations(c *Config, env Env) Errors {
	var errs Errors
	for i := range c.Alerts.Destinations {
		if _, err := c.Alerts.Destinations[i].Secrets(env); err != nil {
			e := err.(Error)
			e.Key = destinationPath(i) + "." + e.Key
			errs = append(errs, e)
		}
	}
	if c.Observe.TokenEnv == "" || c.Observe.TokenFile == "" {
		if _, err := c.MetricsToken(env); err != nil {
			k := "observe.token_env"
			if c.Observe.TokenFile != "" {
				k = "observe.token_file"
			}
			errs = append(errs, Error{Key: k, Code: codeInvalid, Msg: err.Error()})
		}
	}
	return errs
}

// AlertSecretNames lists the variables with secrets of the destinations: a
// backup does not have them, and says so. It lists the files on its own.
func (c *Config) AlertSecretNames() (out []string) {
	add := func(where, envName string) {
		if envName != "" {
			out = append(out, where+"_env: "+envName)
		}
	}
	for i := range c.Alerts.Destinations {
		d := &c.Alerts.Destinations[i]
		at := "alerts.destinations." + d.Name + "."
		add(at+"password", d.PasswordEnv)
		add(at+"token", d.TokenEnv)
		add(at+"secret", d.SecretEnv)
		add(at+"previous_secret", d.PreviousSecretEnv)
	}
	add("observe.token", c.Observe.TokenEnv)
	return out
}
