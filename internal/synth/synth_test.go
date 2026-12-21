// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package synth

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// short keeps calls short so that the tests stay fast.
func short(t *testing.T) *Profile {
	t.Helper()
	p, err := LoadProfile("../../testdata/synth/profiles/typical.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p.Duration = Duration{Mu: 0, Sigma: 0.3, CapS: 2}
	return p
}

// Requirements: 012/FR-008
func TestSameSeedSameTraffic(t *testing.T) {
	p := short(t)
	a, _ := Generate(p, Options{Calls: 50, CPS: 10})
	b, _ := Generate(p, Options{Calls: 50, CPS: 10})
	if len(a) != len(b) {
		t.Fatalf("%d vs %d frames", len(a), len(b))
	}
	for i := range a {
		if !a[i].Time.Equal(b[i].Time) || !bytes.Equal(a[i].Data, b[i].Data) {
			t.Fatalf("frame %d differs", i)
		}
	}
	p.Seed++
	c, _ := Generate(p, Options{Calls: 50, CPS: 10})
	if len(c) == len(a) && bytes.Equal(c[0].Data, a[0].Data) {
		t.Error("another seed gave the same traffic")
	}
	for i := 1; i < len(a); i++ {
		if a[i].Time.Before(a[i-1].Time) {
			t.Fatal("frames out of time order")
		}
	}
}

func near(got, want, tol float64) bool { return math.Abs(got-want) <= tol }

// Requirements: 012/FR-008
func TestCallMixAndQualityRates(t *testing.T) {
	p := short(t)
	frames, s := Generate(p, Options{Calls: 3000, CPS: 200})
	if r := float64(s.Answered) / float64(s.Calls); !near(r, p.CallMix.AnswerRatio, 0.03) {
		t.Errorf("answer ratio %.3f, want %.2f", r, p.CallMix.AnswerRatio)
	}
	failed := s.Calls - s.Answered
	total := 0.0
	for _, w := range p.CallMix.FinalResponses {
		total += w
	}
	for code, w := range p.CallMix.FinalResponses {
		if r := float64(s.Finals[code]) / float64(failed); !near(r, w/total, 0.04) {
			t.Errorf("final %d: %.3f, want %.2f", code, r, w/total)
		}
	}
	for name, rate := range map[string]float64{"loss": p.Quality.Loss, "missing_rtcp": p.Quality.MissingRTCP, "jitter": p.Quality.Jitter} {
		if r := float64(s.Issues[name]) / float64(s.Answered); !near(r, rate, 0.025) {
			t.Errorf("%s: %.3f of answered calls, want %.2f", name, r, rate)
		}
	}
	// The frames agree with the summary.
	var invites, oks200INVITE, cancels int
	for _, f := range frames {
		pl := payload(t, f)
		switch {
		case bytes.HasPrefix(pl, []byte("INVITE ")):
			invites++
		case bytes.HasPrefix(pl, []byte("SIP/2.0 200 OK")) && bytes.Contains(pl, []byte(" INVITE\r\n")):
			oks200INVITE++
		case bytes.HasPrefix(pl, []byte("CANCEL ")):
			cancels++
		}
	}
	legs := p.Topology.B2BUALegs
	if invites != s.Calls*legs || oks200INVITE != s.Answered*legs || cancels != s.Finals[487]*legs {
		t.Errorf("INVITE %d, 200 %d, CANCEL %d for %+v", invites, oks200INVITE, cancels, s)
	}
}

func payload(t *testing.T, f Frame) []byte {
	t.Helper()
	p, err := netpkt.Decode(netpkt.LinkEthernet, f.Data)
	if err != nil {
		t.Fatal(err)
	}
	return p.Payload
}

// Requirements: 012/FR-008
func TestNonInviteNoiseAndTopology(t *testing.T) {
	p := short(t)
	frames, s := Generate(p, Options{Calls: 100, CPS: 10})
	if s.Options == 0 || s.Registers == 0 || s.Scanner != 100 {
		t.Errorf("noise %+v", s)
	}
	var challenges, scanner, skewed int
	for _, f := range frames {
		pl := payload(t, f)
		if bytes.HasPrefix(pl, []byte("SIP/2.0 401")) {
			challenges++
		}
		if bytes.Contains(pl, []byte("User-Agent: scanner")) {
			scanner++
		}
		pk, _ := netpkt.Decode(netpkt.LinkEthernet, f.Data)
		if pk.IP.Src.String() == "203.0.113.20" {
			skewed++
		}
	}
	if challenges == 0 || scanner != 100 || skewed == 0 {
		t.Errorf("401s %d, scanner %d, frames from node-b %d", challenges, scanner, skewed)
	}
	if err := (&Profile{Codecs: []Codec{{Name: "PCMU"}}, CallMix: CallMix{AnswerRatio: 1.5}}).Validate(); err == nil {
		t.Error("answer_ratio 1.5 accepted")
	}
}

// Requirements: 012/FR-008
func TestOutputsPcapngAndHEP(t *testing.T) {
	frames, _ := Generate(short(t), Options{Calls: 5, CPS: 5})
	var buf bytes.Buffer
	if err := WritePcapng(&buf, frames); err != nil {
		t.Fatal(err)
	}
	r, err := pcapio.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for {
		_, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != len(frames) {
		t.Errorf("pcapng has %d of %d frames", n, len(frames))
	}
	pkts, err := HEP(frames, 7, false)
	if err != nil {
		t.Fatal(err)
	}
	withRTP, _ := HEP(frames, 7, true)
	if len(pkts) == 0 || len(withRTP) <= len(pkts) {
		t.Fatalf("HEP packets: %d without RTP, %d with", len(pkts), len(withRTP))
	}
	h, err := hep.Decode(pkts[0])
	if err != nil {
		t.Fatal(err)
	}
	if h.NodeID != 7 || h.Type != hep.TypeSIP || !strings.HasPrefix(string(h.Payload), "INVITE ") || !h.Time.Equal(frames[0].Time) {
		t.Errorf("first HEP packet %+v", h)
	}
}
