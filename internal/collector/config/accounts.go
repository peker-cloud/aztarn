// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// MaxProviders is the number of OIDC and LDAP providers together.
const MaxProviders = 8

// SignIn is the sign_in section (spec 008 contracts/configuration.md).
type SignIn struct {
	LockMax         Duration `yaml:"lock_max" default:"15m" reload:"sighup" doc:"cfg.collector.sign_in.lock_max"`
	OneTimePassword Duration `yaml:"one_time_password" default:"24h" reload:"sighup" doc:"cfg.collector.sign_in.one_time_password"`
}

// SSO is the sso section: where the providers are and with which credentials.
// The mapping of their groups is changed in the interface (decision D25).
type SSO struct {
	PublicURL         string   `yaml:"public_url" reload:"restart" doc:"cfg.collector.sso.public_url"`
	SessionMax        Duration `yaml:"session_max" default:"12h" reload:"sighup" doc:"cfg.collector.sso.session_max"`
	CheckEvery        Duration `yaml:"check_every" default:"1h" reload:"sighup" doc:"cfg.collector.sso.check_every"`
	TokenMaxUnchecked Duration `yaml:"token_max_unchecked" default:"30d" reload:"sighup" doc:"cfg.collector.sso.token_max_unchecked"`
	OIDC              []OIDC   `yaml:"oidc" reload:"restart" doc:"cfg.collector.sso.oidc"`
	LDAP              []LDAP   `yaml:"ldap" reload:"restart" doc:"cfg.collector.sso.ldap"`
}

// OIDC is a provider of OpenID Connect.
type OIDC struct {
	Name             string   `yaml:"name"`
	Label            string   `yaml:"label"` // of its button; the name when empty
	Issuer           string   `yaml:"issuer"`
	ClientID         string   `yaml:"client_id"`
	ClientSecretEnv  string   `yaml:"client_secret_env"`
	ClientSecretFile string   `yaml:"client_secret_file"`
	Scopes           []string `yaml:"scopes"`       // openid, profile and groups when empty
	GroupsClaim      string   `yaml:"groups_claim"` // groups
	NameClaim        string   `yaml:"name_claim"`   // preferred_username
	CAFile           string   `yaml:"ca_file"`      // authority of its certificate; empty: those of the system
}

// LDAP is a directory.
type LDAP struct {
	Name             string `yaml:"name"`
	Label            string `yaml:"label"`
	URL              string `yaml:"url"` // ldaps://, or ldap:// with starttls
	StartTLS         bool   `yaml:"starttls"`
	CAFile           string `yaml:"ca_file"`
	BindDN           string `yaml:"bind_dn"`
	BindPasswordEnv  string `yaml:"bind_password_env"`
	BindPasswordFile string `yaml:"bind_password_file"`
	UserBase         string `yaml:"user_base"`
	UserFilter       string `yaml:"user_filter"`    // with {name} once; (uid={name})
	IDAttribute      string `yaml:"id_attribute"`   // entryUUID
	NameAttribute    string `yaml:"name_attribute"` // uid
	Groups           string `yaml:"groups"`         // member_of or search
	GroupBase        string `yaml:"group_base"`
	GroupFilter      string `yaml:"group_filter"` // with {dn} once; (member={dn})
	Nested           bool   `yaml:"nested"`       // groups inside groups, in Active Directory
}

// Ways to find the groups of a person in a directory.
const (
	GroupsMemberOf = "member_of"
	GroupsSearch   = "search"
)

// WithDefaults returns the provider with what its file leaves out.
func (p OIDC) WithDefaults() OIDC {
	p.Label = cmp.Or(p.Label, p.Name)
	if len(p.Scopes) == 0 {
		p.Scopes = []string{"openid", "profile", "groups"}
	}
	p.GroupsClaim, p.NameClaim = cmp.Or(p.GroupsClaim, "groups"), cmp.Or(p.NameClaim, "preferred_username")
	return p
}

