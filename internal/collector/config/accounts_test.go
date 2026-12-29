// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	oneOIDC = "name: company, issuer: 'https://id.example.com/realm', client_id: aztarn, client_secret_env: ID"
	oneLDAP = "name: directory, url: 'ldaps://ldap.example.com', bind_dn: 'cn=reader,dc=example,dc=com', bind_password_env: ID, user_base: 'ou=people,dc=example,dc=com'"
)

// Local accounts need nothing in the file.
//
// Requirements: 008/FR-005, 008/FR-006, 008/FR-013, 008/FR-018
func TestAccountDefaults(t *testing.T) {
	env := testEnv(nil, nil)
	c := mustParse(t, "storage: {backend: sqlite}\n", env)
	if errs := Check(c, env, 4); len(errs) != 0 {
		t.Fatal(errs)
	}
	if c.SignIn.LockMax.D() != 15*time.Minute || c.SignIn.OneTimePassword.D() != 24*time.Hour || c.SSO.SessionMax.D() != 12*time.Hour || c.SSO.CheckEvery.D() != time.Hour ||
		c.SSO.TokenMaxUnchecked.D() != 30*day || c.Audit.MaxBytes != 256<<20 || c.Audit.Syslog.Address != "" || len(c.SSO.OIDC)+len(c.SSO.LDAP) != 0 || c.Storage.Retention.Audit.D() != 365*day {
		t.Errorf("the defaults are not the documented ones: %+v %+v %+v", c.SignIn, c.SSO, c.Audit)
	}
	o, l := OIDC{Name: "a"}.WithDefaults(), LDAP{Name: "b"}.WithDefaults()
	if o.Label != "a" || !slices.Equal(o.Scopes, []string{"openid", "profile", "groups"}) || o.GroupsClaim != "groups" || o.NameClaim != "preferred_username" ||
		l.Label != "b" || l.UserFilter != "(uid={name})" || l.IDAttribute != "entryUUID" || l.NameAttribute != "uid" || l.Groups != GroupsMemberOf || l.GroupFilter != "(member={dn})" {
		t.Errorf("%+v %+v", o, l)
	}
}

// Requirements: 008/FR-005, 008/FR-006, 008/FR-013, 008/FR-018
func TestAccountValidation(t *testing.T) {
	const rng, bad = "AZ-1141 ", "AZ-1140 "
	env := testEnv(map[string]string{"ID": hidden}, map[string]string{"/id": hidden})
	url := "public_url: 'https://aztarn.example.com', "
	var many []string
	for i := range 9 {
		many = append(many, "{"+strings.Replace(oneLDAP, "directory", fmt.Sprintf("d-%d", i), 1)+"}")
	}
	ldap := func(old, new string) string {
		if !strings.Contains(oneLDAP, old) {
			t.Fatal(old)
		}
		return "sso: {ldap: [{" + strings.Replace(oneLDAP, old, new, 1) + "}]}"
	}
	oidc := func(old, new string) string {
		if !strings.Contains(oneOIDC, old) {
			t.Fatal(old)
		}
		return "sso: {" + url + "oidc: [{" + strings.Replace(oneOIDC, old, new, 1) + "}]}"
	}
	for _, c := range []struct{ name, yaml, want string }{
		{"smallest", "sign_in: {lock_max: 1m, one_time_password: 1h}\nsso: {session_max: 1h, check_every: 5m, token_max_unchecked: 1d}\naudit: {max_bytes: 32MiB}", ""},
		{"largest", "sign_in: {lock_max: 24h, one_time_password: 7d}\nsso: {session_max: 7d, check_every: 24h, token_max_unchecked: 365d}\naudit: {max_bytes: 64GiB}", ""},
		{
			"below", "sign_in: {lock_max: 59s, one_time_password: 59m}\nsso: {session_max: 59m, check_every: 4m, token_max_unchecked: 23h}\naudit: {max_bytes: 31MiB}",
			rng + "sign_in.lock_max\n" + rng + "sign_in.one_time_password\n" + rng + "sso.session_max\n" + rng + "sso.check_every\n" + rng + "sso.token_max_unchecked\n" + rng + "audit.max_bytes\n",
		},
		{
			"above", "sign_in: {lock_max: 25h, one_time_password: 8d}\nsso: {session_max: 8d, check_every: 25h, token_max_unchecked: 366d}\naudit: {max_bytes: 65GiB}",
			rng + "sign_in.lock_max\n" + rng + "sign_in.one_time_password\n" + rng + "sso.session_max\n" + rng + "sso.check_every\n" + rng + "sso.token_max_unchecked\n" + rng + "audit.max_bytes\n",
		},
		{"oidc", oidc("aztarn", "aztarn"), ""},
		{"oidc and file", oidc("client_secret_env: ID", "client_secret_file: /id"), ""},
		{"no public address", "sso: {oidc: [{" + oneOIDC + "}]}", bad + "sso.public_url\n"},
		{"public address of this host", "sso: {public_url: 'http://localhost:9080'}", ""},
		{"public address without encryption", "sso: {public_url: 'http://aztarn.example.com'}", bad + "sso.public_url\n"},
		{"public address with a path", "sso: {public_url: 'https://aztarn.example.com/x'}", bad + "sso.public_url\n"},
		{"issuer without encryption", oidc("https://id", "http://id"), bad + "sso.oidc[0].issuer\n"},
		{"no client", oidc("client_id: aztarn, ", ""), bad + "sso.oidc[0].client_id\n"},
		{"no secret", oidc(", client_secret_env: ID", ""), bad + "sso.oidc[0]\n"},
		{"both secrets", oidc("client_secret_env: ID", "client_secret_env: ID, client_secret_file: /id"), bad + "sso.oidc[0]\n"},
		{"secret not there", oidc("client_secret_env: ID", "client_secret_env: OTHER"), bad + "sso.oidc[0].client_secret_env\n"},
		{"without openid", oidc("client_id", "scopes: [profile], client_id"), bad + "sso.oidc[0].scopes\n"},
		{"ldap", ldap("name", "name"), ""},
		{"starttls", ldap("url: 'ldaps", "starttls: true, url: 'ldap"), ""},
		{"ldap without encryption", ldap("ldaps:", "ldap:"), bad + "sso.ldap[0].url\n"},
		{"encrypted twice", ldap("name", "starttls: true, name"), bad + "sso.ldap[0].starttls\n"},
		{"other address", ldap("ldaps:", "https:"), bad + "sso.ldap[0].url\n"},
		{"empty", "sso: {ldap: [{bind_password_env: ID}]}", bad + "sso.ldap[0].name\n" + bad + "sso.ldap[0].url\n" + bad + "sso.ldap[0].bind_dn\n" + bad + "sso.ldap[0].user_base\n"},
		{"filters", ldap("name", "user_filter: '(uid=x)', group_filter: 'member={dn}', name"), bad + "sso.ldap[0].user_filter\n" + bad + "sso.ldap[0].group_filter\n"},
		{"search without a base", ldap("name", "groups: search, name"), bad + "sso.ldap[0].group_base\n"},
		{"unknown groups", ldap("name", "groups: all, name"), bad + "sso.ldap[0].groups\n"},
		{"password file not there", ldap("bind_password_env: ID", "bind_password_file: /other"), bad + "sso.ldap[0].bind_password_file\n"},
		{"one name", "sso: {" + url + "oidc: [{" + strings.Replace(oneOIDC, "company", "directory", 1) + "}], ldap: [{" + oneLDAP + "}]}", bad + "sso.ldap[0].name\n"},
		{"8", "sso: {ldap: [" + strings.Join(many[:8], ", ") + "]}", ""},
		{"9", "sso: {ldap: [" + strings.Join(many, ", ") + "]}", rng + "sso\n"},
		{"syslog", "audit: {syslog: {address: 'tls://logs.example.com:6514', ca_file: /ca.pem}}", ""},
		{"syslog without a port", "audit: {syslog: {address: 'udp://logs.example.com'}}", bad + "audit.syslog.address\n"},
		{"syslog of another kind", "audit: {syslog: {address: 'http://logs.example.com:80'}}", bad + "audit.syslog.address\n"},
		{"authority unused", "audit: {syslog: {address: 'udp://logs.example.com:514', ca_file: /ca.pem}}", bad + "audit.syslog.ca_file\n"},
	} {
		if got := storageErrs(t, "storage: {backend: sqlite}\n"+c.yaml+"\n", env); got != c.want {
			t.Errorf("%s:\n%swant\n%s", c.name, got, c.want)
		}
	}
}

