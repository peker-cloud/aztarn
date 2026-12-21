// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package replay

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// HEPOptions configure the HEP sink (--hep).
type HEPOptions struct {
	URL      string // udp://host:port, tcp://host:port or tls://host:port
	NodeID   uint32
	NodeName string
	Password string
	WithRTP  bool        // --hep-rtp
	TLS      *tls.Config // for tls://
	StartAt  time.Time   // wall-clock time of the first packet; zero means now
	Clock    clock.Clock
	// Dial opens the connection; tests replace it. Default net.Dial.
	Dial func(network, addr string) (net.Conn, error)
}

type hepSink struct {
	o      HEPOptions
	conn   net.Conn
	reasm  *netpkt.Reassembler
	first  time.Time
	origin time.Time
	target string
}

// NewHEPSink connects to the collector. A connection failure gives
// AZ-2130 (exit 3).
func NewHEPSink(o HEPOptions) (Sink, error) {
	u, err := url.Parse(o.URL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("--hep: %q is not scheme://host:port", o.URL)
	}
	if o.Dial == nil {
		o.Dial = func(n, a string) (net.Conn, error) { return net.DialTimeout(n, a, 10*time.Second) }
	}
	if o.Clock == nil {
		o.Clock = clock.Real()
	}
	network := u.Scheme
	switch u.Scheme {
	case "udp", "tcp":
	case "tls":
		network = "tcp"
	default:
		return nil, fmt.Errorf("--hep: scheme %q is not udp, tcp or tls", u.Scheme)
	}
	conn, err := o.Dial(network, u.Host)
	if err != nil {
		return nil, errcode.Wrap(errcode.ReplaySinkConnect, err, o.URL)
	}
	if u.Scheme == "tls" {
		cfg := o.TLS
		if cfg == nil {
			cfg = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		if cfg.ServerName == "" {
			cfg = cfg.Clone()
			cfg.ServerName = u.Hostname()
		}
		tc := tls.Client(conn, cfg)
		if err := tc.Handshake(); err != nil {
			conn.Close()
			return nil, errcode.Wrap(errcode.ReplaySinkConnect, err, o.URL)
		}
		conn = tc
	}
	return &hepSink{o: o, conn: conn, reasm: netpkt.NewReassembler(256), target: o.URL}, nil
}

// Send wraps SIP and RTCP (and RTP with --hep-rtp) in HEP v3. The HEP time
// is the capture time moved so that the first packet is at StartAt.
func (s *hepSink) Send(f *Frame) error {
	p, err := netpkt.Decode(f.LinkType, f.Data)
	if err != nil {
		return nil // not IP: nothing to send
	}
	if p.IP.Fragment {
		if p, err = s.reasm.Add(p); err != nil || p == nil {
			return nil
		}
	}
	typ := hep.PayloadType(p.Payload)
	if typ == 0 || typ == hep.TypeRTP && !s.o.WithRTP {
		return nil
	}
	if s.first.IsZero() {
		s.first = f.Time
		s.origin = s.o.StartAt
		if s.origin.IsZero() {
			s.origin = s.o.Clock.Now()
		}
	}
	h, ok := hep.FromPacket(p, s.origin.Add(f.Time.Sub(s.first)), typ)
	if !ok {
		return nil
	}
	h.NodeID, h.NodeName, h.AuthKey = s.o.NodeID, s.o.NodeName, s.o.Password
	b, err := hep.Encode(h)
	if err != nil {
		return nil // too large for HEP: skipped
	}
	if _, err := s.conn.Write(b); err != nil {
		return errcode.Wrap(errcode.ReplaySinkRejected, err, s.target)
	}
	return nil
}

func (s *hepSink) Close() error { return s.conn.Close() }
