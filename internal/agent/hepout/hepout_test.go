// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepout

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/hep"
)

var (
	sipRaw  = []byte("INVITE sip:bob@example.com SIP/2.0\r\nCall-ID: a84b4c76e66710@example.com\r\nContent-Length: 0\r\n\r\n")
	rtcpRaw = []byte{0x80, 0xc8, 0x00, 0x06, 1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 2}
	ts      = time.Date(2026, 3, 1, 10, 0, 0, 123456000, time.UTC).UnixNano()
)

func sipRecord() *Record {
	return &Record{
		Type: hep.TypeSIP, Proto: 17, TsNs: ts, Payload: sipRaw,
		Src: netip.MustParseAddrPort("192.0.2.10:5060"), Dst: netip.MustParseAddrPort("198.51.100.20:5060"),
	}
}

func rtcpRecord() *Record {
	return &Record{
		Type: hep.TypeRTCP, Proto: 17, TsNs: ts, Payload: rtcpRaw, CorrelationID: []byte("a84b4c76e66710@example.com"),
		Src: netip.MustParseAddrPort("[2001:db8::1]:40001"), Dst: netip.MustParseAddrPort("[2001:db8::2]:50001"),
	}
}

func checkPacket(t *testing.T, p *hep.Packet, r *Record, nodeID uint32, password string) {
	t.Helper()
	if p.Version != 3 || p.Type != r.Type || p.Proto != r.Proto || p.NodeID != nodeID || p.AuthKey != password {
		t.Errorf("header: type %d proto %d node %d auth %q", p.Type, p.Proto, p.NodeID, p.AuthKey)
	}
	if netip.AddrPortFrom(p.Src, p.SrcPort) != r.Src || netip.AddrPortFrom(p.Dst, p.DstPort) != r.Dst {
		t.Errorf("addresses %v:%d -> %v:%d", p.Src, p.SrcPort, p.Dst, p.DstPort)
	}
	if p.Time.UnixMicro() != r.TsNs/1000 || p.CorrelationID != string(r.CorrelationID) || !bytes.Equal(p.Payload, r.Payload) {
		t.Errorf("time %v correlation %q payload %q", p.Time, p.CorrelationID, p.Payload)
	}
}

// SIP is HEP type 1 and RTCP type 5, with the destination's node ID and
// password, and the Call-ID as correlation ID of RTCP.
//
// Requirements: 001/FR-021
func TestEncodeChunks(t *testing.T) {
	for _, r := range []*Record{sipRecord(), rtcpRecord()} {
		b, err := Encode(r, 2001, "hep-secret")
		if err != nil {
			t.Fatal(err)
		}
		p, err := hep.Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		checkPacket(t, p, r, 2001, "hep-secret")
	}
	// No password, no chunk 0x000e.
	b, _ := Encode(sipRecord(), 7, "")
	if p, _ := hep.Decode(b); p.AuthKey != "" || bytes.Contains(b, []byte{0, 0, 0, 0x0e}) {
		t.Error("an empty password is sent")
	}
}

