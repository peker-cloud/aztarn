// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtp

import (
	"math"
	"time"
)

// RFC 3550 Appendix A.1 constants.
const (
	MaxDropout    = 3000
	MaxMisorder   = 100
	MinSequential = 2
	seqMod        = 1 << 16
)

// Bounds of the history kept per flow (data-model.md, Media flow).
const (
	MaxSSRCHistory = 8
	RecentSilences = 16
)

// SSRCSegment is one entry of the SSRC history.
type SSRCSegment struct {
	SSRC    uint32
	FirstAt int64 // ns since the Unix epoch
	Packets uint64
}

// Silence is a gap between consecutive packets longer than the threshold.
type Silence struct {
	Start  int64 // ns, the time of the packet before the gap
	Length time.Duration
}

// Stats are the per-direction statistics of one RTP flow (FR-011). The
// sequence and jitter state belong to the current SSRC segment; the
// totals are kept across segments. Update never allocates.
type Stats struct {
	SilenceThreshold time.Duration

	Packets     uint64
	Bytes       uint64 // as seen on the wire
	FirstAt     int64  // ns
	LastAt      int64  // ns
	SSRC        uint32
	PayloadType uint8
	PTChanges   uint32
	Duplicates  uint64
	OutOfOrder  uint64

	SilenceCount   uint32
	SilenceTotal   time.Duration
	SilenceLongest time.Duration
	recent         [RecentSilences]Silence
	nrecent        int // total recorded; the ring holds the last 16

	history      [MaxSSRCHistory]SSRCSegment
	nhistory     int
	SSRCOverflow uint32 // SSRC changes not kept in the history

	// Sequence state of the current segment (RFC 3550 A.1).
	maxSeq    uint16
	cycles    uint32
	baseSeq   uint32
	badSeq    uint32
	probation int
	received  uint64
	// Totals of earlier segments and restarts.
	priorExpected uint64
	priorReceived uint64
	// Received sequence numbers: bit i is extended max − i.
	window  [2]uint64
	run     uint32 // missing numbers in a row that left the window
	maxRun  uint32
	started bool // the segment left probation

	// Jitter (RFC 3550 6.4.1), in timestamp units.
	jitter      float64
	jitterKnown bool
	lastTransit float64
	haveTransit bool
	clockRate   uint32
}

// Update adds one packet observed at ns since the Unix epoch.
func (s *Stats) Update(at int64, h *Header, wireLen int, clockRate uint32) {
	if s.Packets == 0 {
		s.FirstAt, s.SSRC, s.PayloadType = at, h.SSRC, h.PayloadType
		s.addHistory(h.SSRC, at)
		s.newSource(h.Seq)
	} else {
		if gap := time.Duration(at - s.LastAt); s.SilenceThreshold > 0 && gap > s.SilenceThreshold {
			s.silence(s.LastAt, gap)
		}
		if h.SSRC != s.SSRC {
			s.closeSegment()
			s.SSRC = h.SSRC
			s.addHistory(h.SSRC, at)
			s.newSource(h.Seq)
		}
		if h.PayloadType != s.PayloadType {
			s.PTChanges++
			s.PayloadType = h.PayloadType
		}
	}
	s.Packets++
	s.Bytes += uint64(wireLen)
	s.LastAt = at
	if s.nhistory > 0 && s.history[s.nhistory-1].SSRC == h.SSRC {
		s.history[s.nhistory-1].Packets++
	}
	if s.updateSeq(h.Seq) {
		s.updateJitter(at, h.Timestamp, clockRate)
	}
}

func (s *Stats) addHistory(ssrc uint32, at int64) {
	if s.nhistory == MaxSSRCHistory {
		s.SSRCOverflow++
		return
	}
	s.history[s.nhistory] = SSRCSegment{SSRC: ssrc, FirstAt: at}
	s.nhistory++
}

// newSource starts a segment on probation (RFC 3550 A.1, source init).
func (s *Stats) newSource(seq uint16) {
	s.initSeq(seq)
	s.maxSeq = seq - 1
	s.probation = MinSequential
	s.started = false
	s.haveTransit, s.jitter, s.jitterKnown = false, 0, false
}

func (s *Stats) initSeq(seq uint16) {
	s.baseSeq = uint32(seq)
	s.maxSeq = seq
	s.badSeq = seqMod + 1
	s.cycles = 0
	s.received = 0
	s.window = [2]uint64{^uint64(0), ^uint64(0)} // nothing before base is missing
	s.run = 0
}

// closeSegment moves the current segment into the totals.
func (s *Stats) closeSegment() {
	if s.started {
		s.priorExpected += s.segExpected()
		s.priorReceived += s.received
		s.maxRun = max(s.maxRun, s.windowRun())
	}
	s.started = false
}

func (s *Stats) extMax() uint32 { return s.cycles + uint32(s.maxSeq) }

func (s *Stats) segExpected() uint64 {
	return uint64(s.extMax()) - uint64(s.baseSeq) + 1
}

