// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

const (
	certificateEvery  = time.Minute
	certificateNotice = 14 * 24 * time.Hour
)

// certificate is the pair that encrypts the API (data-model.md
// Certificate). New files are used without a restart.
type certificate struct {
	files func() (cert, key string)
	clk   clock.Clock
	reg   *metrics.Registry
	event func(observe.Event)

	inUse atomic.Pointer[tls.Certificate]

	mu                        sync.Mutex
	certPath, keyPath         string // of the pair in use
	certModified, keyModified time.Time
	notAfter                  time.Time
	loadError                 error
	reported                  string // the load error that has its event
	noticed                   string // why the end of notAfter has its event
}

// openCertificate loads the first pair: without one the API does not start.
func openCertificate(files func() (string, string), clk clock.Clock, reg *metrics.Registry, event func(observe.Event)) (*certificate, error) {
	c := &certificate{files: files, clk: clk, reg: reg, event: event}
	if c.look(true); c.loadError != nil {
		return nil, errcode.New(errcode.APICertificateUnusable, c.loadError.Error())
	}
	return c, nil
}

func (c *certificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) { return c.inUse.Load(), nil }

// look loads the files when one of them changed. A pair that does not load
// leaves the previous one in use. The two files are not replaced at the
// same time, so its event waits for the next look, unless now.
func (c *certificate) look(now bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cert, key := c.files()
	if cert == "" && c.inUse.Load() != nil {
		cert, key = c.certPath, c.keyPath // to stop encrypting takes a restart
	}
	failedBefore := c.loadError != nil
	c.loadError = c.load(cert, key)
	switch {
	case c.loadError == nil:
		c.reported = ""
	case c.inUse.Load() != nil && (now || failedBefore) && c.reported != c.loadError.Error():
		c.reported = c.loadError.Error()
		c.event(observe.Event{Type: observe.EventCertificateUnusable, Subject: "api", Detail: c.reported})
	}
	if c.inUse.Load() != nil {
		c.expiry()
	}
}

func (c *certificate) load(certPath, keyPath string) error {
	certInfo, err := os.Stat(certPath)
	if err != nil {
		return err
	}
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		return err
	}
	if certPath == c.certPath && keyPath == c.keyPath && certInfo.ModTime().Equal(c.certModified) && keyInfo.ModTime().Equal(c.keyModified) {
		return nil
	}
	if m := keyInfo.Mode().Perm(); runtime.GOOS != "windows" && m&0o007 != 0 {
		return fmt.Errorf("file %s has mode %04o; others must not have access to it", keyPath, m)
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return err
	}
	if pair.Leaf == nil {
		if pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return err
		}
	}
	c.inUse.Store(&pair)
	c.certPath, c.keyPath = certPath, keyPath
	c.certModified, c.keyModified = certInfo.ModTime(), keyInfo.ModTime()
	if !pair.Leaf.NotAfter.Equal(c.notAfter) {
		c.notAfter, c.noticed = pair.Leaf.NotAfter, ""
	}
	return nil
}

// expiry raises one event when 14 days are left, and one after the end.
func (c *certificate) expiry() {
	c.reg.Gauge("collector_api_certificate_expiry_timestamp_seconds").Set(float64(c.notAfter.Unix()))
	left := c.notAfter.Sub(c.clk.Now())
	why := ""
	switch {
	case left <= 0:
		why = "expired"
	case left <= certificateNotice:
		why = "expiring"
	}
	if why == "" || why == c.noticed {
		return
	}
	c.noticed = why
	c.event(observe.Event{
		Type: observe.EventCertificateExpiring, Subject: "api", Reason: why, Unit: "days",
		Value: left.Hours() / 24, Threshold: certificateNotice.Hours() / 24, Detail: "valid until " + c.notAfter.UTC().Format(time.RFC3339),
	})
}

func (c *certificate) run(ctx context.Context) {
	t := c.clk.NewTicker(certificateEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			c.look(false)
		}
	}
}

// listener closes the connections that the API does not accept: those over
// api.max_connections, and, without a certificate, those that come neither
// from a declared proxy nor, when none is declared, from this host.
type listener struct {
	net.Listener
	s         *Server
	encrypted bool
	open      atomic.Int64
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		cfg := l.s.o.Config()
		if n := l.open.Add(1); n > int64(cfg.MaxConnections) || !l.accepts(remote(c.RemoteAddr().String()), cfg.TrustedProxies) {
			l.open.Add(-1)
			_ = c.Close()
			l.s.o.Metrics.Counter("collector_api_refused_total", "connections").Inc()
			continue
		}
		gauge := l.s.o.Metrics.Gauge("collector_api_connections")
		gauge.Set(float64(l.open.Load()))
		return &conn{Conn: c, closed: sync.OnceFunc(func() { gauge.Set(float64(l.open.Add(-1))) })}, nil
	}
}

func (l *listener) accepts(from netip.Addr, proxies []string) bool {
	switch {
	case l.encrypted:
		return true
	case len(proxies) > 0:
		return trusted(from, proxies)
	}
	return from.IsLoopback()
}

type conn struct {
	net.Conn
	closed func()
}

func (c *conn) Close() error {
	c.closed()
	return c.Conn.Close()
}

// remote reads an address with or without its port.
func remote(s string) netip.Addr {
	s = strings.TrimSpace(s)
	if p, err := netip.ParseAddrPort(s); err == nil {
		return p.Addr().Unmap().WithZone("")
	}
	a, _ := netip.ParseAddr(strings.Trim(s, "[]"))
	return a.Unmap().WithZone("")
}

func trusted(a netip.Addr, proxies []string) bool {
	for _, p := range proxies {
		if x, err := config.ParseProxy(p); err == nil && x.Contains(a) {
			return true
		}
	}
	return false
}

var errPlain = errors.New("the proxy did not state that its client used HTTPS")

// client returns the address of who made a request. The headers of a proxy
// count only when it is declared, and it must state that its client used
// HTTPS.
func client(r *http.Request, proxies []string) (netip.Addr, error) {
	from := remote(r.RemoteAddr)
	if !trusted(from, proxies) {
		return from, nil
	}
	proto := strings.Split(strings.Join(r.Header.Values("X-Forwarded-Proto"), ","), ",")
	var err error
	if !strings.EqualFold(strings.TrimSpace(proto[len(proto)-1]), "https") {
		err = errcode.Wrap(errcode.APINotEncrypted, errPlain)
	}
	// Each proxy adds the address that it saw at the end. What is before the
	// first one that is not ours can be written by anybody.
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a := remote(hops[i])
		if !a.IsValid() {
			break
		}
		if from = a; !trusted(a, proxies) {
			break
		}
	}
	return from, err
}