// WithDefaults returns the directory with what its file leaves out.
func (p LDAP) WithDefaults() LDAP {
	p.Label = cmp.Or(p.Label, p.Name)
	p.UserFilter, p.IDAttribute, p.NameAttribute = cmp.Or(p.UserFilter, "(uid={name})"), cmp.Or(p.IDAttribute, "entryUUID"), cmp.Or(p.NameAttribute, "uid")
	p.Groups, p.GroupFilter = cmp.Or(p.Groups, GroupsMemberOf), cmp.Or(p.GroupFilter, "(member={dn})")
	return p
}

// Secret reads the secret of the client.
func (p OIDC) Secret(env Env) (string, error) {
	return ReadSecret(env, p.ClientSecretEnv, p.ClientSecretFile)
}

// Password reads the password of the account that only reads.
func (p LDAP) Password(env Env) (string, error) {
	return ReadSecret(env, p.BindPasswordEnv, p.BindPasswordFile)
}

// Audit is the audit section.
type Audit struct {
	MaxBytes Bytes `yaml:"max_bytes" default:"256MiB" reload:"sighup" doc:"cfg.collector.audit.max_bytes"`
	Syslog   struct {
		Address string `yaml:"address" reload:"sighup" doc:"cfg.collector.audit.syslog.address"`
		CAFile  string `yaml:"ca_file" reload:"sighup" doc:"cfg.collector.audit.syslog.ca_file"`
	} `yaml:"syslog"`
}

func validateAccounts(c *Config, bad func(string, string, ...any), rng func(string, bool, string, ...any), between func(string, Duration, time.Duration, time.Duration, string)) {
	between("sign_in.lock_max", c.SignIn.LockMax, time.Minute, 24*time.Hour, "1m–24h")
	between("sign_in.one_time_password", c.SignIn.OneTimePassword, time.Hour, 7*day, "1h–7d")
	s := &c.SSO
	between("sso.session_max", s.SessionMax, time.Hour, 7*day, "1h–7d")
	between("sso.check_every", s.CheckEvery, 5*time.Minute, 24*time.Hour, "5m–24h")
	between("sso.token_max_unchecked", s.TokenMaxUnchecked, day, 365*day, "1d–365d")
	if s.PublicURL != "" {
		if u, err := url.Parse(s.PublicURL); err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" || u.Scheme != "https" && (u.Scheme != "http" || !thisHost(u.Hostname())) {
			bad("sso.public_url", "must be https://host[:port] without a path, or http:// for this host")
		}
	} else if len(s.OIDC) > 0 {
		bad("sso.public_url", "it is required with sso.oidc: the provider returns people to it")
	}
	rng("sso", len(s.OIDC)+len(s.LDAP) <= MaxProviders, "must have at most %d providers", MaxProviders)
	names := map[string]bool{}
	name := func(key, n string) {
		switch {
		case !sourceName().MatchString(n):
			bad(key+".name", "%q is not a name of 1–64 characters a-z, 0-9 and -", n)
		case names[n]:
			bad(key+".name", "name %q is used twice", n)
		}
		names[n] = true
	}
	for i, p := range s.OIDC {
		key := oidcPath(i)
		name(key, p.Name)
		if u, err := url.Parse(p.Issuer); err != nil || u.Host == "" || u.Scheme != "https" && (u.Scheme != "http" || !thisHost(u.Hostname())) {
			bad(key+".issuer", "must be an https:// address")
		}
		if p.ClientID == "" {
			bad(key+".client_id", "it is required")
		}
		if (p.ClientSecretEnv == "") == (p.ClientSecretFile == "") {
			bad(key, "set exactly one of client_secret_env and client_secret_file")
		}
		if len(p.Scopes) > 0 && !slices.Contains(p.Scopes, "openid") {
			bad(key+".scopes", "openid is required")
		}
	}
	for i, p := range s.LDAP {
		key := ldapPath(i)
		name(key, p.Name)
		u, err := url.Parse(p.URL)
		switch {
		case err != nil || u.Host == "" || u.Scheme != "ldap" && u.Scheme != "ldaps":
			bad(key+".url", "must be ldaps://host[:port], or ldap:// with starttls")
		case u.Scheme == "ldap" && !p.StartTLS:
			bad(key+".url", "a directory without encryption is not accepted: use ldaps://, or starttls: true")
		case u.Scheme == "ldaps" && p.StartTLS:
			bad(key+".starttls", "ldaps:// is already encrypted")
		}
		for _, f := range []struct{ k, v string }{{"bind_dn", p.BindDN}, {"user_base", p.UserBase}} {
			if f.v == "" {
				bad(key+"."+f.k, "it is required")
			}
		}
		if (p.BindPasswordEnv == "") == (p.BindPasswordFile == "") {
			bad(key, "set exactly one of bind_password_env and bind_password_file")
		}
		filter := func(k, v, part string) {
			if v != "" && (strings.Count(v, part) != 1 || v[0] != '(' || v[len(v)-1] != ')') {
				bad(key+"."+k, "must be a filter in parentheses with %s once", part)
			}
		}
		filter("user_filter", p.UserFilter, "{name}")
		filter("group_filter", p.GroupFilter, "{dn}")
		switch p.Groups {
		case "", GroupsMemberOf:
		case GroupsSearch:
			if p.GroupBase == "" {
				bad(key+".group_base", "it is required with groups: search")
			}
		default:
			bad(key+".groups", "%q is not member_of or search", p.Groups)
		}
	}
	rng("audit.max_bytes", c.Audit.MaxBytes >= 32<<20 && c.Audit.MaxBytes <= 64<<30, "must be 32MiB–64GiB")
	if a := c.Audit.Syslog.Address; a != "" {
		if u, err := url.Parse(a); err != nil || !slices.Contains([]string{"udp", "tcp", "tls"}, u.Scheme) || u.Hostname() == "" || u.Port() == "" || u.Path != "" {
			bad("audit.syslog.address", "must be udp://, tcp:// or tls:// with host and port")
		} else if u.Scheme != "tls" && c.Audit.Syslog.CAFile != "" {
			bad("audit.syslog.ca_file", "only used with tls://")
		}
	}
}

