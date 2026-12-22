// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcp

import (
	"encoding/binary"
	"errors"
)

// Limits (spec 001 R-08).
const (
	MaxRawBytes  = 1500 // raw bytes kept per compound packet
	MaxReports   = 31   // report blocks kept per compound packet
	MaxSenders   = 4    // SR packets kept
	MaxReceivers = 4    // RR packets kept
	MaxCNAMEs    = 4
	MaxByes      = 31
	MaxVoIP      = 4
)

// Packet types.
const (
	TypeSR   = 200
	TypeRR   = 201
	TypeSDES = 202
	TypeBYE  = 203
	TypeAPP  = 204
	TypeXR   = 207
)

// Error is a parse failure with a stable reason, used as the label of
// rtcp_parse_errors_total.
type Error struct{ Reason string }

func (e *Error) Error() string { return "rtcp: " + e.Reason }

// Parse failure reasons.
var (
	ErrShort   = &Error{"short"}
	ErrVersion = &Error{"version"}
	ErrLength  = &Error{"length"}
	ErrFirst   = &Error{"first_not_report"} // RFC 3550: a compound starts with SR or RR
)

// Reason returns the label of err, or "other".
func Reason(err error) string {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Reason
	}
	return "other"
}

// ReportBlock is one reception report (RFC 3550 section 6.4.1).
type ReportBlock struct {
	Reporter     uint32 // SSRC of the SR or RR that carries the block
	SSRC         uint32 // source the block reports on
	FractionLost uint8  // fraction lost since the last report, in 1/256
	CumLost      int32  // cumulative packets lost (24-bit signed)
	HighestSeq   uint32 // extended highest sequence number received
	Jitter       uint32 // interarrival jitter, in timestamp units
	LSR          uint32 // middle 32 bits of the last SR NTP timestamp
	DLSR         uint32 // delay since last SR, in 1/65536 s
}

// SenderReport is the sender information of an SR.
type SenderReport struct {
	SSRC        uint32
	NTP         uint64
	RTPTime     uint32
	PacketCount uint32
	OctetCount  uint32
}

// CNAME is one SDES CNAME item.
type CNAME struct {
	SSRC  uint32
	CNAME []byte
}

// VoIPMetrics is an XR VoIP Metrics report block (RFC 3611 section 4.7).
type VoIPMetrics struct {
	Reporter, SSRC                 uint32
	LossRate, DiscardRate          uint8  // in 1/256
	BurstDensity, GapDensity       uint8  // in 1/256
	BurstDuration, GapDuration     uint16 // ms
	RoundTripDelay, EndSystemDelay uint16 // ms
	SignalLevel, NoiseLevel        int8   // dBm; 127 means unavailable
	RERL, Gmin                     uint8
	RFactor, ExtRFactor            uint8 // 127 means unavailable
	MOSLQ, MOSCQ                   uint8 // MOS × 10; 127 means unavailable
	RXConfig                       uint8
	JBNominal, JBMaximum, JBAbsMax uint16 // ms
}

// Compound is a parsed compound packet. Slices point into the input.
type Compound struct {
	Raw       []byte // up to MaxRawBytes of the input
	Truncated bool   // the input was longer than MaxRawBytes, or a limit was hit
	Encrypted bool   // SRTCP: only the first header was read

	FirstType uint8
	SSRC      uint32 // sender of the first packet

	senders   [MaxSenders]SenderReport
	nsr       int
	receivers int
	reports   [MaxReports]ReportBlock
	nrep      int
	cnames    [MaxCNAMEs]CNAME
	ncname    int
	byes      [MaxByes]uint32
	nbye      int
	voip      [MaxVoIP]VoIPMetrics
	nvoip     int
}

// Senders returns the SR sender information blocks.
func (c *Compound) Senders() []SenderReport { return c.senders[:c.nsr] }

// Reports returns the report blocks of every SR and RR.
func (c *Compound) Reports() []ReportBlock { return c.reports[:c.nrep] }

// CNAMEs returns the SDES CNAME items; other SDES items are skipped.
func (c *Compound) CNAMEs() []CNAME { return c.cnames[:c.ncname] }

// Byes returns the SSRCs of BYE packets.
func (c *Compound) Byes() []uint32 { return c.byes[:c.nbye] }

// VoIP returns the XR VoIP Metrics blocks.
func (c *Compound) VoIP() []VoIPMetrics { return c.voip[:c.nvoip] }

var be = binary.BigEndian

