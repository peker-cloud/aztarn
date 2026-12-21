// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sdp

import (
	"bytes"
	"errors"
	"net/netip"
)

// Limits of the parser (spec 001 R-06).
const (
	MaxMedia      = 16 // media sections kept; more set Truncated
	MaxAttributes = 64 // attributes per section; more set Truncated
	MaxRTPMaps    = 16
	MaxSSRCs      = 8
	MaxFormats    = 32
)

// Parse errors.
var (
	ErrVersion    = errors.New("sdp: missing v=0")
	ErrConnection = errors.New("sdp: bad c= line")
	ErrMedia      = errors.New("sdp: bad m= line")
)

// Direction is the media direction attribute.
type Direction uint8

// Directions. The zero value means sendrecv, the RFC 4566 default.
const (
	SendRecv Direction = iota
	SendOnly
	RecvOnly
	Inactive
)

var dirNames = [...]string{"sendrecv", "sendonly", "recvonly", "inactive"}

func (d Direction) String() string { return dirNames[d] }

// RTPMap is one a=rtpmap attribute.
type RTPMap struct {
	PT        uint8
	Encoding  []byte
	ClockRate uint32
	Channels  uint8
}

// Media is one m= section with the attributes the agent uses.
type Media struct {
	Type     []byte     // audio, video, ...
	Port     uint16     // 0 closes the stream
	Proto    []byte     // RTP/AVP, RTP/SAVP, UDP/TLS/RTP/SAVPF, ...
	Addr     netip.Addr // media-level c=, else the session c=; invalid when not an IP
	Dir      Direction
	RTCPPort uint16     // a=rtcp; 0 means Port+1 unless RTCPMux
	RTCPAddr netip.Addr // address of a=rtcp, when given
	RTCPMux  bool

	Crypto      bool // a=crypto (SDES-SRTP)
	Fingerprint bool // a=fingerprint (DTLS-SRTP)

	formats [MaxFormats]uint8
	nfmt    int
	maps    [MaxRTPMaps]RTPMap
	nmaps   int
	ssrcs   [MaxSSRCs]uint32
	nssrc   int
	attrs   int
	dirSet  bool
}

// Formats returns the payload types of the m= line.
func (m *Media) Formats() []uint8 { return m.formats[:m.nfmt] }

// RTPMaps returns the a=rtpmap attributes.
func (m *Media) RTPMaps() []RTPMap { return m.maps[:m.nmaps] }

// SSRCs returns the distinct SSRCs of a=ssrc attributes.
func (m *Media) SSRCs() []uint32 { return m.ssrcs[:m.nssrc] }

// Secure reports whether the stream is SRTP or DTLS-SRTP.
func (m *Media) Secure() bool {
	return m.Crypto || m.Fingerprint || bytes.Contains(m.Proto, []byte("SAVP"))
}

// ClockRate returns the clock rate of a payload type from a=rtpmap, else
// from the RFC 3551 static table. ok is false when it is not known, and
// jitter is then reported as unknown.
func (m *Media) ClockRate(pt uint8) (rate uint32, ok bool) {
	for _, r := range m.RTPMaps() {
		if r.PT == pt && r.ClockRate > 0 {
			return r.ClockRate, true
		}
	}
	return StaticClockRate(pt)
}

// Session is a parsed SDP body. Slices point into the input. Reset by
// Parse, so one Session can be reused.
type Session struct {
	Addr      netip.Addr // session-level c=
	Dir       Direction  // session-level direction
	Truncated bool       // media sections or attributes beyond the limits were skipped
	media     [MaxMedia]Media
	n         int
}

// Media returns the media sections in order; the index is the media
// section index used to match offers and answers.
func (s *Session) Media() []Media { return s.media[:s.n] }

// Parse parses an SDP body into s.
func Parse(b []byte, s *Session) error {
	*s = Session{}
	var cur *Media
	skipping := false
	first := true
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		line = bytes.TrimRight(line, "\r \t")
		if len(line) == 0 {
			continue
		}
		if first {
			if !bytes.Equal(line, []byte("v=0")) {
				return ErrVersion
			}
			first = false
			continue
		}
		if len(line) < 2 || line[1] != '=' {
			continue // tolerate junk lines, as receivers do
		}
		typ, val := line[0], line[2:]
		switch typ {
		case 'm':
			if s.n == MaxMedia {
				s.Truncated, skipping, cur = true, true, nil
				continue
			}
			cur = &s.media[s.n]
			if err := parseMediaLine(val, cur); err != nil {
				return err
			}
			cur.Addr = s.Addr
			s.n++
		case 'c':
			if skipping {
				continue
			}
			addr, err := parseConnection(val)
			if err != nil {
				return err
			}
			if cur == nil {
				s.Addr = addr
			} else {
				cur.Addr = addr
			}
		case 'a':
			if skipping {
				continue
			}
			if cur == nil {
				if d, ok := direction(val); ok {
					s.Dir = d
				}
				continue
			}
			if cur.attrs == MaxAttributes {
				s.Truncated = true
				continue
			}
			cur.attrs++
			attribute(val, cur)
		}
	}
	if first {
		return ErrVersion
	}
	// Sections without their own direction inherit the session one.
	for i := range s.n {
		if !s.media[i].dirSet {
			s.media[i].Dir = s.Dir
		}
	}
	return nil
}