// updateSeq follows RFC 3550 A.1 and reports whether the packet counts
// as received (not a duplicate, not on probation, not a jump).
func (s *Stats) updateSeq(seq uint16) bool {
	udelta := seq - s.maxSeq
	if s.probation > 0 {
		if seq == s.maxSeq+1 {
			s.probation--
			s.maxSeq = seq
			if s.probation == 0 {
				s.initSeq(seq)
				s.started = true
				s.received++
				s.window[0] |= 1
				return true
			}
		} else {
			s.probation = MinSequential - 1
			s.maxSeq = seq
		}
		return false
	}
	switch {
	case udelta == 0:
		s.Duplicates++
		return false
	case udelta < MaxDropout:
		if seq < s.maxSeq {
			s.cycles += seqMod
		}
		s.advance(uint32(udelta))
		s.maxSeq = seq
	case uint32(udelta) <= seqMod-MaxMisorder:
		// A large jump: a restart when two packets agree.
		if uint32(seq) == s.badSeq {
			s.closeSegment()
			s.initSeq(seq)
			s.started = true
			s.window[0] |= 1
		} else {
			s.badSeq = (uint32(seq) + 1) & (seqMod - 1)
			return false
		}
	default:
		// Behind the highest number: a duplicate or a late packet.
		k := uint32(s.maxSeq - seq)
		if k < 128 {
			w, b := k/64, k%64
			if s.window[w]&(1<<b) != 0 {
				s.Duplicates++
				return false
			}
			s.window[w] |= 1 << b
		}
		s.OutOfOrder++
	}
	s.received++
	return true
}

// advance moves the window forward by d numbers and marks the new
// highest as received. Numbers leaving the window are final and update
// the longest run of missing numbers.
func (s *Stats) advance(d uint32) {
	leaving := min(d, 128)
	for i := range leaving {
		bit := 127 - i // oldest first
		if s.window[bit/64]&(1<<(bit%64)) == 0 {
			s.run++
		} else {
			s.maxRun = max(s.maxRun, s.run)
			s.run = 0
		}
	}
	if d > 128 {
		s.run += d - 128 // skipped numbers that never entered the window
	}
	switch {
	case d >= 128:
		s.window = [2]uint64{}
	case d >= 64:
		s.window[1], s.window[0] = s.window[0]<<(d-64), 0
	default:
		s.window[1] = s.window[1]<<d | s.window[0]>>(64-d)
		s.window[0] <<= d
	}
	s.window[0] |= 1
}

// windowRun returns the longest run of missing numbers, including those
// still in the window.
func (s *Stats) windowRun() uint32 {
	best, run := s.maxRun, s.run
	for i := 127; i >= 0; i-- {
		if s.window[i/64]&(1<<(i%64)) == 0 {
			run++
		} else {
			best = max(best, run)
			run = 0
		}
	}
	return max(best, run)
}

func (s *Stats) updateJitter(at int64, ts uint32, rate uint32) {
	if rate == 0 {
		return
	}
	if rate != s.clockRate {
		s.clockRate, s.haveTransit = rate, false
	}
	arrival := float64(at-s.FirstAt) * float64(rate) / 1e9
	// The transit is kept modulo 2^32 like the timestamp, so a timestamp
	// wraparound does not show as a jump.
	transit := arrival - float64(ts)
	if s.haveTransit {
		d := transit - s.lastTransit
		d = math.Mod(d+2147483648, 4294967296)
		if d < 0 {
			d += 4294967296
		}
		d -= 2147483648
		s.jitter += (math.Abs(d) - s.jitter) / 16
		s.jitterKnown = true
	}
	s.lastTransit, s.haveTransit = transit, true
}

func (s *Stats) silence(start int64, gap time.Duration) {
	s.SilenceCount++
	s.SilenceTotal += gap
	s.SilenceLongest = max(s.SilenceLongest, gap)
	s.recent[s.nrecent%RecentSilences] = Silence{Start: start, Length: gap}
	s.nrecent++
}

// Expected returns the packets expected from the sequence numbers, over
// every segment.
func (s *Stats) Expected() uint64 {
	if !s.started {
		return s.priorExpected
	}
	return s.priorExpected + s.segExpected()
}

// Received returns the packets counted as received: no duplicates, no
// packets on probation.
func (s *Stats) Received() uint64 {
	if !s.started {
		return s.priorReceived
	}
	return s.priorReceived + s.received
}

// Lost returns expected minus received, never negative.
func (s *Stats) Lost() uint64 {
	e, r := s.Expected(), s.Received()
	if r >= e {
		return 0
	}
	return e - r
}

// MaxBurstLoss returns the longest run of missing sequence numbers.
func (s *Stats) MaxBurstLoss() uint32 {
	if !s.started {
		return s.maxRun
	}
	return s.windowRun()
}

// ExtHighestSeq returns the extended highest sequence number of the
// current segment.
func (s *Stats) ExtHighestSeq() uint32 { return s.extMax() }

// BaseSeq returns the first sequence number of the current segment.
func (s *Stats) BaseSeq() uint32 { return s.baseSeq }

// Jitter returns the interarrival jitter in timestamp units and in
// milliseconds. ok is false when no clock rate is known (Principle I:
// unknown, not zero).
func (s *Stats) Jitter() (units float64, ms float64, ok bool) {
	if !s.jitterKnown || s.clockRate == 0 {
		return 0, 0, false
	}
	return s.jitter, s.jitter * 1000 / float64(s.clockRate), true
}

// History returns the SSRC history, oldest first.
func (s *Stats) History() []SSRCSegment { return s.history[:s.nhistory] }

// RecentSilences returns up to the last 16 silence periods, oldest first.
func (s *Stats) RecentSilences(buf []Silence) []Silence {
	n := min(s.nrecent, RecentSilences)
	for i := s.nrecent - n; i < s.nrecent; i++ {
		buf = append(buf, s.recent[i%RecentSilences])
	}
	return buf
}

// ClockRate returns the clock rate used for jitter, 0 when unknown.
func (s *Stats) ClockRate() uint32 { return s.clockRate }
