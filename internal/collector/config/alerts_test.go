// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	oneHook    = "name: chat, kind: webhook, url: 'https://hooks.example.com/a', secret_env: ID"
	oneManager = "name: noc, kind: alertmanager, urls: ['https://a.example.com:9093']"
	oneZabbix  = "name: monitoring, kind: zabbix, address: '192.0.2.10:10051', host: Aztarn"
)

// Nothing is required, and nothing is sent anywhere.
//
// Requirements: 009/FR-001a, 009/FR-009, 009/FR-017, 009/FR-025
func TestAlertDefaults(t *testing.T) {
	env := testEnv(nil, nil)
	c := mustParse(t, "storage: {backend: sqlite}\n", env)
	if errs := Check(c, env, 4); len(errs) != 0 {
		t.Fatal(errs)
	}
	a, o := &c.Alerts, &c.Observe
	if a.Interval.D() != 15*time.Second || a.MaxBytes != 64<<20 || a.MaxPerRule != 100 || a.HistoryMaxBytes != 256<<20 || a.Language != "en" || a.PublicURL != "" || len(a.Destinations) != 0 ||
		c.Storage.Retention.Alerts.D() != 90*day || o.Names != NamesLocal || o.TokenEnv+o.TokenFile != "" || o.MaxSeries != 25_000 || c.PublicAddress() != "" {
		t.Errorf("the defaults are not the documented ones: %+v %+v", a, o)
	}
	c = mustParse(t, "sso: {public_url: 'https://a.example.com/'}\n", env)
	if got := c.PublicAddress(); got != "https://a.example.com" {
		t.Error(got)
	}
	c.Alerts.PublicURL = "https://b.example.com"
	if got := c.PublicAddress(); got != "https://b.example.com" {
		t.Error(got)
	}
}