func direction(a []byte) (Direction, bool) {
	for i, n := range dirNames {
		if string(a) == n {
			return Direction(i), true
		}
	}
	return 0, false
}

func attribute(a []byte, m *Media) {
	if d, ok := direction(a); ok {
		m.Dir, m.dirSet = d, true
		return
	}
	name, val, _ := bytes.Cut(a, []byte(":"))
	switch string(name) {
	case "rtcp-mux":
		m.RTCPMux = true
	case "crypto":
		m.Crypto = true
	case "fingerprint":
		m.Fingerprint = true
	case "rtcp":
		// a=rtcp:53020 [IN IP4 192.0.2.1]
		f := fields(val)
		if len(f) == 0 {
			return
		}
		if p, ok := atou(f[0], 65535); ok {
			m.RTCPPort = uint16(p)
		}
		if len(f) == 4 {
			if addr, err := netip.ParseAddr(string(f[3])); err == nil {
				m.RTCPAddr = addr
			}
		}
	case "rtpmap":
		// a=rtpmap:97 opus/48000/2
		pt, enc, ok := bytes.Cut(val, []byte(" "))
		n, ok2 := atou(pt, 127)
		if !ok || !ok2 || m.nmaps == MaxRTPMaps {
			return
		}
		r := RTPMap{PT: uint8(n)}
		parts := bytes.SplitN(bytes.TrimSpace(enc), []byte("/"), 3)
		r.Encoding = parts[0]
		if len(parts) > 1 {
			if c, ok := atou(parts[1], 1<<32-1); ok {
				r.ClockRate = uint32(c)
			}
		}
		if len(parts) > 2 {
			if c, ok := atou(parts[2], 255); ok {
				r.Channels = uint8(c)
			}
		}
		m.maps[m.nmaps] = r
		m.nmaps++
	case "ssrc":
		id, _, _ := bytes.Cut(val, []byte(" "))
		n, ok := atou(id, 1<<32-1)
		if !ok || m.nssrc == MaxSSRCs {
			return
		}
		for _, s := range m.SSRCs() {
			if s == uint32(n) {
				return
			}
		}
		m.ssrcs[m.nssrc] = uint32(n)
		m.nssrc++
	}
}

// parseMediaLine parses "audio 49170[/2] RTP/AVP 0 8 97".
func parseMediaLine(v []byte, m *Media) error {
	f := fields(v)
	if len(f) < 3 {
		return ErrMedia
	}
	port, _, _ := bytes.Cut(f[1], []byte("/"))
	p, ok := atou(port, 65535)
	if !ok {
		return ErrMedia
	}
	m.Type, m.Port, m.Proto = f[0], uint16(p), f[2]
	for _, fm := range f[3:] {
		if pt, ok := atou(fm, 127); ok && m.nfmt < MaxFormats {
			m.formats[m.nfmt] = uint8(pt)
			m.nfmt++
		}
	}
	return nil
}

// parseConnection parses "IN IP4 192.0.2.1[/ttl[/n]]". A host name gives
// an invalid address and no error.
func parseConnection(v []byte) (netip.Addr, error) {
	f := fields(v)
	if len(f) != 3 || string(f[0]) != "IN" || (string(f[1]) != "IP4" && string(f[1]) != "IP6") {
		return netip.Addr{}, ErrConnection
	}
	host, _, _ := bytes.Cut(f[2], []byte("/"))
	addr, err := netip.ParseAddr(string(host))
	if err != nil {
		return netip.Addr{}, nil
	}
	if (string(f[1]) == "IP4") != addr.Is4() {
		return netip.Addr{}, ErrConnection
	}
	return addr, nil
}

// fields splits on spaces into a small fixed array, without allocating
// for lines of up to 40 fields.
func fields(v []byte) [][]byte {
	var buf [40][]byte
	out := buf[:0]
	for len(v) > 0 {
		i := bytes.IndexByte(v, ' ')
		if i < 0 {
			out = append(out, v)
			break
		}
		if i > 0 {
			out = append(out, v[:i])
		}
		v = v[i+1:]
	}
	return out
}

func atou(b []byte, maxV uint64) (uint64, bool) {
	if len(b) == 0 || len(b) > 10 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	return n, n <= maxV
}
