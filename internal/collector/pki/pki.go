// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Files of the state store (research R-05).
const (
	CAKeyFile      = "ca.key"
	CACertFile     = "ca.crt"
	ServerKeyFile  = "server.key"
	ServerCertFile = "server.crt"
)

// Validity of the CA and of the server certificate (R-04).
const (
	CAValidity     = 10 * 365 * 24 * time.Hour
	ServerValidity = 365 * 24 * time.Hour
	// ServerRenewBefore reissues the server certificate this long before
	// it expires, at startup.
	ServerRenewBefore = 30 * 24 * time.Hour
	// ClockSkew backdates certificates so a node with a slightly late
	// clock accepts them.
	ClockSkew = 5 * time.Minute
)

// CASubject is the CA's common name.
const CASubject = "Aztarn collector CA"

// ErrCSR is a CSR that does not verify or carries a refused key type
// (contracts/collector-session.md, AZ-1022 on the wire).
var ErrCSR = errors.New("pki: invalid certificate request")

// Secrets is the part of the state store the authority uses.
type Secrets interface {
	ReadSecret(name string) ([]byte, error)
	WriteSecret(name string, data []byte) error
}

// Authority is the internal CA (R-04).
type Authority struct {
	mu       sync.RWMutex
	ca       *x509.Certificate
	caKey    crypto.Signer
	server   tls.Certificate
	validity time.Duration
	now      func() time.Time
}

// Load reads the CA and the server certificate from the store, creating
// the CA at first start and (re)issuing the server certificate when it is
// missing, about to expire or names other hosts than serverNames. A CA
// file without its key, or a key that does not match, is AZ-1102.
func Load(st Secrets, serverNames []string, validity time.Duration, now func() time.Time) (*Authority, error) {
	a := &Authority{validity: validity, now: now}
	keyPEM, kerr := st.ReadSecret(CAKeyFile)
	certPEM, cerr := st.ReadSecret(CACertFile)
	switch {
	case errors.Is(kerr, os.ErrNotExist) && errors.Is(cerr, os.ErrNotExist):
		if err := a.createCA(st); err != nil {
			return nil, errcode.Wrap(errcode.CollectorCA, err)
		}
	case kerr != nil || cerr != nil:
		return nil, errcode.Wrap(errcode.CollectorCA, errors.Join(kerr, cerr))
	default:
		if err := a.parseCA(keyPEM, certPEM); err != nil {
			return nil, errcode.Wrap(errcode.CollectorCA, err)
		}
	}
	if err := a.loadServer(st, serverNames); err != nil {
		return nil, errcode.Wrap(errcode.CollectorCA, err)
	}
	return a, nil
}

func (a *Authority) createCA(st Secrets) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := a.now()
	tmpl := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: CASubject},
		NotBefore: now.Add(-ClockSkew), NotAfter: now.Add(CAValidity),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyPEM, err := encodeKey(key)
	if err != nil {
		return err
	}
	// The key is written first: a CA certificate without its key is the
	// inconsistent state Load refuses.
	if err := st.WriteSecret(CAKeyFile, keyPEM); err != nil {
		return err
	}
	if err := st.WriteSecret(CACertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return err
	}
	a.ca, _ = x509.ParseCertificate(der)
	a.caKey = key
	return nil
}

func (a *Authority) parseCA(keyPEM, certPEM []byte) error {
	cert, err := parseCert(certPEM)
	if err != nil {
		return fmt.Errorf("%s: %w", CACertFile, err)
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		return fmt.Errorf("%s: %w", CAKeyFile, err)
	}
	if !samePublic(key.Public(), cert.PublicKey) {
		return fmt.Errorf("%s does not match %s", CAKeyFile, CACertFile)
	}
	if !cert.IsCA {
		return fmt.Errorf("%s is not a CA certificate", CACertFile)
	}
	a.ca, a.caKey = cert, key
	return nil
}