// Requirements: 009/FR-005, 009/FR-006, 009/FR-007, 009/FR-017, 009/FR-024, 009/FR-029
func TestAlertValidation(t *testing.T) {
	const rng, bad = "AZ-1141 ", "AZ-1140 "
	long := strings.Repeat("s", MinSecret)
	env := testEnv(map[string]string{"ID": long, "SHORT": long[1:]}, map[string]string{"/id": long, "/lines": long + "\n" + long})
	list := func(d ...string) string { return "alerts: {destinations: [{" + strings.Join(d, "}, {") + "}]}" }
	with := func(d, old, new string) string {
		if !strings.Contains(d, old) {
			t.Fatal(old)
		}
		return list(strings.Replace(d, old, new, 1))
	}
	var many, urls, tenants []string
	for i := range 101 {
		many = append(many, strings.Replace(oneHook, "chat", fmt.Sprintf("d-%d", i), 1))
		urls = append(urls, fmt.Sprintf("'https://a%d.example.com'", i))
		tenants = append(tenants, fmt.Sprintf("t%d", i))
	}
	const at = "alerts.destinations[0]"
	for _, c := range []struct{ name, yaml, want string }{
		{"smallest", "alerts: {interval: 5s, max_bytes: 8MiB, max_per_rule: 1, history_max_bytes: 16MiB, language: es, public_url: 'http://192.0.2.1:9063/'}\nobserve: {names: off, max_series: 1000}", ""},
		{"largest", "alerts: {interval: 1m, max_bytes: 1GiB, max_per_rule: 1000}\nobserve: {names: token, token_file: /id, max_series: 500000}", ""},
		{
			"below", "alerts: {interval: 4s, max_bytes: 7MiB, max_per_rule: 0, history_max_bytes: 15MiB}\nobserve: {max_series: 999}",
			rng + "alerts.interval\n" + rng + "alerts.max_bytes\n" + rng + "alerts.max_per_rule\n" + rng + "alerts.history_max_bytes\n" + rng + "observe.max_series\n",
		},
		{"above", "alerts: {interval: 61s, max_bytes: 2GiB, max_per_rule: 1001}\nobserve: {max_series: 500001}", rng + "alerts.interval\n" + rng + "alerts.max_bytes\n" + rng + "alerts.max_per_rule\n" + rng + "observe.max_series\n"},
		{"language", "alerts: {language: fr}", bad + "alerts.language\n"},
		{"public address with a path", "alerts: {public_url: 'https://a.example.com/x'}", bad + "alerts.public_url\n"},
		{"public address with a user", "alerts: {public_url: 'https://u:p@a.example.com'}", bad + "alerts.public_url\n"},
		{"names", "observe: {names: all}", bad + "observe.names\n"},
		{"names by a token that is not there", "observe: {names: token}", bad + "observe.names\n"},
		{"two tokens", "observe: {token_env: ID, token_file: /id}", bad + "observe\n"},
		{"short token", "observe: {token_env: SHORT}", bad + "observe.token_env\n"},
		{"token file not there", "observe: {token_file: /no}", bad + "observe.token_file\n"},

		{"each kind", list(oneHook, oneManager, oneZabbix), ""},
		{"16", list(many[:16]...), ""},
		{"17", list(many[:17]...), rng + "alerts.destinations\n"},
		{"one name", list(oneHook, strings.Replace(oneZabbix, "monitoring", "chat", 1)), bad + "alerts.destinations[1].name\n"},
		{"name", with(oneHook, "chat", "Chat 1"), bad + at + ".name\n"},
		{"kind", with(oneHook, "webhook", "email"), bad + at + ".kind\n"},
		{"100 tenants", list(oneHook + ", tenants: [" + strings.Join(tenants[:100], ", ") + "]"), ""},
		{"101 tenants", list(oneHook + ", tenants: [" + strings.Join(tenants, ", ") + "]"), rng + at + ".tenants\n"},

		{"without encryption", with(oneHook, "https", "http"), bad + at + ".url\n"},
		{"without encryption, allowed", with(oneHook, "'https://hooks.example.com/a'", "'http://hooks.example.com/a', allow_unencrypted: true"), ""},
		{"user in the address", with(oneHook, "https://", "https://u:p@"), bad + at + ".url\n"},
		{"other scheme", with(oneHook, "https://", "ftp://"), bad + at + ".url\n"},
		{"no secret", with(oneHook, ", secret_env: ID", ""), bad + at + "\n"},
		{"short secret", with(oneHook, "ID", "SHORT"), bad + at + ".secret_env\n"},
		{"secret of two lines", with(oneHook, "secret_env: ID", "secret_file: /lines"), bad + at + ".secret_file\n"},
		{"two secrets", list(oneHook + ", previous_secret_file: /id"), ""},
		{"previous secret not there", list(oneHook + ", previous_secret_file: /no"), bad + at + ".previous_secret_file\n"},
		{"key of another kind", list(oneHook + ", host: Aztarn"), bad + at + ".host\n"},

		{"8 addresses", with(oneManager, "'https://a.example.com:9093'", strings.Join(urls[:8], ", ")), ""},
		{"9 addresses", with(oneManager, "'https://a.example.com:9093'", strings.Join(urls[:9], ", ")), rng + at + ".urls\n"},
		{"no address", with(oneManager, "'https://a.example.com:9093'", ""), rng + at + ".urls\n"},
		{"one address twice", with(oneManager, "'https://a.example.com:9093'", urls[0]+", "+urls[0]), bad + at + ".urls[1]\n"},
		{"labels", list(oneManager + ", labels: {team: voice, env_1: lab}"), ""},
		{"a label of Aztarn", list(oneManager + ", labels: {severity: page}"), bad + at + ".labels\n"},
		{"a label that is none", list(oneManager + ", labels: {'the team': voice}"), bad + at + ".labels\n"},
		{"user", list(oneManager + ", user: a, password_env: ID"), ""},
		{"user without a password", list(oneManager + ", user: a"), bad + at + "\n"},
		{"token", list(oneManager + ", token_file: /id"), ""},
		{"user and token", list(oneManager + ", user: a, password_env: ID, token_env: ID"), bad + at + "\n"},

		{"certificates", list(oneZabbix + ", tls: {ca_file: /ca, cert_file: /c, key_file: /k, server_name: z}"), ""},
		{"certificate without a key", list(oneZabbix + ", tls: {cert_file: /c}"), bad + at + ".tls\n"},
		{"no port", with(oneZabbix, ":10051", ""), bad + at + ".address\n"},
		{"no host", with(oneZabbix, ", host: Aztarn", ""), bad + at + ".host\n"},
	} {
		if got := storageErrs(t, "storage: {backend: sqlite}\n"+c.yaml+"\n", env); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
	if got := storageErrs(t, "storage: {backend: sqlite, retention: {alerts: 23h}}\n", env); got != rng+"storage.retention.alerts\n" {
		t.Error(got)
	}
}

// A secret is never a value of the file, nor in a copy of the configuration
// or in the message about it.
//
// Requirements: 009/FR-017, 009/FR-029
func TestDestinationSecretIsNotKept(t *testing.T) {
	for _, k := range []string{"secret", "password", "token", "previous_secret"} {
		if _, err := Parse([]byte("alerts: {destinations: [{"+k+": x}]}\n"), testEnv(nil, nil)); err == nil {
			t.Errorf("%s is accepted", k)
		}
	}
	const short, hiddenLong = "a-short-secret", "a-secret-of-more-than-32-characters"
	env := testEnv(map[string]string{"ID": hiddenLong, "SHORT": short}, nil)
	c := mustParse(t, "storage: {backend: sqlite}\nobserve: {token_env: ID}\nalerts: {destinations: [{"+oneHook+"}, {"+oneManager+", user: a, password_env: ID}]}\n", env)
	if errs := Check(c, env, 4); len(errs) != 0 {
		t.Fatal(errs)
	}
	a, err := c.Alerts.Destinations[0].Secrets(env)
	b, err2 := c.Alerts.Destinations[1].Secrets(env)
	token, err3 := c.MetricsToken(env)
	if err := errors.Join(err, err2, err3); err != nil || a.Secret != hiddenLong || b.Password != hiddenLong || token != hiddenLong {
		t.Error("the secrets were not read", err)
	}
	if s := fmt.Sprintf("%+v %+v", *c, RedactedMap(c)); strings.Contains(s, hiddenLong) {
		t.Error("the secret is in the configuration")
	}
	if got := c.AlertSecretNames(); !slices.Equal(got, []string{"alerts.destinations.chat.secret_env: ID", "alerts.destinations.noc.password_env: ID", "observe.token_env: ID"}) {
		t.Errorf("%q", got)
	}
	c.Alerts.Destinations[0].SecretEnv = "SHORT"
	if errs := Check(c, env, 4); len(errs) != 1 || strings.Contains(errs.Error(), short) {
		t.Error(errs)
	}
}

// Requirements: 009/FR-009, 009/FR-016, 009/FR-017
func TestAlertReload(t *testing.T) {
	env := testEnv(nil, nil)
	next := mustParse(t, "alerts: {interval: 5s, max_bytes: 9MiB, max_per_rule: 2, history_max_bytes: 17MiB, language: es, public_url: 'https://a.example.com', destinations: [{"+oneHook+"}]}\n"+
		"observe: {names: off, token_env: X, token_file: /x, max_series: 2000}\nstorage: {retention: {alerts: 2d}}\n", env)
	if r := RestartChanges(mustParse(t, "", env), next); len(r) != 0 {
		t.Errorf("these keys do not need a restart: %v", r)
	}
	if got := RetentionChanges(mustParse(t, "", env), next); !slices.Equal(got, []string{"storage.retention.alerts: 90d -> 2d"}) {
		t.Error(got)
	}
}

// Requirements: 009/FR-007, 009/FR-017
func TestUnencryptedDestinations(t *testing.T) {
	for d, want := range map[*AlertDestination]bool{
		{Kind: KindWebhook, URL: "https://a.example.com"}:                                       false,
		{Kind: KindWebhook, URL: "http://a.example.com"}:                                        true,
		{Kind: KindWebhook, URL: "http://127.0.0.1:1"}:                                          false,
		{Kind: KindAlertmanager, URLs: []string{"https://a.example.com", "http://192.0.2.1:1"}}: true,
		{Kind: KindZabbix, Address: "192.0.2.1:10051"}:                                          true,
		{Kind: KindZabbix, Address: "localhost:10051"}:                                          false,
		{Kind: KindZabbix, Address: "192.0.2.1:10051", TLS: &AlertTLS{}}:                        false,
	} {
		if d.Unencrypted() != want {
			t.Errorf("%s: want %v", d.Where(), want)
		}
	}
}
