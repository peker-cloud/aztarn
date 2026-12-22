// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// FuzzEnrollRequest feeds one enrollment connection: frame length,
// request decoding, token lookup and CSR checks.
func FuzzEnrollRequest(f *testing.F) {
	d, _, _, _ := newDeps(f)
	s := New(d, 10)
	r, secret, err := d.Tokens.Create("", 24*time.Hour, state.Actor{User: "root"})
	if err != nil {
		f.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csr, _ := enroll.CSR(key, "host")
	f.Add(frames(&agentv1.Frame{Msg: &agentv1.Frame_EnrollRequest{EnrollRequest: &agentv1.EnrollRequest{
		TokenId: r.ID, Secret: secret, CsrDer: csr, Hostname: "Edge.example.com",
	}}}))
	f.Add(frames(&agentv1.Frame{Msg: &agentv1.Frame_EnrollRequest{EnrollRequest: &agentv1.EnrollRequest{TokenId: r.ID, CsrDer: []byte{0x30}}}}))
	f.Add([]byte{0, 1, 0, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		s.enroll(newConn(&memConn{r: bytes.NewReader(data)}))
	})
}
