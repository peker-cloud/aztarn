// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pki generates a throwaway certificate authority and leaf
// certificates in memory for tests: nothing is written to disk and nothing
// is reused between test runs. Keys are ECDSA P-256 and connections use
// TLS 1.3 with mutual authentication, as the agent protocol does.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// CA is an in-memory certificate authority.
type CA struct {
	Cert   *x509.Certificate
	Key    *ecdsa.PrivateKey
	Pool   *x509.CertPool
	serial atomic.Int64
}

// New returns a new CA valid for one day around now.
func New(t testing.TB) *CA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "aztarn test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	ca := &CA{Cert: cert, Key: key, Pool: x509.NewCertPool()}
	ca.Pool.AddCert(cert)
	ca.serial.Store(1)
	return ca
}

func (ca *CA) issue(t testing.TB, cn string, usage x509.ExtKeyUsage, names []string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(ca.serial.Add(1)),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.Key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// Server issues a server certificate for the given DNS names or IP
// addresses (default: localhost, 127.0.0.1 and ::1).
func (ca *CA) Server(t testing.TB, names ...string) tls.Certificate {
	if len(names) == 0 {
		names = []string{"localhost", "127.0.0.1", "::1"}
	}
	return ca.issue(t, names[0], x509.ExtKeyUsageServerAuth, names)
}

// Client issues a client certificate with the given common name.
func (ca *CA) Client(t testing.TB, cn string) tls.Certificate {
	return ca.issue(t, cn, x509.ExtKeyUsageClientAuth, nil)
}

// ServerConfig returns a TLS 1.3 server configuration that requires a
// client certificate signed by this CA.
func (ca *CA) ServerConfig(cert tls.Certificate, alpn ...string) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    ca.Pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		NextProtos:   alpn,
	}
}

// ClientConfig returns a TLS 1.3 client configuration that trusts only this
// CA and presents cert.
func (ca *CA) ClientConfig(cert tls.Certificate, serverName string, alpn ...string) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      ca.Pool,
		ServerName:   serverName,
		NextProtos:   alpn,
	}
}

// SignCSR issues a client certificate for a certificate request, as the
// collector does at enrollment and renewal. The subject is cn and the
// certificate is valid from notBefore for lifetime.
func (ca *CA) SignCSR(t testing.TB, csrDER []byte, cn string, notBefore time.Time, lifetime time.Duration) []byte {
	t.Helper()
	der, err := ca.Sign(csrDER, cn, notBefore, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// Sign is SignCSR returning the error, for servers running outside the
// test goroutine.
func (ca *CA) Sign(csrDER []byte, cn string, notBefore time.Time, lifetime time.Duration) ([]byte, error) {
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(ca.serial.Add(1)),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    notBefore,
		NotAfter:     notBefore.Add(lifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	return x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, csr.PublicKey, ca.Key)
}