func (a *Authority) loadServer(st Secrets, names []string) error {
	keyPEM, kerr := st.ReadSecret(ServerKeyFile)
	certPEM, cerr := st.ReadSecret(ServerCertFile)
	if kerr == nil && cerr == nil {
		cert, err := parseCert(certPEM)
		key, kerr2 := parseKey(keyPEM)
		if err == nil && kerr2 == nil && samePublic(key.Public(), cert.PublicKey) &&
			cert.CheckSignatureFrom(a.ca) == nil && a.now().Add(ServerRenewBefore).Before(cert.NotAfter) && sameNames(cert, names) {
			a.server = tls.Certificate{Certificate: [][]byte{cert.Raw, a.ca.Raw}, PrivateKey: key, Leaf: cert}
			return nil
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := a.now()
	tmpl := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: firstOr(names, "aztarn-collector")},
		NotBefore: now.Add(-ClockSkew), NotAfter: now.Add(ServerValidity),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.ca, &key.PublicKey, a.caKey)
	if err != nil {
		return err
	}
	kp, err := encodeKey(key)
	if err != nil {
		return err
	}
	if err := st.WriteSecret(ServerKeyFile, kp); err != nil {
		return err
	}
	if err := st.WriteSecret(ServerCertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return err
	}
	leaf, _ := x509.ParseCertificate(der)
	// The chain carries the CA: the agent matches it against its token pin.
	a.server = tls.Certificate{Certificate: [][]byte{der, a.ca.Raw}, PrivateKey: key, Leaf: leaf}
	return nil
}

// CA returns the CA certificate.
func (a *Authority) CA() *x509.Certificate { return a.ca }

// Pin is the SHA-256 of the CA's SubjectPublicKeyInfo, as in the 001
// enrollment token.
func (a *Authority) Pin() [sha256.Size]byte { return sha256.Sum256(a.ca.RawSubjectPublicKeyInfo) }

// ServerCertificate returns the server certificate with the CA in its chain.
func (a *Authority) ServerCertificate() tls.Certificate { return a.server }

// Pool returns a pool holding the CA, to verify agent certificates.
func (a *Authority) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.ca)
	return p
}

// SetValidity changes the validity of agent certificates issued from now
// on (agents.cert_validity, SIGHUP).
func (a *Authority) SetValidity(d time.Duration) {
	a.mu.Lock()
	a.validity = d
	a.mu.Unlock()
}

// CheckCSR parses a CSR and verifies its signature; the key must be
// ECDSA P-256 or Ed25519.
func CheckCSR(der []byte) (*x509.CertificateRequest, error) {
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCSR, err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCSR, err)
	}
	switch k := csr.PublicKey.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() {
			return nil, fmt.Errorf("%w: ECDSA curve %s", ErrCSR, k.Curve.Params().Name)
		}
	case ed25519.PublicKey:
	default:
		return nil, fmt.Errorf("%w: key type %T", ErrCSR, csr.PublicKey)
	}
	return csr, nil
}

// Issue signs an agent certificate for node from a CSR: a random 128-bit
// serial, CN = node ID, client authentication, valid for the configured
// validity. Renewal is the same call with the same node.
func (a *Authority) Issue(csrDER []byte, node string) (*x509.Certificate, error) {
	csr, err := CheckCSR(csrDER)
	if err != nil {
		return nil, err
	}
	a.mu.RLock()
	validity := a.validity
	a.mu.RUnlock()
	now := a.now()
	tmpl := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: node},
		NotBefore: now.Add(-ClockSkew), NotAfter: now.Add(validity),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.ca, csr.PublicKey, a.caKey)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// Serial returns a certificate serial as hex, as stored in nodes.json.
func Serial(c *x509.Certificate) string { return hex.EncodeToString(c.SerialNumber.Bytes()) }

// VerifyAgent checks a verified agent certificate chain: the leaf names a
// node in its CN and that node is not revoked. It runs at every handshake.
func VerifyAgent(leaf *x509.Certificate, revoked func(node string) bool) error {
	node := leaf.Subject.CommonName
	if node == "" {
		return errors.New("pki: agent certificate without a node ID")
	}
	if revoked(node) {
		return fmt.Errorf("pki: node %s is revoked", node)
	}
	return nil
}

func serial() *big.Int {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[0] &= 0x7f // positive
	if b[0] == 0 {
		b[0] = 1 // keep 128 bits of length
	}
	return new(big.Int).SetBytes(b)
}

func encodeKey(k crypto.Signer) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func parseKey(b []byte) (crypto.Signer, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("no PEM key")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	s, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("key cannot sign")
	}
	return s, nil
}

func parseCert(b []byte) (*x509.Certificate, error) {
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil, errors.New("no PEM certificate")
	}
	return x509.ParseCertificate(blk.Bytes)
}

func samePublic(a crypto.PublicKey, b any) bool {
	e, ok := a.(interface{ Equal(crypto.PublicKey) bool })
	return ok && e.Equal(b)
}

func sameNames(c *x509.Certificate, names []string) bool {
	var have []string
	have = append(have, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		have = append(have, ip.String())
	}
	want := make([]string, 0, len(names))
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			n = ip.String()
		}
		want = append(want, n)
	}
	slices.Sort(have)
	slices.Sort(want)
	return slices.Equal(have, want)
}

func firstOr(s []string, d string) string {
	if len(s) > 0 {
		return s[0]
	}
	return d
}
