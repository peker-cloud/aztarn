// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// Bounds of the copy to syslog (data-model.md Bounds).
const (
	MaxQueued     = 10_000
	syslogTime    = 5 * time.Second
	firstWait     = time.Second
	longestWait   = time.Minute
	tellEvery     = time.Hour
	maxDatagram   = 8 << 10
	maxHostname   = 255
	facilityAudit = 13 // RFC 5424: log audit
	severityInfo  = 6
	severityWarn  = 4
)

// Server is where the records are sent; without Network, nowhere.
type Server struct {
	Network string // udp, tcp or tls
	Address string // host and port
	Host    string // name in the certificate
	CAFile  string // instead of the authorities of the system
}

// Forwarder sends a copy of each record to a syslog server, in the format of
// RFC 5424. The files are the record: nothing waits for the server, and what
// it does not take in time is counted and told.
type Forwarder struct {
	Server  func() Server // follows the configuration
	Clock   clock.Clock
	Metrics *metrics.Registry
	Event   func(observe.Event)

	once  sync.Once
	queue chan message

	mu      sync.Mutex
	dropped uint64 // since it was told
	told    time.Time
}

type message struct {
	at     time.Time
	record string
	result string
	value  any
}

func (f *Forwarder) lines() chan message {
	f.once.Do(func() { f.queue = make(chan message, MaxQueued) })
	return f.queue
}

// Administrative takes a record of an administrative action.
func (f *Forwarder) Administrative(r admin.Record) { //nolint:gocritic // a hook of FileSink
	f.take(message{r.At, Administrative, r.Result, r})
}

// Access takes a record of an access.
func (f *Forwarder) Access(r accesslog.Record) { //nolint:gocritic // a hook of Log
	f.take(message{r.At, Access, string(r.Result), r})
}

func (f *Forwarder) take(m message) {
	if f.Server().Network == "" {
		return
	}
	select {
	case f.lines() <- m:
	default:
		f.lost(1)
	}
}

// lost counts records that are not sent, and tells it once an hour.
func (f *Forwarder) lost(n uint64) {
	f.Metrics.Counter("collector_audit_forward_dropped_total").Add(n)
	now := f.Clock.Now()
	f.mu.Lock()
	f.dropped += n
	tell := uint64(0)
	if f.told.IsZero() || now.Sub(f.told) >= tellEvery {
		tell, f.dropped, f.told = f.dropped, 0, now
	}
	f.mu.Unlock()
	if tell > 0 {
		f.Event(observe.Event{Type: observe.EventRecordsNotForwarded, Value: float64(tell), Unit: "items"})
	}
}

// Run sends until ctx ends.
func (f *Forwarder) Run(ctx context.Context) {
	host := hostname()
	var c *connection
	defer func() { c.close() }()
	for {
		var m message
		select {
		case <-ctx.Done():
			return
		case m = <-f.lines():
		}
		text := m.text(host)
		for wait := firstWait; ; wait = min(2*wait, longestWait) {
			to := f.Server()
			if to.Network == "" { // turned off meanwhile
				break
			}
			if c == nil || c.to != to || c.ended() {
				c.close()
				c, _ = dial(ctx, to) // tried again
			}
			if c != nil && c.send(text) == nil {
				break
			}
			c.close()
			c = nil
			t := f.Clock.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C():
			}
		}
	}
}

// hostname is that of the header, or the nil value of RFC 5424.
func hostname() string {
	name, err := os.Hostname()
	name = strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' {
			return -1
		}
		return r
	}, name)
	if err != nil || name == "" || len(name) > maxHostname {
		return "-"
	}
	return name
}

// text is the record in one line: JSON has no line end inside.
func (m *message) text(host string) []byte {
	severity := severityInfo
	if m.result != admin.ResultOK && m.result != string(accesslog.Partial) {
		severity = severityWarn
	}
	b, err := json.Marshal(m.value)
	if err != nil { // no record is like that
		b = []byte("{}")
	}
	return fmt.Appendf(nil, "<%d>1 %s %s aztarn %d %s - %s", facilityAudit*8+severity, m.at.UTC().Format("2006-01-02T15:04:05.000000Z"), host, os.Getpid(), m.record, b)
}

// connection to a server.
type connection struct {
	to   Server
	conn net.Conn
	gone chan struct{} // closed when the server closed it
}

func dial(ctx context.Context, to Server) (*connection, error) {
	d := &net.Dialer{Timeout: syslogTime}
	ctx, cancel := context.WithTimeout(ctx, syslogTime)
	defer cancel()
	network := to.Network
	if network == "tls" {
		network = "tcp"
	}
	conn, err := d.DialContext(ctx, network, to.Address)
	if err != nil {
		return nil, err
	}
	if to.Network == "tls" {
		c := &tls.Config{ServerName: to.Host, MinVersion: tls.VersionTLS12}
		if to.CAFile != "" {
			pem, err := os.ReadFile(to.CAFile)
			if c.RootCAs = x509.NewCertPool(); err != nil || !c.RootCAs.AppendCertsFromPEM(pem) {
				_ = conn.Close()
				return nil, errors.Join(errors.New("audit.syslog.ca_file"), err)
			}
		}
		t := tls.Client(conn, c)
		if err := t.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, err
		}
		conn = t
	}
	out := &connection{to: to, conn: conn, gone: make(chan struct{})}
	if to.Network == "udp" {
		return out, nil
	}
	// A server says nothing: what can be read is that it closed.
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		close(out.gone)
	}()
	return out, nil
}

func (c *connection) ended() bool {
	select {
	case <-c.gone:
		return true
	default:
		return false
	}
}

func (c *connection) close() {
	if c != nil {
		_ = c.conn.Close()
	}
}

// send writes one message: a datagram, or its length and it (RFC 6587).
func (c *connection) send(text []byte) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(syslogTime)); err != nil {
		return err
	}
	if c.to.Network == "udp" {
		if len(text) > maxDatagram {
			for text = text[:maxDatagram]; !utf8.Valid(text[len(text)-min(4, len(text)):]) && len(text) > 0; {
				text = text[:len(text)-1]
			}
		}
	} else {
		text = append(append([]byte(strconv.Itoa(len(text))), ' '), text...)
	}
	_, err := c.conn.Write(text)
	return err
}
