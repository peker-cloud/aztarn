// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtp

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

const t0 = int64(1_800_000_000_000_000_000)

type pk struct {
	seq  uint16
	ssrc uint32
	at   int64 // ns after t0
	ts   uint32
	pt   uint8
}

func feed(s *Stats, rate uint32, ps ...pk) {
	for _, p := range ps {
		ssrc := p.ssrc
		if ssrc == 0 {
			ssrc = 0xaaaa
		}
		s.Update(t0+p.at, &Header{Seq: p.seq, SSRC: ssrc, Timestamp: p.ts, PayloadType: p.pt}, 60, rate)
	}
}

// seqs returns packets 20 ms apart with the given sequence numbers.
func seqs(ns ...int) []pk {
	out := make([]pk, len(ns))
	for i, n := range ns {
		out[i] = pk{seq: uint16(n), at: int64(i) * 20e6, ts: uint32(160 * n)}
	}
	return out
}

// Requirements: 001/FR-011
func TestSequenceHandling(t *testing.T) {
	type want struct {
		expected, received, lost, dups, ooo uint64
		burst                               uint32
	}
	cases := []struct {
		name string
		ps   []pk
		w    want
	}{
		// The first packet is on probation (RFC 3550 A.1) and is not counted.
		{"in order", seqs(100, 101, 102, 103, 104), want{4, 4, 0, 0, 0, 0}},
		{"one lost", seqs(100, 101, 102, 104, 105), want{5, 4, 1, 0, 0, 1}},
		{"burst of three", seqs(100, 101, 102, 106, 107), want{7, 4, 3, 0, 0, 3}},
		{"duplicate", seqs(100, 101, 102, 102, 103), want{3, 3, 0, 1, 0, 0}},
		{"late duplicate", seqs(100, 101, 102, 103, 102), want{3, 3, 0, 1, 0, 0}},
		{"out of order", seqs(100, 101, 103, 102, 104), want{4, 4, 0, 0, 1, 0}},
		{"wraparound", seqs(65533, 65534, 65535, 0, 1, 2), want{5, 5, 0, 0, 0, 0}},
		{"loss across wrap", seqs(65533, 65534, 65535, 2, 3), want{6, 4, 2, 0, 0, 2}},
		// A jump beyond MAX_DROPOUT is ignored until a second packet
		// confirms it, which restarts the sequence at that second packet.
		{"restart", seqs(100, 101, 102, 40000, 40001, 40002), want{2 + 2, 2 + 2, 0, 0, 0, 0}},
		{"single stray", seqs(100, 101, 102, 40000, 103), want{3, 3, 0, 0, 0, 0}},
		// Probation restarts when the first two packets are not consecutive.
		{"probation restart", seqs(100, 500, 501, 502), want{2, 2, 0, 0, 0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var s Stats
			feed(&s, 8000, tc.ps...)
			got := want{s.Expected(), s.Received(), s.Lost(), s.Duplicates, s.OutOfOrder, s.MaxBurstLoss()}
			if got != tc.w {
				t.Errorf("got %+v\nwant %+v", got, tc.w)
			}
			if s.Packets != uint64(len(tc.ps)) || s.Bytes != uint64(60*len(tc.ps)) {
				t.Errorf("packets %d bytes %d", s.Packets, s.Bytes)
			}
		})
	}
}

// Requirements: 001/FR-011
func TestLossNeverNegative(t *testing.T) {
	var s Stats
	ps := seqs(10, 11, 12)
	for range 5 {
		ps = append(ps, pk{seq: 12, at: 100e6})
	}
	feed(&s, 8000, ps...)
	if s.Lost() != 0 || s.Duplicates != 5 {
		t.Errorf("lost %d dups %d", s.Lost(), s.Duplicates)
	}
}

// Requirements: 001/FR-011
func TestRandomLoss(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var s Stats
	seq := uint16(65000) // crosses the wrap
	sent, dropped, run, longest := 0, 0, 0, 0
	at := int64(0)
	for i := range 20000 {
		at += 20e6
		lose := i > 2 && i < 19999 && r.IntN(100) < 3
		if lose {
			dropped++
			run++
			longest = max(longest, run)
		} else {
			run = 0
			feed(&s, 8000, pk{seq: seq, at: at, ts: uint32(i) * 160})
			sent++
		}
		seq++
	}
	// The first packet is on probation.
	if s.Received() != uint64(sent-1) || s.Lost() != uint64(dropped) || s.MaxBurstLoss() != uint32(longest) {
		t.Errorf("received %d/%d lost %d/%d burst %d/%d", s.Received(), sent-1, s.Lost(), dropped, s.MaxBurstLoss(), longest)
	}
}

