// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// A stream with early media: the counters before the answer are apart, and
// the jitter of each part is that of its steps.
//
// Requirements: 006/FR-001
func TestStreamPhases(t *testing.T) {
	l := lab.New(t)
	l.Clock("edge", 700*time.Millisecond)
	l.Say(0, Caller, "INVITE", lab.Media(lab.A, 10000, "0 101", "rtpmap:101 telephone-event/8000"))
	l.Say(500, Callee, "183 INVITE", lab.Media(lab.B, 20000, "0"))
	l.Say(11000, Callee, "200 INVITE", lab.Media(lab.B, 20000, "0"))
	f := l.Stream("edge", lab.At(lab.B, 20000), lab.At(lab.A, 10000), Callee, 1000, 31000, 60)
	st := f.Snapshot.Stats
	st.Duplicates, st.OutOfOrder, st.MaxBurstLoss, st.SilenceCount, st.SilenceTotalNs, st.SilenceLongestNs = 3, 5, 12, 2, 3e9, 2e9
	st.JitterMs = new(4.0)
	f.AtAnswer = &agentv1.RtpStats{
		Packets: 480, Lost: 20, Bytes: 480 * 172, Duplicates: 1, OutOfOrder: 5, MaxBurstLoss: 12, SilenceCount: 1, SilenceTotalNs: 1e9, SilenceLongestNs: 1e9,
		JitterMs: new(2.0), FirstAtNs: st.FirstAtNs, LastAtNs: lab.MS(10900) + 700e6,
	}
	f.Series = &callv1.StreamSeries{
		StartNs: st.FirstAtNs, StepMs: 5000, Packets: []uint32{240, 240, 0, 231, 250, 250}, Bytes: make([]uint32, 6), Lost: make([]int32, 6),
		JitterUs: []int32{1000, 3000, 9000, 6000, -1, 8000},
	}
	r := run(l)
	if len(r.Streams) != 1 {
		t.Fatalf("%d streams", len(r.Streams))
	}
	s := r.Streams[0]
	if s.Direction != writeq.FromCallee || s.Codec != "PCMU" || s.Kind != "audio" || s.Node != "edge" || !s.Total.From.Equal(when(lab.MS(1000))) {
		t.Errorf("stream %+v", s)
	}
	if s.Early == nil || s.Answered == nil {
		t.Fatal("a part is missing")
	}
	e, a := s.Early, s.Answered
	if e.Packets != 480 || e.Lost != 20 || !near(e.LossPct, 4, 0.001) || !near(e.JitterMeanMS, 1, 0.001) || !near(e.JitterMax, 1, 0.001) {
		t.Errorf("early: %+v mean %s", e, show(e.JitterMeanMS))
	}
	if a.Packets != 961 || a.Lost != 40 || !near(a.LossPct, 100*40.0/1001, 0.001) || a.Duplicates != 2 || a.OutOfOrder != 0 || a.Silences != 1 || a.SilenceTotal != 2*time.Second {
		t.Errorf("after the answer: %+v", a)
	}
	// Steps without packets or without a known jitter do not count.
	if !near(a.JitterMeanMS, 17.0/3, 0.001) || !near(a.JitterMax, 8, 0.001) || !near(a.JitterMS, 4, 0) {
		t.Errorf("jitter after the answer: mean %s, largest %s, last %s", show(a.JitterMeanMS), show(a.JitterMax), show(a.JitterMS))
	}
	if a.MaxBurstLoss != nil {
		t.Errorf("the largest burst was before the answer, and that after it is given as %d", *a.MaxBurstLoss)
	}
	if show(a.SilenceLongest) != "2s" {
		t.Errorf("longest silence %s", show(a.SilenceLongest))
	}
}

// What was not measured is absent, and not 0.
//
// Requirements: 006/FR-001, 006/FR-003
func TestAbsentIsNotZero(t *testing.T) {
	l := lab.New(t)
	l.Answered("0")
	f, _ := l.Both("edge", 1000, 1000)
	f.Snapshot.Stats.JitterMs = nil
	l.Detail.Flows = append(l.Detail.Flows, &callv1.Flow{NodeId: "edge", Snapshot: &agentv1.FlowSnapshot{Stats: &agentv1.RtpStats{}}})
	r := run(l)
	if len(r.Streams) != 2 || r.Streams[0].Total.JitterMS != nil || r.Streams[0].Total.JitterMeanMS != nil || r.Streams[0].Total.JitterMax != nil {
		t.Errorf("%+v", r.Streams)
	}
	if len(r.Reports) != 0 || r.Session.SDDMS != nil || r.Session.FinalStatus != nil {
		t.Errorf("reports %v, session %+v", r.Reports, r.Session)
	}
	empty := Analyze(&writeq.CallRecord{}, &callv1.CallDetail{}, lab.Defaults(), Options{})
	if mos, est := empty.MOSx100(); mos != nil || est != nil || len(empty.Streams)+len(empty.Scores) != 0 || empty.Session.SRDMS != nil {
		t.Errorf("a call without anything: %+v", empty)
	}
}