// readStream reads HEP packets framed by their length field.
func readStream(t *testing.T, c net.Conn, n int) []*hep.Packet {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var out []*hep.Packet
	for len(out) < n {
		hdr := make([]byte, 6)
		if _, err := io.ReadFull(c, hdr); err != nil {
			t.Fatalf("after %d packets: %v", len(out), err)
		}
		b := make([]byte, binary.BigEndian.Uint16(hdr[4:]))
		copy(b, hdr)
		if _, err := io.ReadFull(c, b[6:]); err != nil {
			t.Fatal(err)
		}
		p, err := hep.Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// selfSigned writes a self-signed certificate for 127.0.0.1 and returns
// the server configuration and the CA file.
func selfSigned(t *testing.T) (*tls.Config, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "hep.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, ca
}

func dest(name, addr, transport string) config.HEPDestination {
	return config.HEPDestination{Name: name, Address: addr, Transport: transport, NodeID: 2001, Password: "hep-secret", QueueBytes: 1 << 20}
}

// UDP, TCP and TLS destinations deliver the offered SIP and RTCP.
//
// Requirements: 001/FR-021
func TestTransports(t *testing.T) {
	t.Run("udp", func(t *testing.T) {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		d := New(dest("u", pc.LocalAddr().String(), "udp"), nil, nil)
		d.Start(t.Context())
		defer d.Stop()
		d.Offer(sipRecord())
		d.Offer(rtcpRecord())
		pc.SetReadDeadline(time.Now().Add(10 * time.Second))
		for _, want := range []*Record{sipRecord(), rtcpRecord()} {
			b := make([]byte, hep.MaxSize)
			n, _, err := pc.ReadFrom(b)
			if err != nil {
				t.Fatal(err)
			}
			p, err := hep.Decode(b[:n])
			if err != nil {
				t.Fatal(err)
			}
			checkPacket(t, p, want, 2001, "hep-secret")
		}
	})
	for _, tr := range []string{"tcp", "tls"} {
		t.Run(tr, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			cfg := dest(tr, ln.Addr().String(), tr)
			if tr == "tls" {
				var srv *tls.Config
				srv, cfg.CAFile = selfSigned(t)
				ln = tls.NewListener(ln, srv)
			}
			d := New(cfg, nil, nil)
			d.Start(t.Context())
			defer d.Stop()
			d.Offer(sipRecord())
			d.Offer(rtcpRecord())
			c, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			ps := readStream(t, c, 2)
			checkPacket(t, ps[0], sipRecord(), 2001, "hep-secret")
			checkPacket(t, ps[1], rtcpRecord(), 2001, "hep-secret")
			// The sender counts a message after its write returns.
			k := d.Counters()
			for start := time.Now(); k.Sent != 2 && time.Since(start) < 10*time.Second; k = d.Counters() {
				time.Sleep(time.Millisecond) //aztarn:allow-sleep polls a counter
			}
			if k.State != StateConnected || k.Sent != 2 {
				t.Errorf("counters %+v", k)
			}
		})
	}
	t.Run("tls-unknown-ca", func(t *testing.T) {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		defer ln.Close()
		srv, _ := selfSigned(t)
		go func() {
			if c, err := tls.NewListener(ln, srv).Accept(); err == nil {
				c.(*tls.Conn).Handshake()
				c.Close()
			}
		}()
		reg := metrics.New()
		d := New(dest("x", ln.Addr().String(), "tls"), reg, nil) // system roots: refused
		d.Start(t.Context())
		defer d.Stop()
		waitFor(t, func() bool { return reg.Counter("hep_errors_total", "x").Value() > 0 })
		if k := d.Counters(); k.Sent != 0 || k.State == StateConnected {
			t.Errorf("counters %+v", k)
		}
	})
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond) //aztarn:allow-sleep polls a goroutine's counters
	}
}

// A full queue drops its oldest packets, counted per destination, and
// keeps the newest.
//
// Requirements: 001/FR-021
func TestQueueDropOldest(t *testing.T) {
	reg := metrics.New()
	cfg := dest("q", "192.0.2.1:9060", "tcp")
	cfg.QueueBytes = 4 << 10
	d := New(cfg, reg, nil) // never started: nothing leaves the queue
	r := sipRecord()
	one, _ := Encode(r, cfg.NodeID, cfg.Password)
	const offered = 200
	for i := range offered {
		r.TsNs = ts + int64(i)*1000
		d.Offer(r)
	}
	n, bytes := d.Queued()
	if bytes > int(cfg.QueueBytes) || n != int(cfg.QueueBytes)/len(one) {
		t.Errorf("queued %d packets, %d bytes", n, bytes)
	}
	if got := reg.Counter("hep_dropped_total", "q").Value(); got != uint64(offered-n) || d.Counters().Dropped != got {
		t.Errorf("dropped %d, want %d", got, offered-n)
	}
	var last *hep.Packet
	for b := d.pop(); b != nil; b = d.pop() {
		last, _ = hep.Decode(b)
	}
	if last.Time.UnixMicro() != (ts+int64(offered-1)*1000)/1000 {
		t.Errorf("the newest packet was dropped: %v", last.Time)
	}
	// The send list filters by type.
	cfg.Send = []string{"rtcp"}
	d = New(cfg, nil, nil)
	d.Offer(sipRecord())
	d.Offer(rtcpRecord())
	if n, _ := d.Queued(); n != 1 {
		t.Errorf("send [rtcp] queued %d packets", n)
	}
}

