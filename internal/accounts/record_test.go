// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
)

// Every field of an account is either in what a record says or is named here
// as one that never is. A new field has to be put on one side.
//
// Requirements: 008/FR-001, 008/FR-012
func TestRecordsHaveNoSecret(t *testing.T) {
	const secret = "never-in-a-record"
	never := []string{"Password", "TOTP", "Recovery"}
	said := map[string]string{"Name": "name:", "DisplayName": "display_name:", "Kind": "kind:", "Provider": "provider:", "State": "state:", "Mappings": "mappings:", "Roles": "roles:", "Limits": "limits.nodes:", "MustChange": "password: one-time", "PasswordUntil": "until"}
	silent := []string{"ID", "Subject", "Generation", "GroupsCheckedAt", "Version", "CreatedAt", "CreatedBy", "ChangedAt", "LastSignInAt"}
	until := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	u := &User{
		ID: "1", Name: "ann", DisplayName: "Ann", Kind: Local, Provider: "directory", Subject: secret, State: Active, Mappings: []string{"m1"}, Roles: []string{RoleViewer}, Limits: Limits{Nodes: []string{"edge-a"}},
		Password: secret, MustChange: true, PasswordUntil: &until, TOTP: &Factor{Secret: []byte(secret)}, Recovery: [][]byte{[]byte(secret)},
	}
	text := strings.Join(append(Changed{After: u}.Lines(), Changed{Before: u}.Lines()...), "\n")
	if strings.Contains(text, secret) || strings.Contains(text, "bmV2ZXI") {
		t.Errorf("a secret is in %s", text)
	}
	for f := range reflect.TypeFor[User]().Fields() {
		in, shown := said[f.Name]
		switch {
		case shown && !strings.Contains(text, in):
			t.Errorf("%s is not in %s", f.Name, text)
		case !shown && !contains(never, f.Name) && !contains(silent, f.Name):
			t.Errorf("nobody decided whether records have %s", f.Name)
		}
	}
	gone := &User{ID: "1", Kind: Provider}
	in := *gone
	in.GroupsCheckedAt = &until
	if l := strings.Join(Changed{Before: &in, After: gone}.Lines(), "\n"); l != "access: confirmed -> withdrawn" {
		t.Error(l)
	}
	if l := strings.Join(ChangedMapping{Before: &Mapping{Provider: "corp", Group: "ops", Roles: []string{RoleViewer}}}.Lines(), "\n"); l != "provider: corp -> unset\ngroup: ops -> unset\nroles: viewer -> unset" {
		t.Error(l)
	}
	role := &Role{Name: "quality", Permissions: []access.Permission{access.ViewCalls}}
	if l := strings.Join(ChangedRole{After: role}.Lines(), "\n"); l != "name: unset -> quality\npermissions: unset -> calls.view" {
		t.Error(l)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
