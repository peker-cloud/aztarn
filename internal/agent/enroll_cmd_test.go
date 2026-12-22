// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// runEnroll runs the enroll command with a configuration whose identity
// directory is a temporary one (agent paths are Linux paths, so a file
// naming it would not validate on every OS).
func runEnroll(cfg *config.Config, collector, token string) (int, string, string) {
	var out, errb bytes.Buffer
	code := enrollCmd(context.Background(), &cli.Env{Stdout: &out, Stderr: &errb, Loc: i18n.For("en")}, cfg, collector, token)
	return code, out.String(), errb.String()
}

// Requirements: 001/FR-017
func TestEnrollCommand(t *testing.T) {
	srv := enrolltest.New(t)
	idDir := filepath.Join(t.TempDir(), "identity")
	cfg := config.Defaults()
	cfg.Identity.Dir = idDir
	tok := srv.Token(time.Now().Add(time.Hour)).Encode()

	code, out, errOut := runEnroll(cfg, srv.Addr, tok)
	if code != 0 || !strings.Contains(out, "00000000-0000-4000-8000-") {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !enroll.Exists(idDir) {
		t.Fatal("no identity written")
	}
	if strings.Contains(out+errOut, tok) {
		t.Fatal("the token was printed")
	}
	code, _, errOut = runEnroll(cfg, srv.Addr, tok)
	if code != cli.AgentExitEnroll || !strings.Contains(errOut, "AZ-1011") {
		t.Fatalf("reused token: exit %d: %s", code, errOut)
	}
	code, _, _ = runEnroll(cfg, srv.Addr, "not-a-token")
	if code != cli.AgentExitEnroll {
		t.Fatalf("malformed token: exit %d", code)
	}
}

// Enrollment during run when enrollment.token is set and no identity
// exists; nothing happens once an identity exists.
//
// Requirements: 001/FR-017
func TestEnrollUntilDone(t *testing.T) {
	srv := enrolltest.New(t)
	cfg := config.Defaults()
	cfg.Identity.Dir = filepath.Join(t.TempDir(), "id")
	cfg.Enrollment.Token = srv.Token(time.Now().Add(time.Hour)).Encode()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := EnrollUntilDone(ctx, cfg, log, &enroll.Client{Hostname: "n"}); err != nil {
		t.Fatal(err)
	}
	if !enroll.Exists(cfg.Identity.Dir) {
		t.Fatal("no identity")
	}
	// The token is used now; with an identity present it is not sent again.
	if err := EnrollUntilDone(ctx, cfg, log, &enroll.Client{Hostname: "n"}); err != nil {
		t.Fatal(err)
	}
	var n int
	srv.Snapshot(func(s *enrolltest.Server) { n = len(s.Enrolled) })
	if n != 1 {
		t.Fatalf("%d enrollments", n)
	}
}