// A destination that is down never slows the caller: offering is a
// bounded append whatever the network does.
//
// Requirements: 001/FR-021
func TestDownDoesNotBlock(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close() // refused
	reg := metrics.New()
	cfg := dest("down", addr, "tcp")
	cfg.QueueBytes = 64 << 10
	d := New(cfg, reg, nil)
	d.Start(t.Context())
	defer d.Stop()
	waitFor(t, func() bool { return d.Counters().State == StateDown })
	start := time.Now()
	const offered = 50_000
	for range offered {
		d.Offer(sipRecord())
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("offering %d packets took %v", offered, el)
	}
	k := d.Counters()
	if k.Sent != 0 || k.Dropped == 0 || k.Errors == 0 {
		t.Errorf("counters %+v", k)
	}
	if _, b := d.Queued(); b > int(cfg.QueueBytes) {
		t.Errorf("queue holds %d bytes over its %d", b, cfg.QueueBytes)
	}
}

// A TCP destination reconnects after the connection drops and delivers
// what was offered afterwards.
//
// Requirements: 001/FR-021
func TestReconnect(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	d := New(dest("r", ln.Addr().String(), "tcp"), nil, nil)
	d.Start(t.Context())
	defer d.Stop()
	d.Offer(sipRecord())
	c, _ := ln.Accept()
	readStream(t, c, 1)
	c.Close()
	// Writes on the closed connection fail; then the destination dials again.
	accepted := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- c
		}
	}()
	var c2 net.Conn
	deadline := time.After(20 * time.Second)
	for c2 == nil {
		d.Offer(rtcpRecord())
		select {
		case c2 = <-accepted:
		case <-deadline:
			t.Fatal("no reconnection")
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer c2.Close()
	d.Offer(rtcpRecord()) // offered once the destination is back
	if p := readStream(t, c2, 1)[0]; p.Type != hep.TypeRTCP {
		t.Errorf("type %d after reconnecting", p.Type)
	}
	if d.Counters().Errors == 0 {
		t.Error("the failed write was not counted")
	}
}

// Apply keeps unchanged destinations with their queue, restarts changed
// ones and stops removed ones.
//
// Requirements: 001/FR-021
func TestSetApply(t *testing.T) {
	s := NewSet(metrics.New(), nil)
	s.Offer(sipRecord()) // no destinations: nothing happens
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := dest("a", "192.0.2.1:9060", "tcp"), dest("b", "192.0.2.2:9060", "tcp")
	s.Start(ctx, []config.HEPDestination{a, b})
	defer s.Stop()
	before := s.Destinations()
	if len(before) != 2 {
		t.Fatalf("%d destinations", len(before))
	}
	b2 := b
	b2.NodeID = 9
	c := dest("c", "192.0.2.3:9060", "udp")
	s.Apply([]config.HEPDestination{a, b2, c})
	after := s.Destinations()
	if len(after) != 3 || after[0] != before[0] || after[1] == before[1] || after[2].Name() != "c" {
		t.Errorf("apply kept or replaced the wrong destinations")
	}
	s.Apply(nil)
	if s.Len() != 0 {
		t.Errorf("%d destinations after removing all", s.Len())
	}
}