func sender(ssrc uint32, t int64) *agentv1.RtcpPacket {
	return &agentv1.RtcpPacket{Type: 200, Ssrc: ssrc, Sender: &agentv1.RtcpSenderInfo{NtpTimestamp: uint64(0x1000+t) << 16, PacketCount: 1501}}
}

func receiver(ssrc uint32, fraction, highest, jitter uint32, lost int32, lsr, dlsr uint32) *agentv1.RtcpPacket {
	return &agentv1.RtcpPacket{Type: 201, Reports: []*agentv1.RtcpReportBlock{{Ssrc: ssrc, FractionLost: fraction, HighestSeq: highest, Jitter: jitter, CumulativeLost: lost, Lsr: lsr, Dlsr: dlsr}}}
}

// Reports of both ends: loss, jitter, round trip from LSR and DLSR, and
// RFC 3611. Two nodes that captured the same reports count once.
//
// Requirements: 006/FR-002, 006/FR-003
func TestReports(t *testing.T) {
	l := lab.New(t)
	l.Answered("0")
	l.Both("edge", 1000, 31000)
	const second = 65536
	for _, n := range []string{"edge", "core"} {
		l.RTCP(n, 5000, sender(0x1000, 5000))
		l.RTCP(n, 5100, sender(0x2000, 5100))
		// The callee answers after 1 s; its side of the path takes 60 ms.
		l.RTCP(n, 6060, receiver(0x1000, 0, 100, 80, 0, 0x1000+5000, second))
		l.RTCP(n, 8060, receiver(0x1000, 64, 300, 240, 50, 0x1000+5000, 3*second))
		if n == "edge" {
			// The caller, after 2 s: 20 ms.
			l.RTCP(n, 7120, receiver(0x2000, 0, 100, 16, -3, 0x1000+5100, 2*second))
			// Out of range: it answers before it received.
			l.RTCP(n, 7130, receiver(0x2000, 0, 101, 4_000_000_000, 0, 0x1000+5100, 200*second))
			l.RTCP(n, 9000, receiver(0x7777, 26, 100, 80, 10, 0, 0))
		}
	}
	r := run(l)
	if len(r.Reports) != 3 {
		t.Fatalf("%d sources: %+v", len(r.Reports), r.Reports)
	}
	a, b, other := r.Reports[0], r.Reports[1], r.Reports[2]
	if a.SSRC != 0x1000 || a.Direction != writeq.FromCaller || show(a.Sent) != "1501" || a.Blocks != 2 || show(a.Lost) != "50" {
		t.Errorf("from the caller: %+v", a)
	}
	// 0 in the first packets, then a quarter of 200: weights 1 and 200.
	if !near(a.LossPct, 100*50.0/201, 0.01) || !near(a.JitterMS, 30, 0.001) || !near(a.JitterMeanMS, 20, 0.001) || !near(a.JitterMax, 30, 0.001) {
		t.Errorf("loss %s, jitter %s, mean %s, largest %s", show(a.LossPct), show(a.JitterMS), show(a.JitterMeanMS), show(a.JitterMax))
	}
	if b.Direction != writeq.FromCallee || !near(b.JitterMax, 2, 0.001) || !near(b.LossPct, 0, 0) {
		t.Errorf("from the callee: %+v", b)
	}
	if other.SSRC != 0x7777 || other.Direction != "" || other.JitterMS != nil || other.LossPct == nil {
		t.Errorf("a source that no node measured: %+v", other)
	}
	for _, s := range r.Streams {
		// (60 + 20) / 2, a packet and the buffer.
		if s.MOS.DelayFrom != DelayMeasured || !near(s.MOS.DelayMS, 40+20+40, 0.5) {
			t.Errorf("%s: delay %s, %s", s.Direction, show(s.MOS.DelayMS), s.MOS.DelayFrom)
		}
	}
}

