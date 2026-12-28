// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package platform

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

const theSecret = "s3cret-of-the-lab"

// pbx is a simulated platform: talk gets each connection.
type pbx struct {
	net.Listener
	mu   sync.Mutex
	sent strings.Builder // everything that the source sent
	n    int
}

func newPBX(t *testing.T, cfg *tls.Config, talk func(n int, c net.Conn, in *bufio.Reader)) *pbx {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &pbx{Listener: l}
	var wg sync.WaitGroup
	t.Cleanup(func() { l.Close(); wg.Wait() })
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if cfg != nil {
				c = tls.Server(c, cfg)
			}
			p.mu.Lock()
			p.n++
			n := p.n
			p.mu.Unlock()
			wg.Go(func() {
				defer c.Close()
				talk(n, c, bufio.NewReader(io.TeeReader(c, p)))
			})
		}
	})
	return p
}

func (p *pbx) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sent.Write(b)
}

func (p *pbx) said() (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sent.String(), p.n
}

// accept greets, reads the login and answers it.
func accept(c net.Conn, in *bufio.Reader, answer string) {
	fmt.Fprint(c, "Asterisk Call Manager/9.0.0\r\n")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	fmt.Fprint(c, answer)
}

const (
	welcome = "Response: Success\r\nMessage: Authentication accepted\r\n\r\n"
	refuse  = "Response: Error\r\nMessage: Authentication failed for " + theSecret + "\x1b[31m\r\n\r\n"
)

// watched is a source with what it said.
type watched struct {
	*Source
	t       *testing.T
	clk     *clock.Fake
	stop    func()
	mu      sync.Mutex
	given   []*correlation.Given
	failed  []string
	notices []Notice
}

func watch(t *testing.T, address string, cfg func() (*tls.Config, error), limit int) *watched {
	w := &watched{t: t, clk: clock.NewFake(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC))}
	add := func(f func()) { w.mu.Lock(); defer w.mu.Unlock(); f() }
	w.Source = New(Options{
		Name: "pbx-a", Address: address, TLS: cfg, User: "monitor", Secret: func() (string, error) { return theSecret, nil }, Clock: w.clk,
		Give:    func(g *correlation.Given) { add(func() { w.given = append(w.given, g) }) },
		Changed: func() {},
		Failed:  func(reason string) { add(func() { w.failed = append(w.failed, reason) }) },
		Notice:  func(n Notice) { add(func() { w.notices = append(w.notices, n) }) },
	})
	if limit > 0 {
		w.max = limit
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	w.stop = func() { cancel(); <-done }
	t.Cleanup(w.stop)
	return w
}

func (w *watched) until(what string, done func() bool) {
	w.t.Helper()
	for end := time.Now().Add(10 * time.Second); ; {
		w.mu.Lock()
		ok := done()
		w.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(end) {
			w.t.Fatalf("not in time: %s: %+v, failed %q, notices %+v", what, w.Status(), w.failed, w.notices)
		}
		time.Sleep(time.Millisecond) //aztarn:allow-sleep a real connection
	}
}

// Requirements: 007/FR-008, 007/FR-018
func TestSource(t *testing.T) {
	ca := pki.New(t)
	serve := ca.ServerConfig(ca.Server(t, "127.0.0.1"))
	serve.ClientAuth, serve.NextProtos = tls.NoClientCert, nil
	trust := func() (*tls.Config, error) { return &tls.Config{RootCAs: ca.Pool}, nil }
	for _, name := range recordings {
		t.Run(name, func(t *testing.T) {
			events := recorded(t, name)
			events = events[strings.Index(string(events), "\r\n\r\n")+4:]
			p := newPBX(t, serve, func(_ int, c net.Conn, in *bufio.Reader) {
				accept(c, in, welcome)
				_, _ = c.Write(events)
				_, _ = io.Copy(io.Discard, in)
			})
			w := watch(t, p.Addr().String(), trust, 0)
			w.until("a bridge", func() bool {
				return slices.ContainsFunc(w.given, func(g *correlation.Given) bool { return g.Basis == correlation.Bridge })
			})
			for _, g := range w.given {
				if g.Method != correlation.ByPlatform || g.Source != "pbx-a" || g.Key == "" || !g.At.Equal(w.clk.Now()) || len(g.CallIDs) != 2 {
					t.Errorf("%+v", g)
				}
			}
			if s := w.Status(); s.State != Connected || s.Error != "" || !s.LastAt.Equal(w.clk.Now()) {
				t.Errorf("%+v", s)
			}
			w.stop()
			if s := w.Status(); s.State != Off {
				t.Errorf("%+v", s)
			}
			// It asks for the events of calls, and for nothing else.
			if sent, _ := p.said(); sent != "Action: Login\r\nUsername: monitor\r\nSecret: "+theSecret+"\r\nEvents: call\r\n\r\n" {
				t.Errorf("sent %q", sent)
			}
			if len(w.failed)+len(w.notices) != 0 {
				t.Errorf("%q %+v", w.failed, w.notices)
			}
		})
	}
}

