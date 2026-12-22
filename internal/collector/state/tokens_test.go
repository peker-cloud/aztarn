// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

type clk struct{ t time.Time }

func (c *clk) now() time.Time { return c.t }

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

var root = Actor{UID: 0, User: "root"}

func ok(string) func(TokenRecord) (string, error) { //nolint:unparam // reads as a call at use sites
	return func(TokenRecord) (string, error) { return "edge-1", nil }
}

// Requirements: 002/FR-025
func TestTokenSecretNotStored(t *testing.T) {
	st := newStore(t)
	c := &clk{t0}
	tk := NewTokens(st, c.now)
	r, secret, err := tk.Create("edge-1", 24*time.Hour, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.ID) != TokenIDLen || len(secret) != TokenSecretLen || !r.ExpiresAt.Equal(t0.Add(24*time.Hour)) {
		t.Fatalf("record %+v", r)
	}
	sum := sha256.Sum256(secret)
	if !bytes.Equal(r.SecretSHA256, sum[:]) {
		t.Error("hash")
	}
	raw, _ := os.ReadFile(filepath.Join(st.Dir(), fileTokens))
	if bytes.Contains(raw, secret) || bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(secret))) {
		t.Error("secret stored")
	}
	// The printed token decodes with the 001 agent and carries the pin.
	pin := sha256.Sum256([]byte("ca spki"))
	printed := (&enroll.Token{ID: r.ID, Secret: secret, Pin: pin, Address: "collector.example.com:9060"}).Encode()
	got, err := enroll.DecodeToken(printed)
	if err != nil || got.Pin != pin || !bytes.Equal(got.ID, r.ID) || !bytes.Equal(got.Secret, secret) {
		t.Errorf("decode: %v", err)
	}
}

// Requirements: 002/FR-025
func TestTokenAuditRefusal(t *testing.T) {
	tk := NewTokens(newStore(t), (&clk{t0}).now)
	if _, _, err := tk.CreateAudited("", time.Hour, root, func(TokenRecord) error { return errors.New("audit full") }); err == nil {
		t.Fatal("token created without its audit record")
	}
	if all, _ := tk.List(); len(all) != 0 {
		t.Errorf("%d tokens stored", len(all))
	}
}

// Requirements: 002/FR-025
func TestTokenTTLBounds(t *testing.T) {
	tk := NewTokens(newStore(t), (&clk{t0}).now)
	for _, ttl := range []time.Duration{59 * time.Second, 31 * 24 * time.Hour} {
		if _, _, err := tk.Create("", ttl, root); !errors.Is(err, ErrTokenTTL) {
			t.Errorf("%v: %v", ttl, err)
		}
	}
	for _, ttl := range []time.Duration{time.Minute, 30 * 24 * time.Hour} {
		if _, _, err := tk.Create("", ttl, root); err != nil {
			t.Errorf("%v: %v", ttl, err)
		}
	}
	if _, _, err := tk.Create("Bad Name", time.Hour, root); err == nil {
		t.Error("invalid node name accepted")
	}
}

// Requirements: 002/FR-025
func TestTokenUse(t *testing.T) {
	c := &clk{t0}
	tk := NewTokens(newStore(t), c.now)
	r, secret, _ := tk.Create("", time.Hour, root)
	if _, err := tk.Use([]byte("0123456789abcdef"), secret, ok("")); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("unknown: %v", err)
	}
	wrong := bytes.Clone(secret)
	wrong[0] ^= 1
	if _, err := tk.Use(r.ID, wrong, ok("")); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("wrong secret: %v", err)
	}
	// A failing issue (an invalid CSR) leaves the token unused.
	if _, err := tk.Use(r.ID, secret, func(TokenRecord) (string, error) { return "", errors.New("bad csr") }); err == nil {
		t.Error("issue error lost")
	}
	used, err := tk.Use(r.ID, secret, ok(""))
	if err != nil || used.NodeID != "edge-1" || used.UsedAt == nil {
		t.Fatalf("use: %v %+v", err, used)
	}
	if _, err := tk.Use(r.ID, secret, ok("")); !errors.Is(err, ErrTokenUsed) {
		t.Errorf("reuse: %v", err)
	}
	r2, s2, _ := tk.Create("", time.Hour, root)
	c.t = t0.Add(time.Hour)
	if _, err := tk.Use(r2.ID, s2, ok("")); !errors.Is(err, ErrTokenExpired) {
		t.Errorf("expired: %v", err)
	}
}

// Requirements: 002/FR-025
func TestTokenConcurrentUse(t *testing.T) {
	tk := NewTokens(newStore(t), (&clk{t0}).now)
	r, secret, _ := tk.Create("", time.Hour, root)
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if _, err := tk.Use(r.ID, secret, ok("")); err == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Errorf("%d uses succeeded", wins.Load())
	}
}

// Requirements: 002/FR-025
func TestTokenLimitAndCleanup(t *testing.T) {
	c := &clk{t0}
	tk := NewTokens(newStore(t), c.now)
	var first TokenRecord
	for i := range MaxUnusedTokens {
		r, _, err := tk.Create("", time.Hour, root)
		if err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
		if i == 0 {
			first = r
		}
	}
	if _, _, err := tk.Create("", time.Hour, root); !errcode.Is(err, errcode.CollectorTokenLimit) {
		t.Fatalf("1001st token: %v", err)
	}
	// Expired tokens no longer count, and are removed 30 days later.
	c.t = t0.Add(2 * time.Hour)
	if _, _, err := tk.Create("", time.Hour, root); err != nil {
		t.Fatal(err)
	}
	if n, _ := tk.Cleanup(); n != 0 {
		t.Errorf("removed %d before the retention", n)
	}
	c.t = t0.Add(time.Hour + TokenRetention)
	n, err := tk.Cleanup()
	all, _ := tk.List()
	if err != nil || n != MaxUnusedTokens || len(all) != 1 || bytes.Equal(all[0].ID, first.ID) {
		t.Errorf("cleanup removed %d, %d left: %v", n, len(all), err)
	}
}
