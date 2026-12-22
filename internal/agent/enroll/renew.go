// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/transport"
)

// Renewer renews the agent certificate at two thirds of its lifetime over
// the mutual-TLS session, with a new key pair (R-12). New connections use
// the current certificate through GetClientCertificate.
type Renewer struct {
	dir string
	ca  *x509.Certificate

	mu      sync.Mutex
	cur     *tls.Certificate
	pending *ecdsa.PrivateKey
}

// NewRenewer takes over the client certificate of cfg (from
// transport.LoadTLS) and the identity in dir.
func NewRenewer(dir string, cfg *tls.Config) (*Renewer, error) {
	if len(cfg.Certificates) != 1 {
		return nil, errors.New("enroll: renewal needs exactly one client certificate")
	}
	cert := cfg.Certificates[0]
	if cert.Leaf == nil {
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return nil, err
		}
		cert.Leaf = leaf
	}
	b, err := os.ReadFile(filepath.Join(dir, transport.CAFile))
	if err != nil {
		return nil, err
	}
	ca, err := firstCert(b)
	if err != nil {
		return nil, err
	}
	r := &Renewer{dir: dir, ca: ca, cur: &cert}
	cfg.Certificates = nil
	cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.cur, nil
	}
	return r, nil
}

// RenewAt returns when renewal is due: two thirds into the lifetime.
func RenewAt(leaf *x509.Certificate) time.Time {
	life := leaf.NotAfter.Sub(leaf.NotBefore)
	return leaf.NotBefore.Add(life * 2 / 3)
}

// Due reports whether a renewal should be requested now.
func (r *Renewer) Due(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pending == nil && !now.Before(RenewAt(r.cur.Leaf))
}

// Request returns a certificate request for a new key pair.
func (r *Renewer) Request() ([]byte, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	name := r.cur.Leaf.Subject.CommonName
	r.mu.Unlock()
	csr, err := CSR(key, name)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.pending = key
	r.mu.Unlock()
	return csr, nil
}

// Abort forgets a request that got no answer (the connection ended): the
// next session asks again.
func (r *Renewer) Abort() {
	r.mu.Lock()
	r.pending = nil
	r.mu.Unlock()
}

// Complete checks the renewed certificate, writes the new identity and
// uses it for the next connections.
func (r *Renewer) Complete(der []byte) error {
	r.mu.Lock()
	key := r.pending
	r.pending = nil
	node := r.cur.Leaf.Subject.CommonName
	r.mu.Unlock()
	if key == nil {
		return errors.New("enroll: renewal answer without a request")
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	if err := checkCert(cert, &key.PublicKey, r.ca); err != nil {
		return err
	}
	if cert.Subject.CommonName != node {
		return errors.New("enroll: renewed certificate names another node")
	}
	chain, err := readChain(filepath.Join(r.dir, transport.CAFile))
	if err != nil {
		return err
	}
	if err := Write(r.dir, &Credentials{NodeID: node, Cert: der, CAChain: chain, Key: key}); err != nil {
		return err
	}
	r.mu.Lock()
	r.cur = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}
	r.mu.Unlock()
	return nil
}

// Current returns the certificate in use.
func (r *Renewer) Current() *x509.Certificate {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur.Leaf
}

func firstCert(pemBytes []byte) (*x509.Certificate, error) {
	chain, err := parseChain(pemBytes)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(chain[0])
}

func readChain(path string) ([][]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseChain(b)
}
