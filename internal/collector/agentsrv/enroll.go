// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/pki"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// MaxEnrollFrame bounds the one EnrollRequest frame.
const MaxEnrollFrame = 64 << 10

// Enrollment results, the `result` label of collector_enrollments_total.
const (
	EnrollOK         = "ok"
	EnrollExpired    = "expired"
	EnrollUsed       = "used"
	EnrollUnknown    = "unknown"
	EnrollInvalidCSR = "invalid_csr"
)

var errTooLarge = errors.New("agentsrv: frame above its limit")

// readFrame reads one length-prefixed frame of at most limit bytes.
func readFrame(r io.Reader, limit uint32, f *agentv1.Frame) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > limit {
		return errTooLarge
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return proto.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, f)
}

// enroll answers one EnrollRequest (contracts/collector-session.md,
// enrollment). The secret and the CSR are never logged.
func (s *Server) enroll(c *conn) {
	_ = c.c.SetReadDeadline(time.Now().Add(s.HelloTimeout))
	var f agentv1.Frame
	if err := readFrame(c.c, MaxEnrollFrame, &f); err != nil {
		return
	}
	req := f.GetEnrollRequest()
	if req == nil {
		return
	}
	var cert certIssued
	_, err := s.d.Tokens.Use(req.GetTokenId(), req.GetSecret(), func(t state.TokenRecord) (string, error) {
		if _, err := pki.CheckCSR(req.GetCsrDer()); err != nil {
			return "", err
		}
		node := s.d.Store.ChooseID(t.NodeName, req.GetHostname())
		x, err := s.d.Authority.Issue(req.GetCsrDer(), node)
		if err != nil {
			return "", err
		}
		rec := state.Cert{Serial: pki.Serial(x), NotAfter: x.NotAfter}
		if err := s.d.Store.Enroll(node, rec, s.d.Clock.Now()); err != nil {
			return "", err
		}
		cert = certIssued{node: node, der: x.Raw, rec: rec}
		return node, nil
	})
	tokenID := hex.EncodeToString(req.GetTokenId())
	if err != nil {
		result, code := EnrollUnknown, errcode.AgentTokenUnknown
		switch {
		case errors.Is(err, state.ErrTokenUsed):
			result, code = EnrollUsed, errcode.AgentTokenUsed
		case errors.Is(err, state.ErrTokenExpired):
			result, code = EnrollExpired, errcode.AgentTokenExpired
		case errors.Is(err, pki.ErrCSR):
			result, code = EnrollInvalidCSR, errcode.AgentBadFrame
		case !errors.Is(err, state.ErrTokenUnknown):
			// The store could not be written: the token stays unused and
			// the agent retries after its backoff.
			s.d.Log.Error("enrollment not recorded", "token_id", tokenID, "error", err)
			_ = c.send(reject(errcode.AgentCollectorOverloaded, "enrollment not recorded"))
			return
		}
		s.d.Metrics.Counter("collector_enrollments_total", result).Inc()
		s.d.Log.Info("enrollment refused", "token_id", tokenID, "result", result)
		_ = c.send(reject(code, result))
		return
	}
	s.d.Metrics.Counter("collector_enrollments_total", EnrollOK).Inc()
	s.d.Nodes.Update(cert.node, nodes.KindAgent, nodes.AuthCertificate, func(st *nodes.Status) {
		st.Cert = &nodes.Cert{Serial: cert.rec.Serial, NotAfter: cert.rec.NotAfter}
		st.Revoked, st.Connection, st.BootID, st.LastAppliedSeq = nil, nodes.Disconnected, "", 0
	})
	s.d.Log.Info("agent enrolled", "node", cert.node, "token_id", tokenID, "serial", cert.rec.Serial)
	_ = c.send(&agentv1.Frame{Msg: &agentv1.Frame_EnrollOk{EnrollOk: &agentv1.EnrollOK{
		NodeId: cert.node, CertificateDer: cert.der, CaChainDer: [][]byte{s.d.Authority.CA().Raw},
	}}})
}

type certIssued struct {
	node string
	der  []byte
	rec  state.Cert
}
