// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package replay

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// collector is a HEP decoder stub on one end of an in-memory pipe (the
// test sandbox may not allow sockets).
type collector struct {
	got  chan *hep.Packet
	errs chan error
}

func newCollector(t *testing.T, conn net.Conn, stream bool) *collector {
	c := &collector{got: make(chan *hep.Packet, 64), errs: make(chan error, 1)}
	go func() {
		defer close(c.got)
		defer conn.Close()
		buf := make([]byte, 65536)
		for {
			var msg []byte
			if stream { // HEP3 over TCP/TLS: length in bytes 4–5
				if _, err := io.ReadFull(conn, buf[:6]); err != nil {
					return
				}
				n := int(binary.BigEndian.Uint16(buf[4:6]))
				if _, err := io.ReadFull(conn, buf[6:n]); err != nil {
					c.errs <- err
					return
				}
				msg = buf[:n]
			} else { // one datagram per write
				n, err := conn.Read(buf)
				if err != nil {
					return
				}
				msg = buf[:n]
			}
			p, err := hep.Decode(msg)
			if err != nil {
				c.errs <- err
				return
			}
			c.got <- p
		}
	}()
	return c
}

func (c *collector) all(t *testing.T) []*hep.Packet {
	t.Helper()
	var out []*hep.Packet
	for p := range c.got {
		out = append(out, p)
	}
	select {
	case err := <-c.errs:
		t.Fatalf("collector: %v", err)
	default:
	}
	return out
}

func replayTo(t *testing.T, sink Sink) {
	t.Helper()
	if _, err := Run(context.Background(), Synthetic(call(t)), sink, Options{Speed: 0}); err != nil {
		t.Fatal(err)
	}
}

// Requirements: 012/FR-003
func TestHEPSinkOverUDPAndTCP(t *testing.T) {
	start := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		url    string
		rtp    bool
		stream bool
		want   int
	}{
		{"udp://hep.example.net:9060", false, false, 2}, // INVITE and OPTIONS
		{"tcp://hep.example.net:9061", true, true, 7},   // plus 5 RTP
	} {
		client, server := net.Pipe()
		col := newCollector(t, server, tc.stream)
		var network, addr string
		sink, err := NewHEPSink(HEPOptions{
			URL: tc.url, NodeID: 42, NodeName: "replay-1", Password: "secret", WithRTP: tc.rtp, StartAt: start,
			Dial: func(n, a string) (net.Conn, error) { network, addr = n, a; return client, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		replayTo(t, sink)
		got := col.all(t)
		if len(got) != tc.want || !strings.HasPrefix(tc.url, network) || addr != tc.url[6:] {
			t.Fatalf("%s: %d packets via %s %s, want %d", tc.url, len(got), network, addr, tc.want)
		}
		first, last := got[0], got[len(got)-1]
		if first.Type != hep.TypeSIP || first.NodeID != 42 || first.NodeName != "replay-1" || first.AuthKey != "secret" ||
			first.Src.String() != "192.0.2.10" || first.DstPort != 5060 || !first.Time.Equal(start) {
			t.Errorf("%s: first packet %+v", tc.url, first)
		}
		if !last.Time.Equal(start.Add(time.Second)) {
			t.Errorf("%s: last packet at %v, want first + 1 s", tc.url, last.Time)
		}
		if tc.rtp && got[1].Type != hep.TypeRTP {
			t.Errorf("%s: second packet type %d, want RTP", tc.url, got[1].Type)
		}
	}
}

// Requirements: 012/FR-003
func TestHEPSinkOverTLS(t *testing.T) {
	ca := pki.New(t)
	client, server := net.Pipe()
	srv := tls.Server(server, ca.ServerConfig(ca.Server(t, "hep.example.net")))
	col := newCollector(t, srv, true)
	sink, err := NewHEPSink(HEPOptions{
		URL: "tls://hep.example.net:9062", TLS: ca.ClientConfig(ca.Client(t, "replay"), ""),
		Dial: func(string, string) (net.Conn, error) { return client, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	replayTo(t, sink)
	if got := col.all(t); len(got) != 2 {
		t.Errorf("%d packets over TLS, want 2", len(got))
	}
}

// Requirements: 012/FR-003
func TestHEPSinkErrors(t *testing.T) {
	_, err := NewHEPSink(HEPOptions{URL: "udp://hep.example.net:9060", Dial: func(string, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}})
	if !errcode.Is(err, errcode.ReplaySinkConnect) {
		t.Errorf("dial failure: %v", err)
	}
	// A collector that rejects the TLS handshake.
	ca, other := pki.New(t), pki.New(t)
	client, server := net.Pipe()
	go func() {
		s := tls.Server(server, other.ServerConfig(other.Server(t, "hep.example.net")))
		_ = s.Handshake()
		s.Close()
	}()
	_, err = NewHEPSink(HEPOptions{
		URL: "tls://hep.example.net:9062", TLS: ca.ClientConfig(ca.Client(t, "replay"), ""),
		Dial: func(string, string) (net.Conn, error) { return client, nil },
	})
	if !errcode.Is(err, errcode.ReplaySinkConnect) {
		t.Errorf("untrusted collector: %v", err)
	}
	// A collector that closes the connection: the next send is rejected.
	client, server = net.Pipe()
	server.Close()
	sink, err := NewHEPSink(HEPOptions{URL: "tcp://hep.example.net:9061", Dial: func(string, string) (net.Conn, error) { return client, nil }})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), Synthetic(call(t)), sink, Options{Speed: 0})
	if !errcode.Is(err, errcode.ReplaySinkRejected) {
		t.Errorf("closed collector: %v", err)
	}
	for _, bad := range []string{"hep.example.net:9060", "http://hep.example.net:80"} {
		if _, err := NewHEPSink(HEPOptions{URL: bad}); err == nil || errcode.Is(err, errcode.ReplaySinkConnect) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
