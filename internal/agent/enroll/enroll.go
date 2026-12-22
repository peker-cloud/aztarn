// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// ALPN of enrollment connections (agent-protocol.md).
const ALPN = "aztarn-enroll/1"

// Timeout bounds one enrollment exchange.
const Timeout = 30 * time.Second

// MaxDisplayName bounds Agent identity.display_name.
const MaxDisplayName = 64

// Credentials are the result of an enrollment (data-model.md Agent
// identity.node_id, certificate, ca_certificate).
type Credentials struct {
	NodeID  string
	Cert    []byte   // DER
	CAChain [][]byte // DER, the pinned CA first
	Key     *ecdsa.PrivateKey
}

// Client enrolls an agent.
type Client struct {
	// Hostname becomes Agent identity.display_name (at most 64 characters).
	Hostname     string
	AgentVersion string
	// Dial defaults to a TCP dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// NewKey generates the agent's key pair locally (ECDSA P-256): the
// private key never leaves the host.
func NewKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

// CSR builds a certificate request for key; the collector sets the
// subject to the node ID it assigns.
func CSR(key *ecdsa.PrivateKey, name string) ([]byte, error) {
	return x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: name},
	}, key)
}

// Enroll exchanges the token for a certificate with the collector at addr
// (the token's address when addr is empty). The collector's chain must
// contain the CA pinned by the token (AZ-1014). Token refusals carry
// AZ-1010 to AZ-1012.
func (c *Client) Enroll(ctx context.Context, addr string, tok *Token) (*Credentials, error) {
	if addr == "" {
		addr = tok.Address
	}
	if addr == "" {
		return nil, errors.New("enroll: no collector address")
	}
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	name := c.Hostname
	if len(name) > MaxDisplayName {
		name = name[:MaxDisplayName]
	}
	csr, err := CSR(key, name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	dial := c.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	raw, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	var ca *x509.Certificate
	conn := tls.Client(raw, &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{ALPN},
		// The chain is verified against the pinned CA below, not against
		// the system roots or a host name: the pin is the trust anchor.
		InsecureSkipVerify: true, //nolint:gosec // verified in VerifyConnection
		VerifyConnection: func(cs tls.ConnectionState) error {
			var err error
			ca, err = verifyPinned(cs.PeerCertificates, tok.Pin)
			return err
		},
	})
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.HandshakeContext(ctx); err != nil {
		if ca == nil && errors.Is(err, errPin) {
			return nil, errcode.Wrap(errcode.AgentCAPinMismatch, err)
		}
		return nil, err
	}
	if p := conn.ConnectionState().NegotiatedProtocol; p != ALPN {
		return nil, fmt.Errorf("enroll: collector chose ALPN %q, want %q", p, ALPN)
	}
	req := &agentv1.Frame{Msg: &agentv1.Frame_EnrollRequest{EnrollRequest: &agentv1.EnrollRequest{
		TokenId: tok.ID, Secret: tok.Secret, CsrDer: csr, Hostname: name, AgentVersion: c.AgentVersion,
	}}}
	b, err := transport.AppendFrame(nil, req)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(b); err != nil {
		return nil, err
	}
	var resp agentv1.Frame
	if err := transport.NewReader(conn).Read(&resp); err != nil {
		return nil, err
	}
	switch m := resp.Msg.(type) {
	case *agentv1.Frame_EnrollOk:
		return accept(m.EnrollOk, key, ca)
	case *agentv1.Frame_Reject:
		return nil, Rejected(m.Reject)
	default:
		return nil, fmt.Errorf("enroll: unexpected answer %T", resp.Msg)
	}
}

var errPin = errors.New("enroll: collector CA does not match the token pin")

// verifyPinned finds the pinned CA in the presented chain and verifies
// the leaf against it.
func verifyPinned(chain []*x509.Certificate, pin [PinLen]byte) (*x509.Certificate, error) {
	if len(chain) == 0 {
		return nil, errPin
	}
	for _, c := range chain {
		if Pin(c) != pin {
			continue
		}
		pool := x509.NewCertPool()
		pool.AddCert(c)
		inter := x509.NewCertPool()
		for _, i := range chain[1:] {
			inter.AddCert(i)
		}
		if _, err := chain[0].Verify(x509.VerifyOptions{
			Roots: pool, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}); err != nil {
			return nil, fmt.Errorf("%w: %v", errPin, err)
		}
		return c, nil
	}
	return nil, errPin
}

// accept checks the issued certificate: it carries our key, chains to the
// pinned CA, and names the node in its subject.
func accept(ok *agentv1.EnrollOK, key *ecdsa.PrivateKey, ca *x509.Certificate) (*Credentials, error) {
	cert, err := x509.ParseCertificate(ok.GetCertificateDer())
	if err != nil {
		return nil, fmt.Errorf("enroll: certificate: %w", err)
	}
	if err := checkCert(cert, &key.PublicKey, ca); err != nil {
		return nil, err
	}
	if ok.GetNodeId() == "" || cert.Subject.CommonName != ok.GetNodeId() {
		return nil, fmt.Errorf("enroll: certificate subject %q is not node %q", cert.Subject.CommonName, ok.GetNodeId())
	}
	chain := [][]byte{ca.Raw}
	for _, der := range ok.GetCaChainDer() {
		if !bytes.Equal(der, ca.Raw) {
			chain = append(chain, der)
		}
	}
	return &Credentials{NodeID: ok.GetNodeId(), Cert: cert.Raw, CAChain: chain, Key: key}, nil
}

func checkCert(cert *x509.Certificate, pub *ecdsa.PublicKey, ca *x509.Certificate) error {
	cp, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || !cp.Equal(pub) {
		return errors.New("enroll: the issued certificate does not carry the agent's key")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("enroll: issued certificate: %w", err)
	}
	return nil
}

// Rejected maps a Reject to an error carrying its registered code.
func Rejected(r *agentv1.Reject) error {
	e := &transport.RejectError{Code: r.GetCode(), Message: r.GetMessage()}
	for _, c := range errcode.All() {
		if c.ID() == e.Code {
			return errcode.Wrap(c, e)
		}
	}
	return e
}

// TokenError reports whether err will not fix itself by retrying soon: an
// expired, used or unknown token, or a CA pin mismatch.
func TokenError(err error) bool {
	return errcode.Is(err, errcode.AgentTokenExpired) || errcode.Is(err, errcode.AgentTokenUsed) ||
		errcode.Is(err, errcode.AgentTokenUnknown) || errcode.Is(err, errcode.AgentCAPinMismatch)
}

// MinTokenRetry is the shortest wait after a token error (R-12).
const MinTokenRetry = time.Minute

// RetryAfter returns how long to wait before the next enrollment attempt:
// the connection backoff, but at least a minute after a token error.
func RetryAfter(err error, backoff time.Duration) time.Duration {
	if TokenError(err) {
		return max(backoff, MinTokenRetry)
	}
	return backoff
}
