// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/ldap"
	"github.com/peker-cloud/aztarn/internal/testkit/oidc"
)

// Names of the providers in the configuration.
const (
	OIDC = "corp"
	LDAP = "directory"
)

// SSO are a provider of each kind, for a collector.
type SSO struct {
	OIDC   *oidc.Provider
	LDAP   *ldap.Directory
	secret string
	reader string
}

// NewSSO runs both. Its Config is for Start, and Join is called with the
// collector.
func NewSSO(t testing.TB) *SSO {
	t.Helper()
	dir := t.TempDir()
	x := &SSO{OIDC: oidc.Start(t), LDAP: ldap.Start(t), secret: filepath.Join(dir, "client"), reader: filepath.Join(dir, "reader")}
	for path, s := range map[string]string{x.secret: oidc.Secret, x.reader: ldap.ReaderSecret} {
		if err := os.WriteFile(path, []byte(s+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return x
}

// Config adds the providers to a configuration.
func (x *SSO) Config(c *config.Config) {
	c.SSO.OIDC = []config.OIDC{{Name: OIDC, Label: "Example ID", Issuer: x.OIDC.URL, ClientID: oidc.ClientID, ClientSecretFile: x.secret}}
	c.SSO.LDAP = []config.LDAP{{Name: LDAP, Label: "Example directory", URL: x.LDAP.URL, CAFile: x.LDAP.CAFile, BindDN: ldap.Reader, BindPasswordFile: x.reader, UserBase: ldap.Base}}
}

// Join gives the provider the time of the collector.
func (x *SSO) Join(r *Rig) { x.OIDC.Clock(r.Clock.Now) }

// Map gives roles and limits to a group of a provider, and returns the ID of
// the mapping.
func (r *Rig) Map(provider, group string, l accounts.Limits, roles ...string) string {
	r.t.Helper()
	m, err := r.Accounts.CreateMapping(accounts.By{}, accounts.MappingValues{Provider: provider, Group: group, Roles: roles, Limits: l}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return m.ID
}
