// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

func client() *enroll.Client {
	return &enroll.Client{Hostname: "node-a.example.com", AgentVersion: "test"}
}

// Requirements: 001/FR-017
func TestTokenRoundTrip(t *testing.T) {
	tok := &enroll.Token{ID: []byte("id-1"), Secret: bytes.Repeat([]byte{7}, enroll.SecretLen), Address: "collector.example.com:9060"}
	tok.Pin[0] = 9
	got, err := enroll.DecodeToken(tok.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.ID, tok.ID) || !bytes.Equal(got.Secret, tok.Secret) || got.Pin != tok.Pin || got.Address != tok.Address {
		t.Fatalf("round trip: %+v", got)
	}
	if strings.Contains(got.String(), string(tok.Secret)) || strings.Contains(got.String(), "0707") {
		t.Fatal("String shows the secret")
	}
	for _, bad := range []string{"", "!!", tok.Encode()[:10], tok.Encode() + "AA"} {
		if _, err := enroll.DecodeToken(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Requirements: 001/FR-017
func TestEnroll(t *testing.T) {
	srv := enrolltest.New(t)
	dir := filepath.Join(t.TempDir(), "identity")
	cr, err := client().Enroll(context.Background(), "", srv.Token(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if err := enroll.Write(dir, cr); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
			t.Errorf("directory mode %v", st.Mode().Perm())
		}
		for _, n := range []string{transport.KeyFile, transport.CertFile, transport.CAFile} {
			if st, err := os.Stat(filepath.Join(dir, n)); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("%s: mode %v, %v", n, st.Mode().Perm(), err)
			}
		}
		if err := enroll.CheckPerms(dir); err != nil {
			t.Fatal(err)
		}
		os.Chmod(filepath.Join(dir, transport.KeyFile), 0o644)
		if err := enroll.CheckPerms(dir); !errcode.Is(err, errcode.AgentCredentialsPerms) {
			t.Fatalf("unsafe mode: %v", err)
		}
		os.Chmod(filepath.Join(dir, transport.KeyFile), 0o600)
	}
	// No temporary files are left behind.
	ents, _ := os.ReadDir(dir)
	if len(ents) != 3 {
		t.Fatalf("identity directory holds %d entries", len(ents))
	}
	// The files load as a session identity naming the node.
	_, node, err := transport.LoadTLS(dir, "collector.example.com")
	if err != nil || node != cr.NodeID {
		t.Fatalf("LoadTLS: %q %v", node, err)
	}
}

// Requirements: 001/FR-017
func TestEnrollRefusals(t *testing.T) {
	srv := enrolltest.New(t)
	ctx := context.Background()

	expired := srv.Token(time.Now().Add(-time.Second))
	if _, err := client().Enroll(ctx, "", expired); !errcode.Is(err, errcode.AgentTokenExpired) {
		t.Errorf("expired: %v", err)
	}
	used := srv.Token(time.Now().Add(time.Hour))
	if _, err := client().Enroll(ctx, "", used); err != nil {
		t.Fatal(err)
	}
	if _, err := client().Enroll(ctx, "", used); !errcode.Is(err, errcode.AgentTokenUsed) {
		t.Errorf("used: %v", err)
	}
	unknown := srv.Token(time.Now().Add(time.Hour))
	unknown.Secret = bytes.Repeat([]byte{1}, enroll.SecretLen)
	if _, err := client().Enroll(ctx, "", unknown); !errcode.Is(err, errcode.AgentTokenUnknown) {
		t.Errorf("unknown: %v", err)
	}
	other := srv.Token(time.Now().Add(time.Hour))
	other.Pin = enroll.Pin(pki.New(t).Cert)
	if _, err := client().Enroll(ctx, "", other); !errcode.Is(err, errcode.AgentCAPinMismatch) {
		t.Errorf("pin mismatch: %v", err)
	}
	// Each of these is a token error, retried no faster than once a minute.
	for _, err := range []error{
		errcode.New(errcode.AgentTokenExpired), errcode.New(errcode.AgentTokenUsed),
		errcode.New(errcode.AgentTokenUnknown), errcode.New(errcode.AgentCAPinMismatch),
	} {
		if d := enroll.RetryAfter(err, time.Second); d < time.Minute {
			t.Errorf("%v: retry after %v", err, d)
		}
	}
	if d := enroll.RetryAfter(context.DeadlineExceeded, 2*time.Second); d != 2*time.Second {
		t.Errorf("network error: retry after %v", d)
	}
}