// thisHost tells whether a name can only be that of the host itself.
func thisHost(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.IsLoopback()
	}
	return host == "localhost"
}

func oidcPath(i int) string { return fmt.Sprintf("sso.oidc[%d]", i) }
func ldapPath(i int) string { return fmt.Sprintf("sso.ldap[%d]", i) }

// checkProviders reads the secret of each provider and says which cannot be
// read. Nothing keeps it.
func checkProviders(c *Config, env Env) Errors {
	var errs Errors
	look := func(key, name, envName, file string) {
		if (envName == "") == (file == "") {
			return // reported by Validate
		}
		if _, err := ReadSecret(env, envName, file); err != nil {
			k := "_env"
			if file != "" {
				k = "_file"
			}
			errs = append(errs, Error{Key: key + "." + name + k, Code: codeInvalid, Msg: err.Error()})
		}
	}
	for i, p := range c.SSO.OIDC {
		look(oidcPath(i), "client_secret", p.ClientSecretEnv, p.ClientSecretFile)
	}
	for i, p := range c.SSO.LDAP {
		look(ldapPath(i), "bind_password", p.BindPasswordEnv, p.BindPasswordFile)
	}
	return errs
}

// SyslogHost returns the network, the address and the name of the server of
// audit.syslog.address.
func (a *Audit) SyslogHost() (network, address, host string) {
	u, err := url.Parse(a.Syslog.Address)
	if err != nil || a.Syslog.Address == "" {
		return "", "", ""
	}
	return u.Scheme, net.JoinHostPort(u.Hostname(), u.Port()), u.Hostname()
}
