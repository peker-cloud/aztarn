// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pki

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

type memStore map[string][]byte

func (m memStore) ReadSecret(name string) ([]byte, error) {
	if b, ok := m[name]; ok {
		return b, nil
	}
	return nil, os.ErrNotExist
}

func (m memStore) WriteSecret(name string, b []byte) error {
	m[name] = append([]byte(nil), b...)
	return nil
}

func now() time.Time { return t0 }

func csr(t *testing.T, key any) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "host"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// Requirements: 002/FR-001, 002/FR-025
func TestCreateAndReload(t *testing.T) {
	st := memStore{}
	a, err := Load(st, []string{"collector.example.com", "192.0.2.1"}, 90*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	ca := a.CA()
	k, ok := ca.PublicKey.(*ecdsa.PublicKey)
	if !ok || k.Curve != elliptic.P256() || !ca.IsCA || ca.Subject.CommonName != CASubject {
		t.Fatalf("CA %+v", ca.Subject)
	}
	if got := ca.NotAfter.Sub(t0); got < CAValidity-time.Hour || got > CAValidity+time.Hour {
		t.Errorf("CA validity %v", got)
	}
	srv := a.ServerCertificate()
	if len(srv.Certificate) != 2 || !slices.Equal(srv.Leaf.DNSNames, []string{"collector.example.com"}) || len(srv.Leaf.IPAddresses) != 1 {
		t.Errorf("server certificate %v %v", srv.Leaf.DNSNames, srv.Leaf.IPAddresses)
	}
	if _, err := srv.Leaf.Verify(x509.VerifyOptions{Roots: a.Pool(), DNSName: "collector.example.com", CurrentTime: t0}); err != nil {
		t.Error(err)
	}
	// The pin is the one the 001 agent computes.
	if a.Pin() != enroll.Pin(ca) {
		t.Error("pin")
	}
	// A second start keeps the CA and the server certificate.
	b, err := Load(st, []string{"192.0.2.1", "collector.example.com"}, 90*24*time.Hour, now)
	if err != nil || !b.CA().Equal(ca) || !b.ServerCertificate().Leaf.Equal(srv.Leaf) {
		t.Fatalf("reload: %v", err)
	}
	// New names reissue the server certificate under the same CA.
	c, err := Load(st, []string{"collector.example.org"}, 90*24*time.Hour, now)
	if err != nil || !c.CA().Equal(ca) || c.ServerCertificate().Leaf.Equal(srv.Leaf) {
		t.Fatalf("new names: %v", err)
	}
}

// Requirements: 002/FR-025
func TestInconsistentCA(t *testing.T) {
	st := memStore{}
	if _, err := Load(st, nil, time.Hour, now); err != nil {
		t.Fatal(err)
	}
	other := memStore{}
	if _, err := Load(other, nil, time.Hour, now); err != nil {
		t.Fatal(err)
	}
	st[CAKeyFile] = other[CAKeyFile]
	if _, err := Load(st, nil, time.Hour, now); !errcode.Is(err, errcode.CollectorCA) {
		t.Errorf("mismatched key: %v", err)
	}
	delete(st, CAKeyFile)
	if _, err := Load(st, nil, time.Hour, now); !errcode.Is(err, errcode.CollectorCA) {
		t.Errorf("certificate without key: %v", err)
	}
}

// Requirements: 002/FR-001, 002/FR-025
func TestIssue(t *testing.T) {
	a, err := Load(memStore{}, []string{"collector.example.com"}, 90*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c1, err := a.Issue(csr(t, ek), "edge-1")
	if err != nil {
		t.Fatal(err)
	}
	if c1.Subject.CommonName != "edge-1" || c1.SerialNumber.BitLen() < 120 || c1.SerialNumber.BitLen() > 128 {
		t.Errorf("subject %s serial bits %d", c1.Subject.CommonName, c1.SerialNumber.BitLen())
	}
	if d := c1.NotAfter.Sub(t0); d != 90*24*time.Hour {
		t.Errorf("validity %v", d)
	}
	if _, err := c1.Verify(x509.VerifyOptions{Roots: a.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, CurrentTime: t0}); err != nil {
		t.Error(err)
	}
	// Renewal: same node, new serial; validity follows the setting.
	a.SetValidity(24 * time.Hour)
	c2, err := a.Issue(csr(t, ek), "edge-1")
	if err != nil || c2.Subject.CommonName != "edge-1" || c2.SerialNumber.Cmp(c1.SerialNumber) == 0 || c2.NotAfter.Sub(t0) != 24*time.Hour {
		t.Errorf("renewal %v", err)
	}
	_, edk, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := a.Issue(csr(t, edk), "edge-2"); err != nil {
		t.Errorf("Ed25519: %v", err)
	}
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	bad := csr(t, ek)
	bad[len(bad)-5] ^= 0xff // signature broken
	for name, der := range map[string][]byte{"P-384": csr(t, p384), "RSA": csr(t, rk), "signature": bad, "garbage": []byte("x")} {
		if _, err := a.Issue(der, "edge-3"); !errors.Is(err, ErrCSR) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

// Requirements: 002/FR-025
func TestVerifyAgentRevoked(t *testing.T) {
	a, _ := Load(memStore{}, nil, time.Hour, now)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c, _ := a.Issue(csr(t, ek), "edge-1")
	if err := VerifyAgent(c, func(string) bool { return false }); err != nil {
		t.Error(err)
	}
	if err := VerifyAgent(c, func(n string) bool { return n == "edge-1" }); err == nil {
		t.Error("revoked node accepted")
	}
	if Serial(c) == "" {
		t.Error("serial")
	}
}
