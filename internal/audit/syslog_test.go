// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

type forwarding struct {
	*Forwarder
	clk *clock.Fake

	mu     sync.Mutex
	to     Server
	events []observe.Event
}

func forward(t *testing.T, to Server) *forwarding {
	f := &forwarding{to: to, clk: clock.NewFake(t0)}
	f.Forwarder = &Forwarder{
		Server: func() Server { f.mu.Lock(); defer f.mu.Unlock(); return f.to }, Clock: f.clk, Metrics: metrics.New(),
		Event: func(e observe.Event) { f.mu.Lock(); defer f.mu.Unlock(); f.events = append(f.events, e) },
	}
	return f
}

// run sends in the background. The clock moves on, so that nothing waits.
func (f *forwarding) run(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 2)
	go func() { f.Run(ctx); done <- struct{}{} }()
	go func() {
		defer func() { done <- struct{}{} }()
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if f.clk.Pending() > 0 {
					f.clk.Advance(time.Second)
				}
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done; <-done })
}

func (f *forwarding) dropped() uint64 {
	return f.Metrics.Counter("collector_audit_forward_dropped_total").Value()
}

func created(n int) admin.Record {
	return admin.Record{At: t0, Actor: person("maria"), Action: admin.ActionUserCreate, Target: fmt.Sprintf("user-%d\n<13>1 a second line", n), Result: admin.ResultOK}
}

// server takes messages.
type server struct {
	net.Listener
	got   chan string
	conns chan net.Conn
}

func listen(t *testing.T, address string, c *tls.Config) *server {
	t.Helper()
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	if c != nil {
		ln = tls.NewListener(ln, c)
	}
	s := &server{ln, make(chan string, 100), make(chan net.Conn, 100)}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.conns <- conn
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					size, err := r.ReadString(' ')
					n, _ := strconv.Atoi(strings.TrimSpace(size))
					b := make([]byte, n)
					if _, rerr := io.ReadFull(r, b); err != nil || rerr != nil {
						return
					}
					s.got <- string(b)
				}
			}()
		}
	}()
	return s
}

func next(t *testing.T, from <-chan string) string {
	t.Helper()
	select {
	case s := <-from:
		return s
	case <-time.After(20 * time.Second):
		t.Fatal("nothing came")
		return ""
	}
}

var header = regexp.MustCompile(`^<(1(?:08|10))>1 2026-12-23T09:00:00\.000000Z \S+ aztarn \d+ administrative - (\{.*\})$`)

func isRecord(t *testing.T, text string, n int) {
	t.Helper()
	m := header.FindStringSubmatch(text)
	var r admin.Record
	if m == nil || strings.Contains(text, "\n") || json.Unmarshal([]byte(m[2]), &r) != nil || r.Target != created(n).Target {
		t.Errorf("record %d: %q", n, text)
	}
}

// Requirements: 008/FR-013
func TestSyslog(t *testing.T) {
	ca := pki.New(t)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	plain := listen(t, "127.0.0.1:0", nil)
	secure := listen(t, "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{ca.Server(t, "syslog.example.com")}, MinVersion: tls.VersionTLS12})
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	datagrams := make(chan string, 10)
	go func() {
		b := make([]byte, 64<<10)
		for {
			n, _, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			datagrams <- string(b[:n])
		}
	}()
	for name, x := range map[string]struct {
		to  Server
		got <-chan string
	}{
		"udp": {Server{Network: "udp", Address: pc.LocalAddr().String()}, datagrams},
		"tcp": {Server{Network: "tcp", Address: plain.Addr().String()}, plain.got},
		"tls": {Server{Network: "tls", Address: secure.Addr().String(), Host: "syslog.example.com", CAFile: caFile}, secure.got},
	} {
		t.Run(name, func(t *testing.T) {
			f := forward(t, x.to)
			f.run(t)
			for n := range 3 {
				f.Administrative(created(n))
				isRecord(t, next(t, x.got), n)
			}
			r := created(0)
			r.Result = admin.ResultRefused
			f.Administrative(r)
			if got := next(t, x.got); !strings.HasPrefix(got, "<108>1 ") {
				t.Errorf("%q", got)
			}
		})
	}

	// Longer than a datagram: cut between characters.
	f := forward(t, Server{Network: "udp", Address: pc.LocalAddr().String()})
	f.run(t)
	r := created(0)
	r.Target = strings.Repeat("ñ", 8000)
	f.Administrative(r)
	if got := next(t, datagrams); len(got) > maxDatagram || len(got) < maxDatagram-4 || strings.ToValidUTF8(got, "") != got {
		t.Errorf("%d bytes", len(got))
	}
}

// Requirements: 008/FR-013
func TestSyslogOfAnotherCertificate(t *testing.T) {
	ca := pki.New(t)
	s := listen(t, "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{ca.Server(t, "syslog.example.com")}, MinVersion: tls.VersionTLS12})
	other := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(other, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pki.New(t).Cert.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]Server{
		"authority": {Network: "tls", Address: s.Addr().String(), Host: "syslog.example.com", CAFile: other},
		"no file":   {Network: "tls", Address: s.Addr().String(), Host: "syslog.example.com", CAFile: other + "x"},
	} {
		if c, err := dial(context.Background(), to); err == nil {
			c.close()
			t.Errorf("%s: connected", name)
		}
	}
}

// Nothing waits for a server that is not there, and what waits for it goes
// when it is.
//
// Requirements: 008/FR-013
func TestSyslogServerThatIsNotThere(t *testing.T) {
	s := listen(t, "127.0.0.1:0", nil)
	address := s.Addr().String()
	_ = s.Close()
	f := forward(t, Server{Network: "tcp", Address: address})
	start := time.Now()
	for n := range MaxQueued + 25 {
		f.Administrative(created(n))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("it took %s", d)
	}
	if n := f.dropped(); n != 25 {
		t.Errorf("%d dropped", n)
	}
	if len(f.events) != 1 || f.events[0].Type != observe.EventRecordsNotForwarded || f.events[0].Value != 1 {
		t.Errorf("%+v", f.events)
	}
	f.clk.Advance(time.Hour)
	f.Administrative(created(0))
	if len(f.events) != 2 || f.events[1].Value != 25 { // since it was told
		t.Errorf("%+v", f.events)
	}
	f.run(t)
	s = listen(t, address, nil)
	for n := range 50 {
		isRecord(t, next(t, s.got), n)
	}

	// It closes, and comes back.
	s = listen(t, "127.0.0.1:0", nil)
	address = s.Addr().String()
	f = forward(t, Server{Network: "tcp", Address: address})
	f.run(t)
	f.Administrative(created(1))
	isRecord(t, next(t, s.got), 1)
	_ = s.Close()
	for closed := false; !closed; {
		select {
		case c := <-s.conns:
			_ = c.Close()
		default:
			closed = true
		}
	}
	s = listen(t, address, nil)
	for came := false; !came; { // what is sent while it closes can be lost
		f.Administrative(created(2))
		select {
		case text := <-s.got:
			isRecord(t, text, 2)
			came = true
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Requirements: 008/FR-013
func TestSyslogTurnedOff(t *testing.T) {
	f := forward(t, Server{})
	for n := range 3 {
		f.Administrative(created(n))
	}
	if len(f.lines()) != 0 || f.dropped() != 0 {
		t.Errorf("%d waiting", len(f.lines()))
	}
}