// Requirements: 006/FR-002, 006/FR-003
func TestReportedScore(t *testing.T) {
	l := lab.New(t)
	l.Answered("0")
	l.Both("edge", 1000, 31000)
	voip := &agentv1.RtcpVoipMetrics{Ssrc: 0x1000, LossRate: 128, DiscardRate: 64, BurstDuration: 200, RFactor: 71, MosLq: 38, MosCq: 36, RoundTripDelay: 0, EndSystemDelay: 120}
	l.RTCP("edge", 9000, &agentv1.RtcpPacket{Type: 207, VoipMetrics: []*agentv1.RtcpVoipMetrics{voip}})
	r := run(l)
	v := r.Reports[0].VoIP
	if v == nil || !near(v.LossPct, 50, 0) || !near(v.DiscardPct, 25, 0) || v.RoundTripMS != nil || show(v.EndSystemMS) != "120" || !near(v.R, 71, 0) || !near(v.MOSListening, 3.8, 0.001) {
		t.Fatalf("%+v", v)
	}
	if s := r.Scores[0]; s.Direction != writeq.FromCaller || s.Estimated || !near(s.MOS, 3.6, 0.001) {
		t.Errorf("score of what the callee heard: %+v", s)
	}
	if s := r.Scores[1]; !s.Estimated || !near(s.MOS, 4.409, 0.001) || s.DelayFrom != DelayAssumed {
		t.Errorf("score of what the caller heard: %+v", s)
	}
	if mos, est := r.MOSx100(); show(mos) != "360" || show(est) != "false" {
		t.Errorf("of the call: %s, estimated %s", show(mos), show(est))
	}
	// An end that could not compute them.
	voip.RFactor, voip.MosLq, voip.MosCq = 127, 127, 127
	if r = run(l); r.Reports[0].VoIP.R != nil || !r.Scores[0].Estimated {
		t.Errorf("127 was taken for a value: %+v", r.Scores[0])
	}
}

// Requirements: 006/FR-003
func TestWithoutScore(t *testing.T) {
	for name, c := range map[string]struct{ formats, line, codec, reason string }{
		"wideband": {"9", "", "G722", ReasonCodec},
		"opus":     {"111", "rtpmap:111 opus/48000/2", "OPUS", ReasonCodec},
		"unknown":  {"98", "", "", ReasonCodec},
		"video":    {"video 34", "", "H263", ReasonNotVoice},
	} {
		l := lab.New(t)
		l.Answered(c.formats, c.line)
		pt := uint32(0)
		for _, x := range c.formats {
			if x >= '0' && x <= '9' {
				pt = 10*pt + uint32(x-'0')
			}
		}
		there, _ := l.Both("edge", 1000, 31000)
		there.Snapshot.Stats.PayloadType = pt
		l.Detail.Flows = l.Detail.Flows[:1]
		r := run(l)
		if s := r.Streams[0]; s.Codec != c.codec || s.MOS.MOS != nil || s.MOS.Reason != c.reason {
			t.Errorf("%s: codec %q, MOS %+v", name, s.Codec, s.MOS)
		}
		if mos, _ := r.MOSx100(); mos != nil || r.Scores[0].Reason != c.reason {
			t.Errorf("%s: %+v", name, r.Scores)
		}
	}
	// A fax: the voice stopped when the call changed to T.38, and only the
	// voice before it is measured.
	l := lab.New(t)
	l.Answered("0 101", "rtpmap:101 telephone-event/8000")
	there, _ := l.Both("edge", 1000, 5000)
	there.Snapshot.Stats.PayloadType = 101 // its last packet was a tone
	l.CSeq = 2
	l.Say(5000, Callee, "INVITE", lab.Media(lab.B, 20000, "t38"))
	l.Say(5100, Caller, "200 INVITE", lab.Media(lab.A, 10000, "t38"))
	if r := run(l); r.Streams[0].Codec != "PCMU" || r.Streams[0].MOS.MOS == nil {
		t.Errorf("the voice before a fax: %+v", r.Streams[0])
	}
}

// Requirements: 006/FR-005
func TestSessionTimes(t *testing.T) {
	l := lab.New(t)
	l.Say(0, Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
	l.Say(20, Callee, "100 INVITE", "")
	l.Say(40, Callee, "407 INVITE", "")
	l.Say(45, Caller, "ACK", "")
	l.CSeq = 2
	l.Say(60, Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
	l.Say(70, Callee, "100 INVITE", "")
	l.Say(900, Callee, "183 INVITE", lab.Media(lab.B, 20000, "0"))
	l.Say(2500, Callee, "180 INVITE", "")
	l.Say(6000, Callee, "200 INVITE", lab.Media(lab.B, 20000, "0"))
	l.Bye(16000)
	s := run(l).Session
	if show(s.SRDMS) != "900" || show(s.RingMS) != "900" || show(s.AnswerMS) != "6000" || show(s.SDDMS) != "30" || s.SRDFailed || show(s.DurationMS) != "10030" {
		t.Errorf("answered: SRD %s, ring %s, answer %s, SDD %s", show(s.SRDMS), show(s.RingMS), show(s.AnswerMS), show(s.SDDMS))
	}
	l = lab.New(t)
	l.Say(0, Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
	l.Say(3200, Callee, "503 INVITE", "")
	if s = run(l).Session; show(s.SRDMS) != "3200" || !s.SRDFailed || s.RingMS != nil || s.AnswerMS != nil {
		t.Errorf("refused: %+v", s)
	}
	l.Rec.Partial = true // the lab.Start was not seen
	if s = run(l).Session; s.SRDMS != nil {
		t.Errorf("partial: %+v", s)
	}
}
