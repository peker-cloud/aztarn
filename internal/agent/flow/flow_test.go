// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/rtp"
	"github.com/peker-cloud/aztarn/internal/sdp"
)

var (
	offerEP  = netip.MustParseAddrPort("192.0.2.10:10000")
	answerEP = netip.MustParseAddrPort("198.51.100.20:20000")
)

func ap(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

// newDialog returns a dialog with one audio section.
func newDialog(idx uint32, offer, answer netip.AddrPort, mux bool) *dialog.Dialog {
	d := &dialog.Dialog{Ref: dialog.Ref{Index: idx, Gen: 1}}
	em := dialog.ExpectedMedia{Offer: offer, Answer: answer, OfferDir: sdp.SendRecv, AnswerDir: sdp.SendRecv}
	if !mux {
		em.OfferRTCP = netip.AddrPortFrom(offer.Addr(), offer.Port()+1)
		em.AnswerRTCP = netip.AddrPortFrom(answer.Addr(), answer.Port()+1)
	}
	d.Media = []dialog.ExpectedMedia{em}
	return d
}

func packet(f *Flow, seq uint16, at int64) {
	f.Stats.Update(at, &rtp.Header{Seq: seq, SSRC: 1}, 60, 8000)
}

// Requirements: 001/FR-008
func TestMatchOfferAndAnswer(t *testing.T) {
	tb := NewTable(100, 10)
	d := newDialog(1, offerEP, answerEP, false)
	tb.Expect(d, 0, nil)
	toAnswer, err := tb.Match(Key{offerEP, answerEP}, 1)
	if err != nil || toAnswer.Direction != OffererToAnswerer || toAnswer.Dialog != d.Ref || toAnswer.Mismatch {
		t.Fatalf("to answer: %+v %v", toAnswer, err)
	}
	toOffer, _ := tb.Match(Key{answerEP, offerEP}, 1)
	if toOffer.Direction != AnswererToOfferer || toOffer == toAnswer {
		t.Errorf("to offer: %+v", toOffer)
	}
	// The same 5-tuple returns the same flow.
	if again, _ := tb.Match(Key{offerEP, answerEP}, 2); again != toAnswer || tb.Len() != 2 {
		t.Error("flow duplicated")
	}
	// RTCP on port + 1 is an expectation, not an RTP flow.
	if e, ok := tb.ExpectedFor(Key{ap("192.0.2.10:10001"), ap("198.51.100.20:20001")}); !ok || !e.RTCP || e.Direction != OffererToAnswerer {
		t.Errorf("rtcp expectation %+v", e)
	}
	if _, err := tb.Match(Key{ap("192.0.2.10:10001"), ap("198.51.100.20:20001")}, 3); !errors.Is(err, ErrNoExpected) {
		t.Errorf("rtcp as rtp: %v", err)
	}
	if _, err := tb.Match(Key{ap("203.0.113.1:30000"), ap("203.0.113.2:30002")}, 3); !errors.Is(err, ErrNoExpected) {
		t.Errorf("unrelated: %v", err)
	}
}

// Requirements: 001/FR-008
func TestReinviteUpdatesWithoutDuplicates(t *testing.T) {
	tb := NewTable(100, 10)
	d := newDialog(1, offerEP, answerEP, true)
	tb.Expect(d, 0, nil)
	f, _ := tb.Match(Key{offerEP, answerEP}, 1)
	packet(f, 1, 1)
	// The answerer moves to a new port (re-INVITE): old flow kept, new flow on the new port.
	d.Media[0].Answer = ap("198.51.100.20:20002")
	d.Media[0].AnswerDir = sdp.SendOnly
	tb.Expect(d, 2, nil)
	same, _ := tb.Match(Key{offerEP, answerEP}, 3)
	if same != f || same.Stats.Packets != 1 {
		t.Error("existing flow lost its counters")
	}
	moved, err := tb.Match(Key{offerEP, ap("198.51.100.20:20002")}, 3)
	if err != nil || moved == f {
		t.Errorf("new endpoint: %v", err)
	}
	// Port 0 closes the section: no new flows on it.
	d.Media[0].Closed = true
	tb.Expect(d, 4, nil)
	if _, err := tb.Match(Key{ap("192.0.2.99:1"), ap("198.51.100.20:20002")}, 5); err == nil {
		t.Error("closed section still matched")
	}
	var reported int
	tb.CloseDialog(d.Ref, func(*Flow) { reported++ })
	if reported != 2 || tb.Len() != 0 {
		t.Errorf("close reported %d, %d left", reported, tb.Len())
	}
}

// Requirements: 001/FR-008
func TestNATMatchByLocalPort(t *testing.T) {
	tb := NewTable(100, 10)
	// The answerer announced a public address; packets arrive at its private one.
	d := newDialog(1, offerEP, ap("203.0.113.5:20000"), true)
	tb.Expect(d, 0, nil)
	in, err := tb.Match(Key{offerEP, ap("10.0.0.5:20000")}, 1)
	if err != nil || !in.Mismatch || in.Announced != ap("203.0.113.5:20000") || in.Observed != ap("10.0.0.5:20000") || in.Direction != OffererToAnswerer {
		t.Fatalf("inbound %+v %v", in, err)
	}
	out, err := tb.Match(Key{ap("10.0.0.5:20000"), ap("192.0.2.77:41000")}, 1)
	if err != nil || out.Direction != AnswererToOfferer || !out.Mismatch || out.Observed != ap("10.0.0.5:20000") {
		t.Fatalf("outbound %+v %v", out, err)
	}
	if tb.Counters.Mismatches != 2 {
		t.Errorf("mismatches %d", tb.Counters.Mismatches)
	}
}

// Requirements: 001/FR-008, 001/FR-011
func TestCandidates(t *testing.T) {
	tb := NewTable(100, 2)
	early := Key{answerEP, offerEP}
	c, ok := tb.Candidate(early, 0)
	if !ok {
		t.Fatal("candidate refused")
	}
	for i := range 5 {
		c.Stats.Update(int64(i)*20e6, &rtp.Header{Seq: uint16(i), SSRC: 9}, 60, 8000)
	}
	tb.Candidate(Key{ap("203.0.113.1:1000"), ap("203.0.113.2:1002")}, 0)
	if _, ok := tb.Candidate(Key{ap("203.0.113.3:1000"), ap("203.0.113.4:1002")}, 0); ok || tb.Counters.CandidatesOverflow != 1 {
		t.Error("candidate cap")
	}
	// The SDP arrives: the candidate becomes a flow with its counters.
	var promoted []*Flow
	tb.Expect(newDialog(1, offerEP, answerEP, true), 100e6, func(f *Flow) { promoted = append(promoted, f) })
	if len(promoted) != 1 || promoted[0].Stats.Packets != 5 || promoted[0].Origin != dialog.OriginCandidatePromoted || tb.Candidates() != 1 {
		t.Fatalf("promoted %+v, %d candidates left", promoted, tb.Candidates())
	}
	if f, _ := tb.Match(early, 200e6); f != promoted[0] {
		t.Error("promoted flow not found by key")
	}
	tb.ExpireCandidates(int64(2 * time.Second))
	if tb.Candidates() != 0 || tb.Counters.CandidatesExpired != 1 {
		t.Errorf("expiry: %d left, %d expired", tb.Candidates(), tb.Counters.CandidatesExpired)
	}
}

// Requirements: 001/FR-010
func TestFlowEviction(t *testing.T) {
	tb := NewTable(2, 10)
	tb.Expect(newDialog(1, offerEP, answerEP, true), 0, nil)
	a, _ := tb.Match(Key{offerEP, answerEP}, 0)
	packet(a, 1, 0)
	aRef := a.Ref()
	b, _ := tb.Match(Key{answerEP, offerEP}, 0)
	packet(b, 1, int64(20*time.Second))
	d2 := newDialog(2, ap("192.0.2.11:10010"), ap("198.51.100.21:20010"), true)
	tb.Expect(d2, 0, nil)
	if _, err := tb.Match(Key{ap("192.0.2.11:10010"), ap("198.51.100.21:20010")}, int64(25*time.Second)); !errors.Is(err, ErrFull) {
		t.Fatalf("not refused: %v", err)
	}
	f, err := tb.Match(Key{ap("192.0.2.11:10010"), ap("198.51.100.21:20010")}, int64(31*time.Second))
	if err != nil || tb.Get(aRef) != nil || tb.Get(b.Ref()) != b || tb.Counters.Evicted != 1 || f.Dialog != d2.Ref {
		t.Errorf("eviction: %v evicted %d", err, tb.Counters.Evicted)
	}
}

// Requirements: 001/FR-014
func TestLookupDoesNotAllocate(t *testing.T) {
	tb := NewTable(100, 10)
	tb.Expect(newDialog(1, offerEP, answerEP, true), 0, nil)
	k := Key{offerEP, answerEP}
	tb.Match(k, 0)
	if n := testing.AllocsPerRun(1000, func() { tb.Match(k, 1) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
