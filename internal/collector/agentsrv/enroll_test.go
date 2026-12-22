// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// rawEnroll sends one EnrollRequest and returns the answer.
func (f *fixture) rawEnroll(t *testing.T, req *agentv1.EnrollRequest) *agentv1.Frame {
	t.Helper()
	a, err := f.dialErr(nil, enroll.ALPN)
	if err != nil {
		t.Fatal(err)
	}
	a = a.withT(t)
	a.send(&agentv1.Frame{Msg: &agentv1.Frame_EnrollRequest{EnrollRequest: req}})
	return a.recv()
}

func csrDER(t *testing.T, key any) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "host"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// Requirements: 002/FR-025, 002/FR-001
func TestEnrollWithAgentClient(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "PBX-1.example.com")
	if cr.NodeID != "pbx-1-example-com" {
		t.Errorf("node %q", cr.NodeID)
	}
	leaf, _ := x509.ParseCertificate(cr.Cert)
	if leaf.Subject.CommonName != cr.NodeID || len(cr.CAChain) != 1 {
		t.Errorf("certificate %s, chain %d", leaf.Subject.CommonName, len(cr.CAChain))
	}
	if rec, ok := f.deps.Store.Get(cr.NodeID); !ok || rec.Cert.Serial == "" {
		t.Error("node not stored")
	}
	if st, ok := f.deps.Nodes.Get(cr.NodeID); !ok || st.Connection != nodes.Disconnected || st.Cert == nil {
		t.Errorf("registry %+v", st)
	}
	// Same host name: a suffix. Intended name from the token wins.
	if again := f.enrolled(t, "pbx-1.example.com"); again.NodeID != "pbx-1-example-com-2" {
		t.Errorf("suffix: %s", again.NodeID)
	}
	named, err := (&enroll.Client{Hostname: "whatever"}).Enroll(context.Background(), "", f.token(t, "edge-7", time.Hour))
	if err != nil || named.NodeID != "edge-7" {
		t.Errorf("intended: %v %v", named, err)
	}
	if got := f.deps.Metrics.Counter("collector_enrollments_total", EnrollOK).Value(); got != 3 {
		t.Errorf("ok counted %d", got)
	}
}

// Requirements: 002/FR-025
func TestEnrollRefusals(t *testing.T) {
	f := start(t, 10)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	good := csrDER(t, key)
	tok := f.token(t, "", time.Hour)
	wrong := append([]byte(nil), tok.Secret...)
	wrong[0] ^= 1
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	// An expired token, written to the store as an older run left it.
	expired := f.token(t, "", time.Hour)
	all, _ := f.st.Tokens()
	for i := range all {
		if string(all[i].ID) == string(expired.ID) {
			all[i].ExpiresAt = time.Now().Add(-time.Minute)
		}
	}
	if err := f.st.SaveTokens(all); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		req    *agentv1.EnrollRequest
		code   errcode.Code
		result string
	}{
		{"unknown", &agentv1.EnrollRequest{TokenId: []byte("0123456789abcdef"), Secret: tok.Secret, CsrDer: good}, errcode.AgentTokenUnknown, EnrollUnknown},
		{"wrong secret", &agentv1.EnrollRequest{TokenId: tok.ID, Secret: wrong, CsrDer: good}, errcode.AgentTokenUnknown, EnrollUnknown},
		{"RSA key", &agentv1.EnrollRequest{TokenId: tok.ID, Secret: tok.Secret, CsrDer: csrDER(t, rk)}, errcode.AgentBadFrame, EnrollInvalidCSR},
		{"garbage CSR", &agentv1.EnrollRequest{TokenId: tok.ID, Secret: tok.Secret, CsrDer: []byte("csr")}, errcode.AgentBadFrame, EnrollInvalidCSR},
		{"ok", &agentv1.EnrollRequest{TokenId: tok.ID, Secret: tok.Secret, CsrDer: good, Hostname: "edge"}, errcode.Code{}, EnrollOK},
		{"used", &agentv1.EnrollRequest{TokenId: tok.ID, Secret: tok.Secret, CsrDer: good}, errcode.AgentTokenUsed, EnrollUsed},
		{"expired", &agentv1.EnrollRequest{TokenId: expired.ID, Secret: expired.Secret, CsrDer: good}, errcode.AgentTokenExpired, EnrollExpired},
	}
	for _, c := range cases {
		got := f.rawEnroll(t, c.req)
		if c.code.Number == 0 {
			if got.GetEnrollOk() == nil {
				t.Errorf("%s: %v", c.name, got)
			}
			continue
		}
		if r := got.GetReject(); r == nil || r.GetCode() != c.code.ID() {
			t.Errorf("%s: %v, want %s", c.name, got, c.code.ID())
		}
	}
	for _, r := range []string{EnrollUnknown, EnrollInvalidCSR} {
		if got := f.deps.Metrics.Counter("collector_enrollments_total", r).Value(); got != 2 {
			t.Errorf("%s counted %d", r, got)
		}
	}
	// The secret and the CSR never reach the log.
	logs := f.logs.String()
	for _, secret := range [][]byte{tok.Secret, wrong, good} {
		for _, enc := range []string{hex.EncodeToString(secret), base64.StdEncoding.EncodeToString(secret), base64.RawURLEncoding.EncodeToString(secret)} {
			if strings.Contains(logs, enc) {
				t.Fatal("secret or CSR logged")
			}
		}
	}
}
