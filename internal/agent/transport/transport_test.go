// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/clocksync"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// Requirements: 001/FR-018
func TestFrames(t *testing.T) {
	var buf []byte
	f := &agentv1.Frame{Msg: &agentv1.Frame_Ping{Ping: &agentv1.Ping{SentNs: 42}}}
	buf, err := AppendFrame(buf, f)
	if err != nil {
		t.Fatal(err)
	}
	env, _ := proto.Marshal(&agentv1.BatchEnvelope{Seq: 9, Codec: agentv1.Codec_CODEC_ZSTD, Data: []byte("z")})
	buf, _ = AppendBatchFrame(buf, env)
	r := NewReader(bytes.NewReader(buf))
	var got agentv1.Frame
	if err := r.Read(&got); err != nil || got.GetPing().GetSentNs() != 42 {
		t.Fatalf("ping %v %v", &got, err)
	}
	if err := r.Read(&got); err != nil || got.GetBatch().GetSeq() != 9 || string(got.GetBatch().GetData()) != "z" {
		t.Fatalf("batch %v %v", &got, err)
	}
	// A declared length over 4 MiB is AZ-1022 without reading the body.
	var big [4]byte
	binary.BigEndian.PutUint32(big[:], MaxFrame+1)
	if err := NewReader(bytes.NewReader(big[:])).Read(&got); !errcode.Is(err, errcode.AgentBadFrame) {
		t.Errorf("oversized: %v", err)
	}
	if err := NewReader(bytes.NewReader([]byte{0, 0, 0, 2, 0xff, 0xff})).Read(&got); !errcode.Is(err, errcode.AgentBadFrame) {
		t.Errorf("garbage: %v", err)
	}
	// An unknown oneof case from a newer collector is counted, not an error.
	unknown := []byte{0, 0, 0, 3, 0xfa, 0x01, 0x00} // field 31, empty bytes
	r = NewReader(bytes.NewReader(unknown))
	if err := r.Read(&got); err != nil || r.Unknown != 1 {
		t.Errorf("unknown case: %v, %d", err, r.Unknown)
	}
}

func entry(seq uint64, size int) *Entry {
	return &Entry{Seq: seq, Encoded: make([]byte, size), Counts: batch.Counts{SIP: 1, Flows: 2}}
}

// Requirements: 001/FR-019
func TestQueue(t *testing.T) {
	q := NewQueue(300)
	for i := range 3 {
		if _, n := q.Push(entry(uint64(i+1), 100)); n != 0 {
			t.Fatal("dropped below the bound")
		}
	}
	dropped, n := q.Push(entry(4, 100))
	if n != 1 || dropped.SIP != 1 || dropped.Flows != 2 || q.DroppedBatches != 1 {
		t.Errorf("drop oldest: %d %+v", n, dropped)
	}
	if e := q.Next(); e.Seq != 2 {
		t.Errorf("next %d", e.Seq)
	}
	q.Next()
	q.Ack(2)
	if n, size := q.Len(); n != 2 || size != 200 {
		t.Errorf("after ack: %d %d", n, size)
	}
	if e := q.Next(); e.Seq != 4 {
		t.Errorf("next after ack %d", e.Seq)
	}
	if q.Next() != nil {
		t.Error("everything was sent")
	}
	// Reconnection: the collector holds up to 3; 4 is sent again.
	q.Resume(4)
	if e := q.Next(); e == nil || e.Seq != 4 {
		t.Errorf("resume: %+v", e)
	}
	if seq, ok := q.LastAcked(); !ok || seq != 2 {
		t.Errorf("last acked %d %v", seq, ok)
	}
	// One batch bigger than the bound is still kept.
	q2 := NewQueue(10)
	if _, n := q2.Push(entry(1, 50)); n != 0 {
		t.Error("newest batch dropped")
	}
}

// collector is a minimal collector for session tests.
type collector struct {
	t        *testing.T
	ln       net.Listener
	hello    chan *agentv1.Hello
	batches  chan uint64
	ack      *agentv1.HelloAck
	reject   *agentv1.Reject
	skew     time.Duration
	conns    chan net.Conn
	mu       sync.Mutex
	sendBack []*agentv1.Frame
}

func newCollector(t *testing.T, ca *pki.CA) *collector {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ca.ServerConfig(ca.Server(t, "collector.example.com"), ALPN))
	if err != nil {
		t.Fatal(err)
	}
	c := &collector{
		t: t, ln: ln, hello: make(chan *agentv1.Hello, 4), batches: make(chan uint64, 64),
		ack: &agentv1.HelloAck{ProtocolVersion: 1}, conns: make(chan net.Conn, 4),
	}
	go c.serve()
	t.Cleanup(func() { ln.Close() })
	return c
}

func (c *collector) serve() {
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			return
		}
		c.conns <- conn
		go c.session(conn)
	}
}

func (c *collector) send(conn net.Conn, f *agentv1.Frame) {
	b, _ := AppendFrame(nil, f)
	conn.Write(b)
}

