// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

func run(t *testing.T, lang string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &errb, Loc: i18n.For(lang)}
	code := Main(context.Background(), env, args)
	return code, out.String(), errb.String()
}

func TestVersionAndHelp(t *testing.T) {
	code, out, _ := run(t, "en", "--version")
	if code != 0 || !strings.Contains(out, version) {
		t.Errorf("--version: code %d, out %q", code, out)
	}
	code, out, _ = run(t, "es", "--help")
	if code != 0 || out == "" {
		t.Errorf("--help: code %d, out %q", code, out)
	}
	if _, en, _ := run(t, "en", "--help"); en == out {
		t.Error("help text is not localized")
	}
}

func TestUnknownCommandPrintsCodeInEnglish(t *testing.T) {
	code, _, errOut := run(t, "es", "nope")
	if code != ExitUsage {
		t.Errorf("exit %d, want %d", code, ExitUsage)
	}
	if !strings.HasPrefix(errOut, "AZ-2101: ") || !strings.Contains(errOut, "nope") {
		t.Errorf("stderr %q", errOut)
	}
}

func TestRegisteredCommandRunsWithItsExitCode(t *testing.T) {
	Register(Command{Name: "zz-test", Short: i18n.Key("cli.flag.help"), Run: func(_ context.Context, env *Env, args []string) int {
		fs := NewFlagSet(env, "zz-test", "cli.usage")
		n := fs.Int("n", 0, "")
		if code, ok := ParseFlags(env, fs, args); !ok {
			return code
		}
		return *n
	}})
	if code, _, _ := run(t, "en", "zz-test", "-n", "7"); code != 7 {
		t.Errorf("exit %d, want 7", code)
	}
	code, _, errOut := run(t, "en", "zz-test", "-bad")
	if code != ExitUsage || !strings.HasPrefix(errOut, "AZ-2100: ") {
		t.Errorf("bad flag: exit %d, stderr %q", code, errOut)
	}
	if code, out, _ := run(t, "en", "zz-test", "-h"); code != 0 || out == "" {
		t.Errorf("-h: exit %d, out %q", code, out)
	}
}
