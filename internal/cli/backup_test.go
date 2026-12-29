// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// installation writes the configuration of a host with local storage.
func installation(t *testing.T) (dir, conf string) {
	t.Helper()
	dir = t.TempDir()
	conf = filepath.Join(dir, "collector.yaml")
	put(t, conf, fmt.Sprintf("state: {dir: %q}\nadmin: {socket: %q}\nhep: {sources: [{name: gw-a, addresses: [192.0.2.0/24], key_file: %q}]}\nstorage: {backend: sqlite, sqlite: {dir: %q}, disk: {max_bytes: 1GiB}}\n",
		filepath.Join(dir, "state"), filepath.Join(dir, "c.sock"), filepath.Join(dir, "hep.key"), filepath.Join(dir, "data")))
	return dir, conf
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func populated(t *testing.T) (dir, conf string) {
	t.Helper()
	dir, conf = installation(t)
	put(t, filepath.Join(dir, "state", "nodes.json"), "{}")
	put(t, filepath.Join(dir, "hep.key"), "a shared key")
	c, err := config.Load(conf)
	if err != nil {
		t.Fatal(err)
	}
	s, err := sqlite.Open(t.Context(), sqlite.FromConfig(func() *config.Config { return c }, clock.Real(), metrics.New()), sqlite.StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, conf
}

// answer replaces the terminal of the operator.
func answer(t *testing.T, password, line string) {
	old := operator
	t.Cleanup(func() { operator = old })
	operator = console{
		terminal: func() bool { return password != "" || line != "" },
		password: func() (string, error) { return password, nil },
		line:     func() (string, error) { return line + "\n", nil },
	}
}

// want runs a command and checks its exit code and a part of its output.
func want(t *testing.T, exit int, text, lang string, args ...string) string {
	t.Helper()
	code, out, errOut := run(t, lang, args...)
	if all := out + errOut; code != exit || !strings.Contains(all, text) {
		t.Errorf("%q: exit %d, want %d with %q:\n%s", args, code, exit, text, all)
	}
	return out + errOut
}

// Requirements: 003/FR-023
func TestBackupCommand(t *testing.T) {
	answer(t, "", "")
	dir, conf := populated(t)
	file := filepath.Join(dir, "a.tar.zst")
	out := want(t, ExitOK, "hep.sources.gw-a.key_file: "+filepath.Join(dir, "hep.key"), "en", "backup", "--config", conf, "--out", file)
	for _, s := range []string{"not encrypted", "private key of the internal certification authority", "hashes of the enrollment tokens", "hashes of passwords, and the secrets of the second factors", "does not hold the stored calls"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing in %s", s, out)
		}
	}
	if strings.Contains(out, "phone numbers") || strings.Contains(out, "a shared key") {
		t.Errorf("output %s", out)
	}
	want(t, CollectorExitRuntime, "AZ-1240", "en", "backup", "--config", conf, "--out", file)
	out = want(t, ExitOK, "números de teléfono", "es", "backup", "--config", conf, "--with-calls", "--with-secrets", "--out", file+"2")
	if strings.Contains(out, "hep.key") {
		t.Errorf("left out with --with-secrets: %s", out)
	}
	code, stdout, errOut := run(t, "en", "backup", "--config", conf, "--out", "-")
	if code != ExitOK || !strings.HasPrefix(stdout, "\x28\xb5\x2f\xfd") || !strings.Contains(errOut, "Backup written") || strings.Contains(stdout, "Backup written") {
		t.Errorf("to a pipe: %d %s", code, errOut)
	}

	for _, args := range []string{
		"", "--out x y", "--out x --recipient a --passphrase-file b", "--out x --recipient AGE-SECRET-KEY-1ABC", "--out x --passphrase secret",
		"--out x --passphrase-file " + filepath.Join(dir, "missing"),
	} {
		out := want(t, ExitUsage, "", "en", append([]string{"backup", "--config", conf}, strings.Fields(args)...)...)
		if out == "" || strings.Contains(out, "SECRET-KEY") {
			t.Errorf("%s: %q", args, out)
		}
	}
	want(t, CollectorExitConfig, "AZ-", "en", "backup", "--config", filepath.Join(dir, "missing.yaml"), "--out", file+"3")
}

// Requirements: 003/FR-023, 003/FR-033
func TestRestoreCommand(t *testing.T) {
	answer(t, "", "")
	dir, conf := populated(t)
	const phrase = "correct-horse-battery"
	secret, wrong := filepath.Join(dir, "phrase"), filepath.Join(dir, "wrong")
	put(t, secret, phrase+"\n")
	put(t, wrong, "another\n")
	file := filepath.Join(dir, "a.tar.zst.age")
	out := want(t, ExitOK, "Backup written", "en", "backup", "--config", conf, "--out", file, "--passphrase-file", secret)
	if strings.Contains(out, "Warning") || strings.Contains(out, phrase) {
		t.Errorf("output: %s", out)
	}

	target, tconf := installation(t)
	restore := func(args ...string) []string {
		return append([]string{"restore", "--config", tconf, "--in", file}, args...)
	}
	want(t, RestoreExitDamaged, "it is encrypted", "en", restore()...)
	want(t, RestoreExitDamaged, "AZ-1242", "en", restore("--passphrase-file", wrong)...)
	want(t, ExitOK, "is complete", "en", restore("--passphrase-file", secret, "--verify-only")...)
	if l, _ := os.ReadDir(target); len(l) != 1 {
		t.Errorf("--verify-only wrote %v", l)
	}
	answer(t, phrase, "") // typed
	out = want(t, ExitOK, "hep.sources.gw-a.key_file", "en", restore()...)
	if strings.Contains(out, phrase) {
		t.Errorf("output: %s", out)
	}

	want(t, RestoreExitNotEmpty, "AZ-1241", "en", restore("--passphrase-file", secret)...)
	answer(t, "", "")
	want(t, CollectorExitRuntime, "--yes", "en", restore("--passphrase-file", secret, "--replace")...)
	answer(t, "", "another-host")
	want(t, CollectorExitRuntime, "No se cambió nada", "es", restore("--passphrase-file", secret, "--replace")...)
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	answer(t, "", host)
	want(t, ExitOK, "audit-replaced-", "en", restore("--passphrase-file", secret, "--replace")...)
	answer(t, "", "")
	want(t, ExitOK, "Restaurado", "es", restore("--passphrase-file", secret, "--replace", "--yes")...)

	put(t, filepath.Join(target, "collector.yaml"), "storage: {backend: memory}\nstate: {dir: "+filepath.ToSlash(target)+"/m}\n")
	want(t, CollectorExitRuntime, "storage.backend sqlite", "en", restore("--passphrase-file", secret)...)
	for _, args := range []string{"", "--in " + file + " x", "--in x --identity-file a --passphrase-file b", "--in " + file + " --identity-file " + secret} {
		if out := want(t, ExitUsage, "", "en", append([]string{"restore"}, strings.Fields(args)...)...); out == "" || strings.Contains(out, phrase) {
			t.Errorf("%s: %q", args, out)
		}
	}
	want(t, CollectorExitRuntime, "missing", "en", "restore", "--in", filepath.Join(dir, "missing"))
}

// Requirements: 003/FR-023
func TestBackupForRecipient(t *testing.T) {
	answer(t, "", "")
	dir, conf := populated(t)
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "key.txt")
	put(t, key, "# comment\n"+id.String()+"\n")
	file := filepath.Join(dir, "a.age")
	want(t, ExitOK, "Backup written", "en", "backup", "--config", conf, "--out", file, "--recipient", id.Recipient().String())
	// The host is lost with its configuration: the one of the backup returns.
	for _, n := range []string{"state", "data", "collector.yaml"} {
		if err := os.RemoveAll(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	want(t, ExitOK, "Restored", "en", "restore", "--config", conf, "--in", file, "--identity-file", key)
	if _, err := config.Load(conf); err != nil {
		t.Error(err)
	}
}

// Requirements: 004/FR-030, 004/FR-036, 005/FR-032
func TestRestoreNamesTheTokens(t *testing.T) {
	answer(t, "", "")
	dir, conf := populated(t)
	if err := os.Chmod(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	tokens := func() *access.Tokens {
		st, err := state.Open(filepath.Join(dir, "state"))
		if err != nil {
			t.Fatal(err)
		}
		tok, err := access.OpenTokens(st, func() int { return 9 }, clock.Real(), metrics.New())
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	var ids []string
	for _, n := range []string{"wallboard", "script"} {
		tok, _, err := tokens().Create(access.NewToken{Name: n}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tok.ID)
	}
	put(t, filepath.Join(dir, "state", "access", "access-2026-12-23-0001.jsonl"), "{}\n")
	file := filepath.Join(dir, "a.tar.zst")
	out := want(t, ExitOK, "hashes of the API tokens", "en", "backup", "--config", conf, "--out", file)
	if !strings.Contains(out, "access record") {
		t.Errorf("output: %s", out)
	}
	if _, _, err := tokens().Revoke(ids[1], state.Actor{User: "root"}, nil); err != nil {
		t.Fatal(err)
	}
	out = want(t, ExitOK, "access-replaced-", "en", "restore", "--config", conf, "--in", file, "--replace", "--yes")
	for _, s := range []string{"API tokens of the backup that are valid here: 1", ids[0] + "  wallboard", "stay revoked: 1", ids[1] + "  script"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q is missing in %s", s, out)
		}
	}
	if strings.Contains(out, "renew") {
		t.Errorf("output: %s", out)
	}
	// A server that does not know them.
	_, other := installation(t)
	out = want(t, ExitOK, "vencidos: 2", "es", "restore", "--config", other, "--in", file)
	if !strings.Contains(out, "aztarn collector api-token renew ID") || strings.Contains(out, "válidos aquí") || strings.Contains(out, "revocados") || strings.Contains(out, "access-replaced-") {
		t.Errorf("output: %s", out)
	}
}
