// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

const sec = int64(time.Second)

// totals adds every column of a series.
func totals(p *callv1.StreamSeries) (packets, bytes, lost int64) {
	for i := range p.Packets {
		packets += int64(p.Packets[i])
		bytes += int64(p.Bytes[i])
		lost += int64(p.Lost[i])
	}
	return packets, bytes, lost
}

// talk feeds a stream of 50 packets per second, one snapshot each second.
func talk(s *Series, from, seconds int64, st *agentv1.RtpStats) {
	jitter := 2.5
	for i := int64(1); i <= seconds; i++ {
		st.Packets += 50
		st.Bytes += 50 * 172
		if i%7 == 0 {
			st.Lost++
		}
		st.LastAtNs, st.JitterMs = from+i*sec, &jitter
		s.add(st)
	}
}

// Requirements: 006/FR-004
func TestSeriesSteps(t *testing.T) {
	b := NewSeriesBudget(1<<20, metrics.New())
	st := &agentv1.RtpStats{FirstAtNs: 100 * sec}
	s := b.newSeries(5 * time.Second)
	talk(s, 100*sec, 12, st)
	p := s.Proto()
	if p.StartNs != 100*sec || p.StepMs != 5000 || len(p.Packets) != 3 || len(p.Gap) != 0 {
		t.Fatalf("%v", p)
	}
	// The snapshot of second 5 begins the second step.
	if p.Packets[0] != 200 || p.Packets[1] != 250 || p.Packets[2] != 150 || p.Lost[1] != 1 || p.Lost[0] != 0 || p.JitterUs[2] != 2500 {
		t.Errorf("%v", p)
	}

	// A silence leaves steps without packets, and is not a gap.
	st.SilenceTotalNs = 20 * sec
	talk(s, 132*sec, 3, st)
	p = s.Proto()
	if len(p.Packets) != 8 || p.Packets[3] != 0 || p.JitterUs[4] != -1 || len(p.Gap) != 0 {
		t.Errorf("after a silence: %v", p)
	}
	if n, by, l := totals(p); n != int64(st.Packets) || by != int64(st.Bytes) || l != int64(st.Lost) {
		t.Errorf("the columns add up to %d %d %d, the stream has %v", n, by, l, st)
	}
}

// Requirements: 006/FR-004
func TestSeriesJoins(t *testing.T) {
	b := NewSeriesBudget(1<<20, metrics.New())
	for _, c := range []struct {
		seconds int64
		points  int
		stepMS  uint32
	}{
		{1199, 240, 5000}, {1200, 121, 10000}, {3600, 181, 20000}, {86400, 136, 640000},
	} {
		st := &agentv1.RtpStats{FirstAtNs: sec}
		s := b.newSeries(5 * time.Second)
		talk(s, sec, c.seconds, st)
		p := s.Proto()
		if len(p.Packets) != c.points || p.StepMs != c.stepMS {
			t.Errorf("%d s: %d points of %d ms", c.seconds, len(p.Packets), p.StepMs)
		}
		if len(p.Bytes) != c.points || len(p.Lost) != c.points || len(p.JitterUs) != c.points {
			t.Errorf("%d s: columns of different length", c.seconds)
		}
		if n, by, l := totals(p); n != int64(st.Packets) || by != int64(st.Bytes) || l != int64(st.Lost) {
			t.Errorf("%d s: the columns add up to %d %d %d, the stream has %d %d %d", c.seconds, n, by, l, st.Packets, st.Bytes, st.Lost)
		}
		s.release()
	}
	if b.used.Load() != 0 {
		t.Errorf("%d bytes left", b.used.Load())
	}
}

// Counters that jump mark their step, and those that go back start again.
//
// Requirements: 006/FR-004
func TestSeriesJumps(t *testing.T) {
	b := NewSeriesBudget(1<<20, metrics.New())
	st := &agentv1.RtpStats{FirstAtNs: sec}
	s := b.newSeries(5 * time.Second)
	talk(s, sec, 10, st)
	st.Packets, st.Bytes, st.Lost, st.LastAtNs = st.Packets+1500, st.Bytes+1500*172, st.Lost+4, 41*sec // batches of 30 s lost
	s.add(st)
	p := s.Proto()
	if len(p.Packets) != 9 || p.Packets[8] != 1500 || len(p.Gap) != 1 || p.Gap[0] != 8 {
		t.Errorf("a jump: %v", p)
	}

	// The agent started again: its counters begin at zero.
	before := int64(st.Packets)
	again := &agentv1.RtpStats{FirstAtNs: 42 * sec}
	talk(s, 42*sec, 3, again)
	if n, _, _ := totals(s.Proto()); n != before+150 {
		t.Errorf("after a restart the columns add up to %d", n)
	}
	// Packets that arrive late lower the loss.
	lost := again.Lost + 3
	again.Lost, again.Packets, again.LastAtNs = lost, again.Packets+50, 46*sec
	s.add(again)
	again.Lost, again.Packets, again.LastAtNs = lost-2, again.Packets+50, 47*sec
	s.add(again)
	if _, _, l := totals(s.Proto()); l != int64(5+again.Lost) {
		t.Errorf("loss of %d", l)
	}
	// Neither the same snapshot again nor a clock that goes back adds a point.
	n := len(s.Proto().Packets)
	s.add(again)
	again.Packets, again.LastAtNs = again.Packets+1, sec/2
	s.add(again)
	if got := len(s.Proto().Packets); got != n {
		t.Errorf("%d points, want %d", got, n)
	}
}

