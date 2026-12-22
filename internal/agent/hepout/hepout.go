// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepout

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/hep"
)

// Defaults and timing (R-15).
const (
	DefaultQueueBytes = 1 << 20
	DialTimeout       = 5 * time.Second
	WriteTimeout      = 5 * time.Second
	BackoffMin        = time.Second
	BackoffMax        = 30 * time.Second
)

// Destination states, as the status socket shows them.
const (
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateDown       = "down"
)

// Record is one SIP message or RTCP report offered to the outputs. Its
// byte slices are only read during Offer.
type Record struct {
	Type          uint8 // hep.TypeSIP or hep.TypeRTCP
	Proto         uint8 // IP protocol: 17 UDP, 6 TCP
	Src, Dst      netip.AddrPort
	TsNs          int64
	CorrelationID []byte // the Call-ID of an RTCP report, when known
	Payload       []byte
}

// Encode returns the HEP v3 packet of r for a destination's node ID and
// password.
func Encode(r *Record, nodeID uint32, password string) ([]byte, error) {
	return hep.Encode(&hep.Packet{
		Version: 3, Proto: r.Proto,
		Src: r.Src.Addr().Unmap(), Dst: r.Dst.Addr().Unmap(), SrcPort: r.Src.Port(), DstPort: r.Dst.Port(),
		Time: time.Unix(0, r.TsNs), Type: r.Type, NodeID: nodeID, AuthKey: password,
		CorrelationID: string(r.CorrelationID), Payload: r.Payload,
	})
}

// Counters of one destination.
type Counters struct {
	Sent, Dropped, Errors uint64
	State                 string
}

// Destination is one HEP output: its own goroutine, queue and counters.
// A destination that is down or slow never slows the pipeline: Offer only
// appends to the bounded queue, dropping the oldest packets.
type Destination struct {
	cfg  config.HEPDestination
	log  *slog.Logger
	sip  bool
	rtcp bool

	mu    sync.Mutex
	queue [][]byte
	bytes int
	max   int
	ready chan struct{}

	sent, dropped, errs *metrics.Counter
	state               atomic.Pointer[string]
	cancel              context.CancelFunc
	done                chan struct{}

	// Dial is the dialer (tests replace it); nil dials the network.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// New returns a stopped destination.
func New(cfg config.HEPDestination, reg *metrics.Registry, log *slog.Logger) *Destination {
	if reg == nil {
		reg = metrics.New()
	}
	if log == nil {
		log = slog.Default()
	}
	d := &Destination{
		cfg: cfg, log: log, max: int(cfg.QueueBytes), ready: make(chan struct{}, 1),
		sent: reg.Counter("hep_sent_total", cfg.Name), dropped: reg.Counter("hep_dropped_total", cfg.Name),
		errs: reg.Counter("hep_errors_total", cfg.Name),
	}
	if d.max <= 0 {
		d.max = DefaultQueueBytes
	}
	send := cfg.Send
	if len(send) == 0 {
		send = []string{"sip", "rtcp"}
	}
	d.sip, d.rtcp = slices.Contains(send, "sip"), slices.Contains(send, "rtcp")
	d.setState(StateConnecting)
	return d
}

// Name returns the destination's name.
func (d *Destination) Name() string { return d.cfg.Name }

func (d *Destination) setState(s string) { d.state.Store(&s) }

// Counters returns the destination's counters and state.
func (d *Destination) Counters() Counters {
	return Counters{Sent: d.sent.Value(), Dropped: d.dropped.Value(), Errors: d.errs.Value(), State: *d.state.Load()}
}

// Offer encodes r and queues it without waiting. When the queue is over
// queue_bytes the oldest packets are dropped and counted.
func (d *Destination) Offer(r *Record) {
	switch {
	case r.Type == hep.TypeSIP && !d.sip, r.Type == hep.TypeRTCP && !d.rtcp:
		return
	}
	b, err := Encode(r, d.cfg.NodeID, d.cfg.Password)
	if err != nil {
		d.errs.Inc()
		return
	}
	d.mu.Lock()
	d.queue = append(d.queue, b)
	d.bytes += len(b)
	n := 0
	for d.bytes > d.max && len(d.queue) > 1 {
		d.bytes -= len(d.queue[0])
		d.queue[0] = nil
		d.queue = d.queue[1:]
		n++
	}
	d.mu.Unlock()
	if n > 0 {
		d.dropped.Add(uint64(n))
	}
	select {
	case d.ready <- struct{}{}:
	default:
	}
}

// Queued returns the number of packets and bytes waiting.
func (d *Destination) Queued() (int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.queue), d.bytes
}

func (d *Destination) pop() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.queue) == 0 {
		return nil
	}
	b := d.queue[0]
	d.queue[0] = nil
	d.queue = d.queue[1:]
	d.bytes -= len(b)
	return b
}

