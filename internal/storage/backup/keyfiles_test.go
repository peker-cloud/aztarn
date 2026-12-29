// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/config"
)

// Every file with a credential is named, also those of lists.
//
// Requirements: 003/FR-023, 008/FR-027, 009/FR-029
func TestKeyFilesOfLists(t *testing.T) {
	c := config.Defaults()
	c.API.TLS.KeyFile = "api"
	c.HEP.Sources = []config.HEPSource{{Name: "gw-a", KeyFile: "hep"}, {Name: "gw-b"}}
	c.Correlation.Platforms = []config.Platform{{Name: "pbx", SecretFile: "pbx"}}
	c.SSO.OIDC = []config.OIDC{{Name: "corp", ClientSecretFile: "client"}}
	c.SSO.LDAP = []config.LDAP{{Name: "directory", BindPasswordFile: "reader", CAFile: "authority"}}
	c.Alerts.Destinations = []config.AlertDestination{{Name: "noc", SecretFile: "noc"}, {Name: "zbx", TLS: &config.AlertTLS{KeyFile: "zbx"}}}
	got := keyFiles(c)
	for _, want := range []KeyFile{
		{"api.tls.key_file", "api"},
		{"hep.sources.gw-a.key_file", "hep"},
		{"correlation.platforms.pbx.secret_file", "pbx"},
		{"sso.oidc.corp.client_secret_file", "client"},
		{"sso.ldap.directory.bind_password_file", "reader"},
		{"sso.ldap.directory.ca_file", "authority"},
		{"alerts.destinations.noc.secret_file", "noc"},
		{"alerts.destinations.zbx.tls.key_file", "zbx"},
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %v in %v", want, got)
		}
		if !secretKey.MatchString(want.Key) {
			t.Errorf("a backup cannot hold %s", want.Key)
		}
	}
	if len(got) != 8 {
		t.Errorf("%v", got)
	}
}