// Requirements: 006/FR-004, 006/FR-038
func TestSeriesBudget(t *testing.T) {
	reg := metrics.New()
	b := NewSeriesBudget(3*minPoints*pointSize, reg)
	a, c := b.newSeries(5*time.Second), b.newSeries(5*time.Second)
	st := &agentv1.RtpStats{FirstAtNs: sec}
	talk(a, sec, 1000, st) // takes the third part and then joins in place of growing
	if len(a.pts) > 2*minPoints || b.used.Load() > 3*minPoints*pointSize {
		t.Errorf("%d points, %d bytes", len(a.pts), b.used.Load())
	}
	if n, _, _ := totals(a.Proto()); n != int64(st.Packets) {
		t.Errorf("%d packets, want %d", n, st.Packets)
	}
	if b.newSeries(5*time.Second) != nil || reg.Counter("collector_series_refused_total").Value() != 1 {
		t.Error("a series over the limit was not refused and counted")
	}
	if got := reg.Gauge("collector_series_bytes").Value(); got != float64(b.used.Load()) {
		t.Errorf("collector_series_bytes is %v", got)
	}
	a.release()
	a.release()
	c.release()
	if b.used.Load() != 0 || b.newSeries(5*time.Second) == nil {
		t.Errorf("%d bytes after the calls ended", b.used.Load())
	}
	b.SetMax(0)
	if b.newSeries(5*time.Second) != nil {
		t.Error("a limit of 0 keeps a series")
	}
	var none *Series
	none.add(st)
	none.release()
	if none.Proto() != nil || none.clone() != nil {
		t.Error("a series that was not kept has content")
	}
}

func (e *env) stream(node string, tms int64, k *agentv1.FlowKey, st *agentv1.RtpStats) {
	e.t.Helper()
	it, err := ingest.FromFlowSnapshot(node, &agentv1.FlowSnapshot{
		Key:    k,
		CallId: []byte("a84b4c76e66710@example.com"), Stats: st,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.clk.AdvanceTo(t0.Add(time.Duration(tms) * time.Millisecond))
	e.sh.Handle(it)
}

// Each stream has its own series, and what came before the answer is kept.
// The end of the call gives the memory back.
//
// Requirements: 006/FR-001, 006/FR-004
func TestSeriesOfCall(t *testing.T) {
	e := newEnv(t)
	at := func(tms int64) int64 { return t0.UnixNano() + tms*ms }
	e.send("a", 0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", sdp: "192.0.2.10:4000"})
	e.send("a", 100, bob, alice, msg{status: 183, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t", sdp: "203.0.113.20:5000"})
	down, up := key("203.0.113.20:5000", "192.0.2.10:4000"), key("192.0.2.10:4000", "203.0.113.20:5000")
	e.stream("a", 1000, down, &agentv1.RtpStats{Packets: 40, Bytes: 40, FirstAtNs: at(200), LastAtNs: at(1000), Ssrc: 1})
	e.stream("a", 2000, down, &agentv1.RtpStats{Packets: 90, Bytes: 90, FirstAtNs: at(200), LastAtNs: at(2000), Ssrc: 1})
	e.send("a", 2500, bob, alice, msg{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t"})
	// Another point sent its counters later, but they are of before the answer.
	e.stream("b", 2600, down, &agentv1.RtpStats{Packets: 80, Bytes: 80, FirstAtNs: at(200), LastAtNs: at(2400), Ssrc: 1})
	e.stream("a", 9000, down, &agentv1.RtpStats{Packets: 440, Bytes: 440, FirstAtNs: at(200), LastAtNs: at(9000), Ssrc: 1})
	e.stream("a", 9000, up, &agentv1.RtpStats{Packets: 300, Bytes: 300, FirstAtNs: at(2600), LastAtNs: at(9000), Ssrc: 2})
	e.stream("b", 9000, down, &agentv1.RtpStats{Packets: 430, Bytes: 430, FirstAtNs: at(200), LastAtNs: at(9000), Ssrc: 1})

	c := e.call()
	if len(c.Flows) != 3 {
		t.Fatalf("%d flows", len(c.Flows))
	}
	want := map[*Flow]uint64{c.Flows[0]: 90, c.Flows[1]: 80, c.Flows[2]: 0}
	for f, n := range want {
		if f.AtAnswer.GetPackets() != n || (f.AtAnswer == nil) != (n == 0) {
			t.Errorf("%s %v: %d packets before the answer, want %d", f.Node, f.Key, f.AtAnswer.GetPackets(), n)
		}
		if got, _, _ := totals(f.Series.Proto()); got != int64(f.Snapshot.GetStats().GetPackets()) {
			t.Errorf("%s %v: the series has %d packets", f.Node, f.Key, got)
		}
	}
	// A copy does not change with the call.
	cp := c.clone()
	n := len(cp.Flows[0].Series.pts)
	e.stream("a", 90000, down, &agentv1.RtpStats{Packets: 900, Bytes: 900, FirstAtNs: at(200), LastAtNs: at(90000), Ssrc: 1})
	if len(cp.Flows[0].Series.pts) != n || len(c.Flows[0].Series.pts) == n {
		t.Error("the copy shares the series")
	}
	if e.sh.d.Series.used.Load() == 0 {
		t.Error("the series are not counted")
	}
	e.sh.CloseCall(c, CloseBye, e.clk.Now())
	if u := e.sh.d.Series.used.Load(); u != 0 {
		t.Errorf("%d bytes after the call ended", u)
	}
	if c.Flows[0].Series.Proto() == nil {
		t.Error("the closed call lost its series")
	}
}

func BenchmarkSeriesAdd(b *testing.B) {
	s := NewSeriesBudget(1<<20, metrics.New()).newSeries(5 * time.Second)
	st := &agentv1.RtpStats{FirstAtNs: 1}
	b.ReportAllocs()
	for i := range b.N {
		st.Packets, st.LastAtNs = st.Packets+50, int64(i)*sec
		s.add(st)
	}
}
