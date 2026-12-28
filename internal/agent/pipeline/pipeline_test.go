// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/dialog"
	"github.com/peker-cloud/aztarn/internal/agent/metrics"
	"github.com/peker-cloud/aztarn/internal/agent/summary"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/synth"
)

func testConfig() Config {
	return Config{
		AgentID: "agent-1", BootID: "boot-1", Interfaces: []string{"eth0"},
		SIPPorts: []uint16{5060}, RTPRanges: []filter.PortRange{{Lo: 10000, Hi: 60000}},
		Fragments: true, FragmentTable: 16, MaxMessageBytes: 65535,
		CustomHeaders: []string{"X-Test"}, NonInvite: summary.ModeSummary, SampleEvery: 100, MaxRows: 4096,
		TCPStreams: 64, TCPBuffer: 64 << 10, SilenceThreshold: time.Second, FingerprintPackets: 20,
		Timeouts: dialog.DefaultTimeouts, Dialogs: 1000, Flows: 4000, Candidates: 256,
		FullLength: 512, FullLengthFP: 128, BatchInterval: time.Second, BatchMaxBytes: 256 << 10,
	}
}

// run feeds the frames to a pipeline, ticking with the packet clock, and
// returns every batch it queued.
func run(t *testing.T, cfg Config, frames []synth.Frame) ([]*agentv1.Batch, *metrics.Registry) {
	t.Helper()
	q := transport.NewQueue(1 << 30)
	reg := metrics.New()
	p, err := New(cfg, q, reg, frames[0].Time.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	var pk capture.Packet
	for _, f := range frames {
		pk = capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
		p.Packet(&pk)
		p.Tick(pk.TS)
	}
	end := frames[len(frames)-1].Time.Add(time.Second).UnixNano()
	p.Tick(end)
	p.Shutdown(end)
	var out []*agentv1.Batch
	for e := q.Next(); e != nil; e = q.Next() {
		b, err := batch.Decode(e.Encoded)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out, reg
}

func profile() *synth.Profile {
	return &synth.Profile{
		Seed:     7,
		CallMix:  synth.CallMix{AnswerRatio: 0.6, FinalResponses: map[int]float64{486: 1, 487: 1}},
		Duration: synth.Duration{Mu: 2, Sigma: 0.3, CapS: 8}, // RTCP comes every 5 s
		Codecs:   []synth.Codec{{Name: "PCMU", PayloadType: 0, Bytes: 160, Weight: 1}},
		Topology: synth.Topology{B2BUALegs: 1},
		Noise:    synth.Noise{OptionsPerSecond: 2},
	}
}

// Requirements: 001/FR-006, 001/FR-008, 001/FR-009, 001/FR-010, 001/FR-011, 001/FR-012, 001/FR-013
func TestCallsEndToEnd(t *testing.T) {
	frames, sum := synth.Generate(profile(), synth.Options{Calls: 12, CPS: 4, Start: synth.Epoch})
	batches, reg := run(t, testConfig(), frames)

	var sipMsgs, closes, answered, fps, rtcpReports, optionsRows int
	reasons := map[agentv1.CloseReason]int{}
	flowsWithPackets := map[string]bool{}
	for i, b := range batches {
		if b.Seq != uint64(i+1) || b.AgentId != "agent-1" {
			t.Fatalf("batch %d has seq %d", i, b.Seq)
		}
		if i > 0 && b.WindowStartNs != batches[i-1].WindowEndNs {
			t.Errorf("batch %d window does not follow", b.Seq)
		}
		sipMsgs += len(b.SipMessages)
		for _, m := range b.SipMessages {
			if m.GetMethod() == "OPTIONS" {
				t.Error("OPTIONS forwarded in summary mode")
			}
			if len(m.CallId) == 0 || m.Interface != "eth0" || m.Transport != agentv1.Transport_TRANSPORT_UDP {
				t.Errorf("message fields %v", m)
			}
		}
		for _, c := range b.DialogCloses {
			closes++
			reasons[c.CloseReason]++
			if c.AnsweredAtNs != nil {
				answered++
				if len(c.Flows) == 0 && sum.Issues["no_media"] == 0 {
					t.Errorf("answered call %s without flows", c.CallId)
				}
			}
		}
		for _, f := range b.FlowSnapshots {
			if f.Stats.Packets > 0 {
				flowsWithPackets[f.Key.String()] = true
			}
			if f.Stats.ClockRate != 8000 || f.Stats.JitterMs == nil {
				t.Errorf("PCMU flow without clock rate or jitter: %v", f.Stats)
			}
		}
		for _, f := range b.Fingerprints {
			fps++
			if len(f.Hashes) == 0 {
				t.Error("empty fingerprint")
			}
		}
		rtcpReports += len(b.RtcpReports)
		for _, r := range b.NonInviteSummary {
			if r.MethodOrClass == "OPTIONS" {
				optionsRows += int(r.Count)
			}
		}
	}
	if closes != sum.Calls || answered != sum.Answered {
		t.Errorf("closes %d answered %d, generated %d calls, %d answered", closes, answered, sum.Calls, sum.Answered)
	}
	if reasons[agentv1.CloseReason_CLOSE_REASON_BYE] != sum.Answered ||
		reasons[agentv1.CloseReason_CLOSE_REASON_REJECTED] != sum.Finals[486] ||
		reasons[agentv1.CloseReason_CLOSE_REASON_CANCEL] != sum.Finals[487] {
		t.Errorf("reasons %v, finals %v", reasons, sum.Finals)
	}
	if len(flowsWithPackets) < 2*(sum.Answered-sum.Issues["no_media"]-sum.Issues["one_way"]) {
		t.Errorf("%d flows for %d answered calls", len(flowsWithPackets), sum.Answered)
	}
	if fps == 0 || rtcpReports == 0 || sipMsgs == 0 {
		t.Errorf("fingerprints %d, rtcp %d, sip %d", fps, rtcpReports, sipMsgs)
	}
	if optionsRows != sum.Options {
		t.Errorf("OPTIONS counted %d, generated %d", optionsRows, sum.Options)
	}
	var closedMetric float64
	for _, s := range reg.Snapshot() {
		if s.Name == "dialogs_closed_total" {
			closedMetric += s.Value
		}
	}
	if int(closedMetric) != sum.Calls {
		t.Errorf("dialogs_closed_total %v", closedMetric)
	}
}

// Requirements: 001/FR-014
func TestRTPPathDoesNotAllocate(t *testing.T) {
	frames, _ := synth.Generate(profile(), synth.Options{Calls: 6, CPS: 1, Start: synth.Epoch})
	q := transport.NewQueue(1 << 30)
	p, err := New(testConfig(), q, metrics.New(), frames[0].Time.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	// Feed the call up to its media, then measure one more RTP packet.
	var rtpFrame []byte
	var at int64
	for _, f := range frames {
		pk := capture.Packet{TS: f.Time.UnixNano(), Data: f.Data, WireLen: len(f.Data), LinkType: 1}
		p.Packet(&pk)
		if p.flows.Len() > 0 && p.pkt.proto == 17 && p.pkt.dport >= 10000 && len(p.pkt.payload) > 12 && p.pkt.payload[1] < 128 {
			rtpFrame, at = f.Data, pk.TS
			if p.flows.Lookup(keyOf(p)) != nil {
				break
			}
		}
	}
	if rtpFrame == nil {
		t.Fatal("no RTP in the generated call")
	}
	pk := capture.Packet{TS: at, Data: rtpFrame, WireLen: len(rtpFrame), LinkType: 1}
	if n := testing.AllocsPerRun(1000, func() { p.Packet(&pk) }); n != 0 {
		t.Errorf("%v allocations per RTP packet", n)
	}
}

func keyOf(p *Pipeline) flowKey {
	return flowKey{Src: addrPort(p.pkt.src, p.pkt.sport), Dst: addrPort(p.pkt.dst, p.pkt.dport)}
}

// What passes through a B2BUA has the same payloads on both sides, each with
// the moment when it was captured.
//
// Requirements: 007/FR-015
func TestFingerprintsOfARelay(t *testing.T) {
	prof := profile()
	prof.CallMix, prof.Topology, prof.Noise = synth.CallMix{AnswerRatio: 1}, synth.Topology{B2BUALegs: 2, RelayMedia: true}, synth.Noise{}
	frames, _ := synth.Generate(prof, synth.Options{Calls: 1, CPS: 1, Start: synth.Epoch})
	batches, _ := run(t, testConfig(), frames)
	first := map[uint64]int64{} // by the first hash
	pairs := 0
	for _, b := range batches {
		for _, f := range b.Fingerprints {
			if len(f.Hashes) != 20 || !f.Complete || f.InProgress || f.FirstNs == 0 {
				t.Fatalf("%v", f)
			}
			if at, ok := first[f.Hashes[0]]; ok {
				if pairs++; f.FirstNs-at != int64(time.Millisecond) && at-f.FirstNs != int64(time.Millisecond) {
					t.Errorf("%d ns apart", f.FirstNs-at)
				}
			}
			first[f.Hashes[0]] = f.FirstNs
		}
	}
	if pairs != 2 {
		t.Errorf("%d streams go on", pairs)
	}
	// Silence alone gives one hash, when its time is over.
	prof.Topology.RelayMedia = false
	frames, _ = synth.Generate(prof, synth.Options{Calls: 1, CPS: 1, Start: synth.Epoch})
	batches, _ = run(t, testConfig(), frames)
	n := 0
	for _, b := range batches {
		for _, f := range b.Fingerprints {
			if n++; len(f.Hashes) != 1 || f.Complete {
				t.Errorf("silence: %v", f)
			}
		}
	}
	if n == 0 {
		t.Error("silence has no fingerprint")
	}
}
