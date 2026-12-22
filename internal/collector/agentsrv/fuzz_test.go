// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/transport"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// memConn is an in-memory connection: reads from a buffer, discards writes.
type memConn struct {
	r   *bytes.Reader
	out bytes.Buffer
}

func (m *memConn) Read(p []byte) (int, error)       { return m.r.Read(p) }
func (m *memConn) Write(p []byte) (int, error)      { return m.out.Write(p) }
func (m *memConn) SetReadDeadline(time.Time) error  { return nil }
func (m *memConn) SetWriteDeadline(time.Time) error { return nil }
func (m *memConn) Close() error                     { return nil }

func frames(fs ...*agentv1.Frame) []byte {
	var b []byte
	for _, f := range fs {
		b, _ = transport.AppendFrame(b, f)
	}
	return b
}

// FuzzCollectorFrame feeds a frame stream to a session after a valid
// Hello: frame decoding, batch decompression and decoding with their size
// bounds, and every handler.
func FuzzCollectorFrame(f *testing.F) {
	d, _, _, _ := newDeps(f)
	s := New(d, 10)
	const node, boot = "edge-1", "boot-1"
	f.Add(frames(envelope(sipBatch(node, boot, 1))))
	f.Add(frames(
		&agentv1.Frame{Msg: &agentv1.Frame_ClockProbe{ClockProbe: &agentv1.ClockProbe{Id: 1, T1Ns: 5}}},
		&agentv1.Frame{Msg: &agentv1.Frame_Ping{Ping: &agentv1.Ping{SentNs: 1}}},
		envelope(sipBatch(node, boot, 2)), envelope(sipBatch(node, boot, 2)),
	))
	f.Add([]byte{0, 0, 0, 3, 0x98, 0x06, 0x01})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		in := append(frames(hello(node, boot)), data...)
		c := &memConn{r: bytes.NewReader(in)}
		s.session(context.Background(), newConn(c), node)
		var out agentv1.Frame
		if err := transport.NewReader(&c.out).Read(&out); err != nil || out.GetHelloAck() == nil {
			t.Fatalf("first answer %v %v", &out, err)
		}
	})
}
