// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 002/FR-031
func TestCollectorCheckConfig(t *testing.T) {
	td := filepath.Join("..", "..", "testdata", "collector")
	code, out, errOut := run(t, "en", "collector", "--check-config", "--config", filepath.Join(td, "valid.yaml"))
	if code != 0 || !strings.Contains(out, "is valid") || errOut != "" {
		t.Errorf("valid: %d %q %q", code, out, errOut)
	}
	code, _, errOut = run(t, "es", "collector", "--check-config", "--config", filepath.Join(td, "invalid.yaml"))
	if code != CollectorExitConfig {
		t.Errorf("invalid: exit %d", code)
	}
	for _, want := range []string{"AZ-1140: invalid configuration at agents.listen", "AZ-1141: configuration value out of range at agents.cert_validity", "hep.sources[1].addresses[0]", "log.level"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	if code, _, errOut := run(t, "en", "collector", "--check-config", "--config", filepath.Join(t.TempDir(), "missing.yaml")); code != CollectorExitConfig || !strings.HasPrefix(errOut, "AZ-1140") {
		t.Errorf("missing file: %d %q", code, errOut)
	}
}

// Requirements: 002/FR-025
func TestCollectorAdminExitCodes(t *testing.T) {
	saved := CollectorAdmin
	defer func() { CollectorAdmin = saved }()
	for _, tc := range []struct {
		code errcode.Code
		exit int
		args []string
	}{
		{errcode.CollectorAdminUnavailable, CollectorExitNotRunning, []string{"status"}},
		{errcode.CollectorAdminDenied, CollectorExitDenied, []string{"agent", "list"}},
		{errcode.CollectorTokenLimit, CollectorExitLimit, []string{"token", "create"}},
		{errcode.CollectorNodeUnknown, CollectorExitUnknown, []string{"agent", "revoke", "n1"}},
		{errcode.CollectorAuditUnwritable, CollectorExitAudit, []string{"agent", "revoke", "n1", "--socket", "/tmp/x.sock"}},
	} {
		var got AdminRequest
		CollectorAdmin = func(_ context.Context, _ string, req AdminRequest) ([]byte, error) {
			got = req
			return nil, errcode.New(tc.code, "x")
		}
		code, _, errOut := run(t, "en", append([]string{"collector"}, tc.args...)...)
		if code != tc.exit || !strings.HasPrefix(errOut, tc.code.ID()) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, errOut)
		}
		if tc.args[0] == "agent" && tc.args[1] == "revoke" && got.Node != "n1" {
			t.Errorf("revoke sent %+v", got)
		}
	}
	CollectorAdmin = func(context.Context, string, AdminRequest) ([]byte, error) { return []byte(`{"v":1}`), nil }
	if code, out, _ := run(t, "en", "collector", "status", "--json"); code != 0 || !strings.Contains(out, `{"v":1}`) {
		t.Errorf("status --json: %d %q", code, out)
	}
	if code, _, _ := run(t, "en", "collector", "status", "--json", "--diag"); code != ExitUsage {
		t.Errorf("--json --diag: exit %d", code)
	}
}