// Start runs the destination's goroutine until Stop or ctx ends.
func (d *Destination) Start(ctx context.Context) {
	ctx, d.cancel = context.WithCancel(ctx)
	d.done = make(chan struct{})
	go func() {
		defer close(d.done)
		d.run(ctx)
	}()
}

// Stop ends the goroutine and waits for it.
func (d *Destination) Stop() {
	if d.cancel != nil {
		d.cancel()
		<-d.done
	}
}

func (d *Destination) run(ctx context.Context) {
	backoff := time.Duration(0)
	for ctx.Err() == nil {
		d.setState(StateConnecting)
		conn, err := d.connect(ctx)
		if err != nil {
			d.setState(StateDown)
			d.errs.Inc()
			backoff = min(max(2*backoff, BackoffMin), BackoffMax)
			d.log.Warn("hep destination", "destination", d.cfg.Name, "address", d.cfg.Address, "error", err, "retry_in", backoff.String())
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			continue
		}
		d.setState(StateConnected)
		backoff = 0
		err = d.send(ctx, conn)
		conn.Close()
		if ctx.Err() != nil {
			return
		}
		d.setState(StateDown)
		d.log.Warn("hep destination", "destination", d.cfg.Name, "address", d.cfg.Address, "error", err)
	}
}

// send writes queued packets until a write fails or ctx ends.
func (d *Destination) send(ctx context.Context, conn net.Conn) error {
	for {
		b := d.pop()
		if b == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-d.ready:
				continue
			}
		}
		conn.SetWriteDeadline(time.Now().Add(WriteTimeout))
		if _, err := conn.Write(b); err != nil {
			// The packet is lost with the connection (counted as an error;
			// dropped counts only the full queue).
			d.errs.Inc()
			if d.cfg.Transport == "udp" {
				// A refused datagram (ICMP) is reported on a later write;
				// the socket stays usable.
				continue
			}
			return err
		}
		d.sent.Inc()
	}
}

func (d *Destination) connect(ctx context.Context) (net.Conn, error) {
	dial := d.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: DialTimeout, KeepAlive: 30 * time.Second}).DialContext
	}
	ctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	switch d.cfg.Transport {
	case "udp":
		return dial(ctx, "udp", d.cfg.Address)
	case "tcp":
		return dial(ctx, "tcp", d.cfg.Address)
	case "tls":
		cfg, err := d.tlsConfig()
		if err != nil {
			return nil, err
		}
		raw, err := dial(ctx, "tcp", d.cfg.Address)
		if err != nil {
			return nil, err
		}
		c := tls.Client(raw, cfg)
		if err := c.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		return c, nil
	}
	return nil, fmt.Errorf("hep: transport %q", d.cfg.Transport)
}

func (d *Destination) tlsConfig() (*tls.Config, error) {
	host, _, err := net.SplitHostPort(d.cfg.Address)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	if d.cfg.CAFile != "" {
		pem, err := os.ReadFile(d.cfg.CAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("hep: ca_file holds no certificate")
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}

// Set is the configured destinations. Offer and Apply run on the pipeline
// goroutine; Status may run anywhere.
type Set struct {
	ctx   context.Context
	reg   *metrics.Registry
	log   *slog.Logger
	dests atomic.Pointer[[]*Destination]
	// Dial is passed to new destinations (tests).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// NewSet returns an empty set; Start begins it with the destinations.
func NewSet(reg *metrics.Registry, log *slog.Logger) *Set {
	s := &Set{reg: reg, log: log}
	s.dests.Store(&[]*Destination{})
	return s
}

// Start starts the destinations of cfgs.
func (s *Set) Start(ctx context.Context, cfgs []config.HEPDestination) {
	s.ctx = ctx
	s.Apply(cfgs)
}

// Apply makes the running destinations match cfgs (SIGHUP): unchanged
// destinations keep running with their queues; changed ones restart.
func (s *Set) Apply(cfgs []config.HEPDestination) {
	if s.ctx == nil {
		return
	}
	old := map[string]*Destination{}
	for _, d := range *s.dests.Load() {
		old[d.cfg.Name] = d
	}
	next := []*Destination{}
	for _, c := range cfgs {
		if d, ok := old[c.Name]; ok && reflect.DeepEqual(d.cfg, c) {
			next = append(next, d)
			delete(old, c.Name)
			continue
		}
		d := New(c, s.reg, s.log)
		d.Dial = s.Dial
		d.Start(s.ctx)
		next = append(next, d)
	}
	s.dests.Store(&next)
	for _, d := range old {
		go d.Stop() // never wait on the pipeline goroutine
	}
}

// Len returns the number of destinations.
func (s *Set) Len() int { return len(*s.dests.Load()) }

// Offer offers r to every destination.
func (s *Set) Offer(r *Record) {
	for _, d := range *s.dests.Load() {
		d.Offer(r)
	}
}

// Destinations returns the running destinations.
func (s *Set) Destinations() []*Destination { return *s.dests.Load() }

// Stop stops every destination.
func (s *Set) Stop() {
	for _, d := range *s.dests.Load() {
		d.Stop()
	}
}