// referenceJitter is RFC 3550 6.4.1 written with the integer arithmetic
// of the RFC's sample code (J scaled by 16).
func referenceJitter(ps []pk, rate uint32) float64 {
	var j int64
	var last int64
	for i, p := range ps {
		arrival := p.at * int64(rate) / 1e9
		transit := arrival - int64(p.ts)
		if i > 0 {
			d := transit - last
			if d < 0 {
				d = -d
			}
			j += d - ((j + 8) >> 4)
		}
		last = transit
	}
	return float64(j) / 16
}

// Requirements: 001/FR-011
func TestJitterAgainstReference(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, rate := range []uint32{8000, 48000, 90000} {
		var ps []pk
		at := int64(0)
		for i := range 3000 {
			at += 20e6 + int64(r.NormFloat64()*3e6)
			ps = append(ps, pk{seq: uint16(i), at: at, ts: uint32(i) * rate / 50})
		}
		var s Stats
		feed(&s, rate, ps...)
		units, ms, ok := s.Jitter()
		ref := referenceJitter(ps[1:], rate) // our first packet is on probation
		refMS := ref * 1000 / float64(rate)
		if !ok || math.Abs(ms-refMS) > 1 || math.Abs(units-ref)/ref > 0.02 {
			t.Errorf("rate %d: jitter %.2f units (%.3f ms), reference %.2f (%.3f ms)", rate, units, ms, ref, refMS)
		}
	}
	var s Stats
	feed(&s, 0, seqs(1, 2, 3, 4)...)
	if _, _, ok := s.Jitter(); ok {
		t.Error("jitter known without a clock rate")
	}
	// A timestamp wraparound is not a jump.
	var w Stats
	feed(&w, 8000, pk{seq: 1, at: 0, ts: 0xffffff00}, pk{seq: 2, at: 20e6, ts: 0xffffffa0}, pk{seq: 3, at: 40e6, ts: 0x40})
	if j, _, _ := w.Jitter(); j > 1 {
		t.Errorf("jitter across wrap %.1f", j)
	}
}

// Requirements: 001/FR-011
func TestSSRCSegmentsSilenceAndPayloadTypes(t *testing.T) {
	s := Stats{SilenceThreshold: time.Second}
	ps := seqs(1, 2, 3, 4)
	ps = append(ps,
		pk{seq: 9000, ssrc: 0xbbbb, at: 2e9, pt: 8},
		pk{seq: 9001, ssrc: 0xbbbb, at: 2.02e9, pt: 8},
		pk{seq: 9002, ssrc: 0xbbbb, at: 2.04e9, pt: 8},
		pk{seq: 9003, ssrc: 0xbbbb, at: 4.5e9, pt: 8},
	)
	feed(&s, 8000, ps...)
	h := s.History()
	if len(h) != 2 || h[0].SSRC != 0xaaaa || h[0].Packets != 4 || h[1].SSRC != 0xbbbb || h[1].Packets != 4 || h[1].FirstAt != t0+2e9 {
		t.Errorf("history %+v", h)
	}
	// Totals over both segments: 3 + 3 expected and received.
	if s.Expected() != 6 || s.Received() != 6 || s.SSRC != 0xbbbb || s.PTChanges != 1 || s.PayloadType != 8 {
		t.Errorf("expected %d received %d ssrc %x pt changes %d", s.Expected(), s.Received(), s.SSRC, s.PTChanges)
	}
	if s.SilenceCount != 2 || s.SilenceLongest != 2460*time.Millisecond || s.SilenceTotal != (1940+2460)*time.Millisecond {
		t.Errorf("silence %d %v %v", s.SilenceCount, s.SilenceLongest, s.SilenceTotal)
	}
	if r := s.RecentSilences(nil); len(r) != 2 || r[0].Start != t0+60e6 {
		t.Errorf("recent %+v", r)
	}
	var many Stats
	for i := range 12 {
		feed(&many, 8000, pk{seq: uint16(i), ssrc: uint32(i + 1), at: int64(i) * 20e6})
	}
	if len(many.History()) != MaxSSRCHistory || many.SSRCOverflow != 4 {
		t.Errorf("history %d overflow %d", len(many.History()), many.SSRCOverflow)
	}
}

// Requirements: 001/FR-014
func TestUpdateDoesNotAllocate(t *testing.T) {
	var s Stats
	h := Header{SSRC: 1}
	at := t0
	if n := testing.AllocsPerRun(1000, func() {
		h.Seq++
		h.Timestamp += 160
		at += 20e6
		s.Update(at, &h, 60, 8000)
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