// A secret is never a value of the file, nor in a copy of the configuration.
//
// Requirements: 008/FR-018
func TestProviderSecretIsNotKept(t *testing.T) {
	for _, y := range []string{"sso: {oidc: [{client_secret: x}]}\n", "sso: {ldap: [{bind_password: x}]}\n", "sso: {mappings: []}\n", "users: []\n"} {
		if _, err := Parse([]byte(y), testEnv(nil, nil)); err == nil {
			t.Errorf("%q is accepted", y)
		}
	}
	env := testEnv(map[string]string{"ID": hidden}, nil)
	c := mustParse(t, "storage: {backend: sqlite}\nsso: {public_url: 'https://aztarn.example.com', oidc: [{"+oneOIDC+"}], ldap: [{"+oneLDAP+"}]}\n", env)
	if errs := Check(c, env, 4); len(errs) != 0 {
		t.Fatal(errs)
	}
	a, err := c.SSO.OIDC[0].Secret(env)
	b, err2 := c.SSO.LDAP[0].Password(env)
	if err != nil || err2 != nil || a != hidden || b != hidden {
		t.Errorf("the secrets were not read: %v %v", err, err2)
	}
	if s := fmt.Sprintf("%+v %+v", *c, RedactedMap(c)); strings.Contains(s, hidden) {
		t.Error("the secret is in the configuration")
	}
}

// Requirements: 008/FR-018
func TestAccountReload(t *testing.T) {
	env := testEnv(nil, nil)
	next := mustParse(t, "sign_in: {lock_max: 5m, one_time_password: 2h}\nsso: {public_url: 'https://a.example.com', session_max: 2h, check_every: 2h, token_max_unchecked: 2d, oidc: [{name: a}], ldap: [{name: b}]}\n"+
		"audit: {max_bytes: 64MiB, syslog: {address: 'tls://a.example.com:1', ca_file: /a}}\n", env)
	if r := RestartChanges(mustParse(t, "", env), next); !slices.Equal(r, []string{"sso.public_url", "sso.oidc", "sso.ldap"}) {
		t.Errorf("these keys need a restart: %v", r)
	}
	if n, a, h := next.Audit.SyslogHost(); n != "tls" || a != "a.example.com:1" || h != "a.example.com" {
		t.Error(n, a, h)
	}
}
