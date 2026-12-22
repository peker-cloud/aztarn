// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"bytes"
	"io"
	"net"
	"testing"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// FuzzProtocolFrame feeds collector-to-agent byte streams through the
// frame reader and the session's frame handler: no input may panic, and a
// declared length above 4 MiB must be refused before reading the body.
//
// Requirements: 001/FR-017, 001/FR-022
func FuzzProtocolFrame(f *testing.F) {
	seed := func(fr *agentv1.Frame) {
		b, err := AppendFrame(nil, fr)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	seed(&agentv1.Frame{Msg: &agentv1.Frame_HelloAck{HelloAck: &agentv1.HelloAck{ProtocolVersion: 1}}})
	seed(&agentv1.Frame{Msg: &agentv1.Frame_Ack{Ack: &agentv1.Ack{UpToSeq: 7}}})
	seed(&agentv1.Frame{Msg: &agentv1.Frame_Reject{Reject: &agentv1.Reject{Code: "AZ-1013"}}})
	seed(&agentv1.Frame{Msg: &agentv1.Frame_RenewOk{RenewOk: &agentv1.RenewOK{CertificateDer: []byte{0x30}}}})
	seed(&agentv1.Frame{Msg: &agentv1.Frame_Instruction{Instruction: &agentv1.Instruction{}}})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Add([]byte{0, 0, 0, 3, 0x0a, 0x01})

	f.Fuzz(func(t *testing.T, data []byte) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()
		go io.Copy(io.Discard, c2)
		s := NewSession(Config{Queue: NewQueue(1 << 20), OnInstruction: func(*agentv1.Instruction) {}})
		s.conn = c1
		r := NewReader(bytes.NewReader(data))
		for range 64 {
			fr := new(agentv1.Frame)
			if err := r.Read(fr); err != nil {
				return
			}
			if s.handle(fr) != nil {
				return
			}
		}
	})
}