// Requirements: 007/FR-008, 007/FR-018
func TestSourceThatFails(t *testing.T) {
	ca, other := pki.New(t), pki.New(t)
	serve := func(name string) *tls.Config {
		c := ca.ServerConfig(ca.Server(t, name))
		c.ClientAuth, c.NextProtos = tls.NoClientCert, nil
		return c
	}
	with := func(ca *pki.CA) func() (*tls.Config, error) {
		return func() (*tls.Config, error) { return &tls.Config{RootCAs: ca.Pool}, nil }
	}
	silent := func(_ int, _ net.Conn, in *bufio.Reader) { _, _ = io.Copy(io.Discard, in) }
	for _, x := range []struct {
		name   string
		serve  *tls.Config
		tls    func() (*tls.Config, error)
		talk   func(int, net.Conn, *bufio.Reader)
		state  string
		reason string
		kind   NoticeKind
	}{
		{"a refused account", nil, nil, func(_ int, c net.Conn, in *bufio.Reader) { accept(c, in, refuse) }, Refused, ReasonAccount, NoticeRefused},
		{"another authority", serve("127.0.0.1"), with(other), silent, Refused, ReasonCertificate, NoticeRefused},
		{"another name", serve("pbx.example.com"), with(ca), silent, Refused, ReasonCertificate, NoticeRefused},
		{"an authority that cannot be read", nil, func() (*tls.Config, error) { return nil, errors.New("no file") }, silent, Refused, ReasonCertificate, NoticeRefused},
		{"without encryption", nil, with(ca), func(_ int, c net.Conn, in *bufio.Reader) { accept(c, in, welcome) }, Connecting, ReasonInvalid, NoticeSilent},
		{"closed", nil, nil, func(int, net.Conn, *bufio.Reader) {}, Connecting, ReasonClosed, NoticeSilent},
		{"closed later", nil, nil, func(_ int, c net.Conn, in *bufio.Reader) { accept(c, in, welcome) }, Connecting, ReasonClosed, NoticeSilent},
		{"another protocol", nil, nil, func(_ int, c net.Conn, _ *bufio.Reader) { fmt.Fprint(c, "SSH-2.0-x\r\n") }, Connecting, ReasonInvalid, NoticeSilent},
		{"without end", nil, nil, func(_ int, c net.Conn, in *bufio.Reader) {
			accept(c, in, welcome)
			fmt.Fprint(c, strings.Repeat("a", 2*MaxEvent))
			_, _ = io.Copy(io.Discard, in)
		}, Connecting, ReasonInvalid, NoticeSilent},
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			w := watch(t, newPBX(t, x.serve, x.talk).Addr().String(), x.tls, 0)
			w.until("a notice", func() bool { return len(w.notices) == 1 })
			s := w.Status()
			if s.State != x.state || w.failed[0] != x.reason || w.notices[0].Kind != x.kind || w.notices[0].Reason != x.reason || s.Error == "" {
				t.Errorf("%+v %q %+v", s, w.failed, w.notices)
			}
			if text := fmt.Sprintf("%+v %+v", s, w.notices); strings.Contains(text, theSecret) || strings.Contains(text, "\x1b") {
				t.Errorf("%q", text)
			}
		})
	}
	t.Run("nobody there", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
		w := watch(t, l.Addr().String(), nil, 0)
		w.until("a notice", func() bool { return len(w.notices) == 1 })
		if w.failed[0] != ReasonUnreachable || w.Status().State != Connecting {
			t.Errorf("%q %+v", w.failed, w.Status())
		}
	})
}

// The attempts are 1 s apart at first and 60 s at most, and begin again
// after a connection that worked.
//
// Requirements: 007/FR-008
func TestAttempts(t *testing.T) {
	const works = 9
	p := newPBX(t, nil, func(n int, c net.Conn, in *bufio.Reader) {
		if n == works {
			accept(c, in, welcome)
		}
	})
	w := watch(t, p.Addr().String(), nil, 0)
	for i, wait := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 1, 2} {
		w.until("an attempt", func() bool { return len(w.failed) == i+1 && w.clk.Pending() > 0 })
		w.clk.Advance(wait*time.Second - time.Millisecond)
		time.Sleep(2 * time.Millisecond) //aztarn:allow-sleep nothing says that no attempt was made
		if _, n := p.said(); n != i+1 {
			t.Fatalf("attempt %d before %d s", n, wait)
		}
		w.clk.Advance(time.Millisecond)
	}
	w.until("another", func() bool { return len(w.failed) == 11 })
	if len(w.notices) != 2 {
		t.Errorf("%d notices, want one for each time that it stopped", len(w.notices))
	}
}

// A platform that does not say the Call-ID of its channels, and one with
// more channels than the limit.
//
// Requirements: 007/FR-008, 007/FR-018
func TestSourceWithoutCallIDs(t *testing.T) {
	p := newPBX(t, nil, func(_ int, c net.Conn, in *bufio.Reader) {
		accept(c, in, welcome)
		out := bufio.NewWriter(c)
		for i := range MaxChannels + 100 {
			fmt.Fprintf(out, "Event: Newstate\r\nChannel: PJSIP/%d\r\nUniqueid: %d\r\nLinkedid: %d\r\n\r\n", i, i, i)
		}
		for i := range 3 {
			fmt.Fprintf(out, "Event: BridgeEnter\r\nChannel: PJSIP/%d\r\nUniqueid: %d\r\nLinkedid: %d\r\nBridgeUniqueid: b\r\n\r\n", i, i, i)
		}
		fmt.Fprint(out, "Event: Newstate\r\nUniqueid: a\r\nLinkedid: a\r\nChanVariable: SIPCALLID=a\r\n\r\nEvent: Newstate\r\nUniqueid: b\r\nLinkedid: a\r\nChanVariable: SIPCALLID=b\r\n\r\n")
		out.Flush()
		_, _ = io.Copy(io.Discard, in)
	})
	w := watch(t, p.Addr().String(), nil, 0)
	w.until("the last events", func() bool { return len(w.given) == 1 })
	if len(w.notices) != 1 || w.notices[0].Kind != NoticeWithoutCalls {
		t.Errorf("%+v", w.notices)
	}
}
