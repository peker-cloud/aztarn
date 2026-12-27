// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Requirements: 005/FR-017a
func TestVersionSaysWhereTheSourceIs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "collector.yaml")
	if err := os.WriteFile(file, []byte("storage: {backend: memory}\nserver: {source_url: 'https://git.example.com/aztarn'}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, "en", "version", "--config", file)
	if code != ExitOK || errOut != "" || !strings.HasPrefix(out, "aztarn "+version+"\n") || !strings.Contains(out, "https://git.example.com/aztarn\n") || !strings.Contains(out, "AGPL-3.0-or-later") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	code, out, errOut = run(t, "es", "version", "--config", file+".none")
	if code != ExitOK || !strings.Contains(errOut, file) || !strings.Contains(out, "https://github.com/peker-cloud/aztarn") {
		t.Errorf("without a configuration: %d %q %q", code, out, errOut)
	}
	if code, _, _ := run(t, "en", "version", "--none"); code != ExitUsage {
		t.Errorf("another flag: %d", code)
	}
}