// Parse parses a compound packet into c. When encrypted is set (the flow
// is SRTCP), only the first header and sender SSRC are read, which are in
// clear text; the packet is kept raw.
func Parse(b []byte, c *Compound, encrypted bool) error {
	*c = Compound{Raw: b[:min(len(b), MaxRawBytes)], Truncated: len(b) > MaxRawBytes, Encrypted: encrypted}
	if len(b) < 8 {
		return ErrShort
	}
	if b[0]>>6 != 2 {
		return ErrVersion
	}
	c.FirstType, c.SSRC = b[1], be.Uint32(b[4:])
	if c.FirstType != TypeSR && c.FirstType != TypeRR {
		return ErrFirst
	}
	if encrypted {
		return nil
	}
	for len(b) > 0 {
		if len(b) < 4 {
			return ErrShort
		}
		if b[0]>>6 != 2 {
			return ErrVersion
		}
		count, pt := int(b[0]&0x1f), b[1]
		n := 4 * (int(be.Uint16(b[2:])) + 1)
		if n > len(b) {
			return ErrLength
		}
		body := b[4:n]
		if b[0]&0x20 != 0 { // padding, in the last packet only
			if len(body) == 0 || int(body[len(body)-1]) > len(body) {
				return ErrLength
			}
			body = body[:len(body)-int(body[len(body)-1])]
		}
		var err error
		switch pt {
		case TypeSR:
			err = c.sr(body, count)
		case TypeRR:
			err = c.rr(body, count)
		case TypeSDES:
			c.sdes(body, count)
		case TypeBYE:
			c.bye(body, count)
		case TypeXR:
			c.xr(body)
		}
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (c *Compound) sr(b []byte, count int) error {
	if len(b) < 24+24*count {
		return ErrLength
	}
	s := SenderReport{SSRC: be.Uint32(b), NTP: be.Uint64(b[4:]), RTPTime: be.Uint32(b[12:]), PacketCount: be.Uint32(b[16:]), OctetCount: be.Uint32(b[20:])}
	if c.nsr < MaxSenders {
		c.senders[c.nsr] = s
		c.nsr++
	} else {
		c.Truncated = true
	}
	c.blocks(s.SSRC, b[24:], count)
	return nil
}

func (c *Compound) rr(b []byte, count int) error {
	if len(b) < 4+24*count {
		return ErrLength
	}
	if c.receivers < MaxReceivers {
		c.receivers++
	} else {
		c.Truncated = true
	}
	c.blocks(be.Uint32(b), b[4:], count)
	return nil
}

func (c *Compound) blocks(reporter uint32, b []byte, count int) {
	for i := range count {
		if c.nrep == MaxReports {
			c.Truncated = true
			return
		}
		r := b[24*i:]
		cum := int32(be.Uint32(r[4:]) & 0xffffff)
		if cum&0x800000 != 0 {
			cum -= 1 << 24
		}
		c.reports[c.nrep] = ReportBlock{
			Reporter: reporter, SSRC: be.Uint32(r), FractionLost: r[4], CumLost: cum,
			HighestSeq: be.Uint32(r[8:]), Jitter: be.Uint32(r[12:]), LSR: be.Uint32(r[16:]), DLSR: be.Uint32(r[20:]),
		}
		c.nrep++
	}
}

// sdes keeps the CNAME of each chunk (RFC 3550 section 6.5).
func (c *Compound) sdes(b []byte, count int) {
	for range count {
		if len(b) < 4 {
			return
		}
		ssrc := be.Uint32(b)
		i := 4
		for i < len(b) && b[i] != 0 {
			if i+1 >= len(b) {
				return
			}
			typ, l := b[i], int(b[i+1])
			if i+2+l > len(b) {
				return
			}
			if typ == 1 {
				if c.ncname < MaxCNAMEs {
					c.cnames[c.ncname] = CNAME{ssrc, b[i+2 : i+2+l]}
					c.ncname++
				} else {
					c.Truncated = true
				}
			}
			i += 2 + l
		}
		// The item list ends with a zero byte and pads to 32 bits.
		i = (i + 4) &^ 3
		if i > len(b) {
			return
		}
		b = b[i:]
	}
}

func (c *Compound) bye(b []byte, count int) {
	for i := 0; i < count && 4*i+4 <= len(b); i++ {
		if c.nbye == MaxByes {
			c.Truncated = true
			return
		}
		c.byes[c.nbye] = be.Uint32(b[4*i:])
		c.nbye++
	}
}

// xr keeps VoIP Metrics blocks (block type 7, length 8 words).
func (c *Compound) xr(b []byte) {
	if len(b) < 4 {
		return
	}
	reporter := be.Uint32(b)
	b = b[4:]
	for len(b) >= 4 {
		bt, n := b[0], 4+4*int(be.Uint16(b[2:]))
		if n > len(b) {
			return
		}
		if bt == 7 && n == 36 {
			if c.nvoip == MaxVoIP {
				c.Truncated = true
			} else {
				v := b[4:]
				c.voip[c.nvoip] = VoIPMetrics{
					Reporter: reporter, SSRC: be.Uint32(v),
					LossRate: v[4], DiscardRate: v[5], BurstDensity: v[6], GapDensity: v[7],
					BurstDuration: be.Uint16(v[8:]), GapDuration: be.Uint16(v[10:]),
					RoundTripDelay: be.Uint16(v[12:]), EndSystemDelay: be.Uint16(v[14:]),
					SignalLevel: int8(v[16]), NoiseLevel: int8(v[17]), RERL: v[18], Gmin: v[19],
					RFactor: v[20], ExtRFactor: v[21], MOSLQ: v[22], MOSCQ: v[23], RXConfig: v[24],
					JBNominal: be.Uint16(v[26:]), JBMaximum: be.Uint16(v[28:]), JBAbsMax: be.Uint16(v[30:]),
				}
				c.nvoip++
			}
		}
		b = b[n:]
	}
}