func (c *collector) session(conn net.Conn) {
	defer conn.Close()
	r := NewReader(conn)
	var f agentv1.Frame
	if r.Read(&f) != nil {
		return
	}
	c.hello <- f.GetHello()
	if c.reject != nil {
		c.send(conn, &agentv1.Frame{Msg: &agentv1.Frame_Reject{Reject: c.reject}})
		return
	}
	c.send(conn, &agentv1.Frame{Msg: &agentv1.Frame_HelloAck{HelloAck: c.ack}})
	c.mu.Lock()
	for _, x := range c.sendBack {
		c.send(conn, x)
	}
	c.mu.Unlock()
	for {
		f := new(agentv1.Frame)
		if r.Read(f) != nil {
			return
		}
		switch m := f.Msg.(type) {
		case *agentv1.Frame_Batch:
			c.batches <- m.Batch.GetSeq()
			c.send(conn, &agentv1.Frame{Msg: &agentv1.Frame_Ack{Ack: &agentv1.Ack{UpToSeq: m.Batch.GetSeq()}}})
		case *agentv1.Frame_ClockProbe:
			now := time.Now().Add(c.skew).UnixNano()
			c.send(conn, &agentv1.Frame{Msg: &agentv1.Frame_ClockReply{ClockReply: &agentv1.ClockReply{
				Id: m.ClockProbe.GetId(), T1Ns: m.ClockProbe.GetT1Ns(), T2Ns: now, T3Ns: now,
			}}})
		}
	}
}

func envelope(seq uint64) *Entry {
	b, _ := proto.Marshal(&agentv1.BatchEnvelope{Seq: seq, Codec: agentv1.Codec_CODEC_ZSTD})
	return &Entry{Seq: seq, Encoded: b}
}

// Requirements: 001/FR-016, 001/FR-017, 001/FR-018, 001/FR-019
func TestSession(t *testing.T) {
	ca := pki.New(t)
	col := newCollector(t, ca)
	col.skew = 250 * time.Millisecond
	col.ack.ResumeFromSeq = 2 // the collector already holds batch 1
	col.sendBack = []*agentv1.Frame{{Msg: &agentv1.Frame_Instruction{Instruction: &agentv1.Instruction{
		Kind: &agentv1.Instruction_StopCapture{StopCapture: &agentv1.StopCapture{Id: "x"}},
	}}}}
	q := NewQueue(0)
	for seq := uint64(1); seq <= 3; seq++ {
		q.Push(envelope(seq))
	}
	clockCh := make(chan clocksync.Offset, 1)
	instr := make(chan string, 1)
	s := NewSession(Config{
		Address: col.ln.Addr().String(), TLS: ca.ClientConfig(ca.Client(t, "node-1"), "collector.example.com", ALPN),
		NodeID: "node-1", BootID: "boot-1", AgentVersion: "test", Capture: true, Queue: q,
		OnClock:       func(o clocksync.Offset) { clockCh <- o },
		OnInstruction: func(i *agentv1.Instruction) { instr <- i.GetStopCapture().GetId() },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	h := <-col.hello
	if h.NodeId != "node-1" || h.BootId != "boot-1" || len(h.ProtocolVersions) != 1 || !h.Capabilities.Capture || h.Capabilities.Live || h.LastAckedSeqKnown != nil {
		t.Errorf("hello %v", h)
	}
	if got := []uint64{<-col.batches, <-col.batches}; got[0] != 2 || got[1] != 3 {
		t.Errorf("sent %v, want [2 3]", got)
	}
	q.Push(envelope(4))
	if seq := <-col.batches; seq != 4 {
		t.Errorf("new batch %d", seq)
	}
	if id := <-instr; id != "x" {
		t.Errorf("instruction %q", id)
	}
	select {
	case o := <-clockCh:
		if o.Samples != clocksync.ProbesPerRound || o.OffsetNs < int64(200*time.Millisecond) || o.OffsetNs > int64(300*time.Millisecond) {
			t.Errorf("offset %+v", o)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no clock estimate")
	}
	waitFor(t, func() bool { n, _ := q.Len(); return n == 0 })
	if !s.Connected() || s.Version() != 1 {
		t.Error("not connected")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("run: %v", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(10 * time.Millisecond) //aztarn:allow-sleep polls a real TLS connection
	}
}

// Requirements: 001/FR-017, 001/FR-020
func TestSessionRefusals(t *testing.T) {
	ca := pki.New(t)
	run := func(col *collector, tlsCfg *tls.Config) error {
		s := NewSession(Config{Address: col.ln.Addr().String(), TLS: tlsCfg, NodeID: "n", Queue: NewQueue(0)})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return s.Run(ctx)
	}
	client := ca.ClientConfig(ca.Client(t, "n"), "collector.example.com", ALPN)

	col := newCollector(t, ca)
	col.reject = &agentv1.Reject{Code: errcode.AgentCertRevoked.ID()}
	if err := run(col, client); !errcode.Is(err, errcode.AgentCertRevoked) {
		t.Errorf("reject: %v", err)
	}
	col = newCollector(t, ca)
	col.ack = &agentv1.HelloAck{ProtocolVersion: 2}
	if err := run(col, client); !errcode.Is(err, errcode.AgentNoCommonVersion) {
		t.Errorf("version: %v", err)
	}
	// A certificate from another CA is refused during the handshake.
	other := pki.New(t)
	if err := run(newCollector(t, ca), other.ClientConfig(other.Client(t, "n"), "collector.example.com", ALPN)); err == nil {
		t.Error("foreign certificate accepted")
	}
}
