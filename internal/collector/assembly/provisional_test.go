// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly_test

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// floor is a shard that looks at its calls, with the closer behind it.
type floor struct {
	t      testing.TB
	clk    *clock.Fake
	reg    *metrics.Registry
	corr   *clockcorr.Corrector
	sh     *assembly.Shard
	index  *live.Index
	sub    *live.Subscription
	set    *definitions.Set
	paused bool
	drops  []nodes.Drop
	heard  func(string) (int64, bool)

	last   map[string][]live.Provisional // of each call, from its live rows
	stored map[string]*writeq.CallRecord
	n      uint64
	moved  []string // how calls in progress count
}

func newFloor(t testing.TB, start time.Time, profile string) *floor {
	f := &floor{t: t, clk: clock.NewFake(start), reg: metrics.New(), last: map[string][]live.Provisional{}, stored: map[string]*writeq.CallRecord{}}
	f.set = definitions.Compile(&definitions.Document{Profile: profile})
	an := closer.NewAnalysis(closer.AnalysisDeps{
		Set: func() *definitions.Set { return f.set }, Rules: rules.All, Metrics: f.reg, Paused: func() bool { return f.paused },
		Failed: func(rule, why string) { t.Errorf("%s: %s", rule, why) },
	})
	cl, err := closer.New(func(writeq.Record) {}, an, f.reg)
	if err != nil {
		t.Fatal(err)
	}
	cl.SetDayRule(storage.DayRule{})
	f.corr = clockcorr.New(goldenstage.ClockConfig, nil, f.reg)
	f.index = live.NewIndex(1)
	hub := live.NewHub(1, 1<<14, f.index, f.reg, f.clk.Now)
	f.sub, _ = hub.Subscribe(nil, access.Everything())
	f.sh = assembly.NewShard(0, goldenstage.ShardConfig, assembly.Deps{
		Clock: f.clk, Corrector: f.corr, Flows: ingest.NewFlowIndex(100000), Index: f.index, Hub: hub, Metrics: f.reg, Looks: an, Names: assembly.NewNames(func() *definitions.Set { return f.set }),
		Closed: func(c *assembly.Call) { f.stored[c.CallID] = cl.Record(c) },
		Moved: func(before, after *assembly.Presence) {
			say := func(p *assembly.Presence) string {
				if p == nil {
					return "-"
				}
				return fmt.Sprintf("%s in=%s out=%s finding=%t", p.Node, p.TrunkIn, p.TrunkOut, p.Finding)
			}
			f.moved = append(f.moved, say(before)+" > "+say(after))
		},
		Drops: func(node string, from, to int64) (out []nodes.Drop) {
			for _, x := range f.drops {
				if x.Node == node && x.FromNS <= to && x.ToNS >= from {
					out = append(out, x)
				}
			}
			return out
		},
		Heard: func(node string) (int64, bool) {
			if f.heard == nil {
				return 0, false
			}
			return f.heard(node)
		},
	})
	return f
}

// to lets the time pass, with a tick every half second.
func (f *floor) to(at time.Time) {
	for next := f.clk.Now().Add(500 * time.Millisecond); !next.After(at); next = next.Add(500 * time.Millisecond) {
		f.clk.AdvanceTo(next)
		f.sh.Tick(next)
		f.read()
	}
	if at.After(f.clk.Now()) {
		f.clk.AdvanceTo(at)
	}
}

func (f *floor) read() {
	for {
		select {
		case e := <-f.sub.C:
			if e.Row != nil && e.Type != live.CallClosed {
				f.last[e.Row.CallID] = e.Row.Provisional
			}
		default:
			return
		}
	}
}

func (f *floor) handle(it ingest.Item) {
	f.n++
	it.Arrival = f.n
	f.sh.Handle(it)
}

// say writes findings to compare them: those of a call whose end was not seen
// without their end.
func say(rule string, sev, direction, unit string, least float64, from time.Time, to *time.Time) string {
	end := "goes on"
	if to != nil {
		end = to.UTC().Format("15:04:05.000")
	}
	return fmt.Sprintf("%s %s %s >%g %s %s-%s", rule, sev, direction, least, unit, from.UTC().Format("15:04:05.000"), end)
}

// The look at a call in progress and the evaluation at its close say the
// same.
//
// Requirements: 006/FR-025, 006/FR-026
func TestProvisionalFindingsAreThoseOfTheClose(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../../testdata/golden")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	compared, found := 0, 0
	for _, c := range cases {
		loaded, err := goldenstage.Load(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, profile := range definitions.ProductProfiles {
			f := newFloor(t, time.Unix(0, loaded.Start), profile)
			f.set, _ = loaded.Definitions.WithProfile(profile)
			f.drops = loaded.Drops
			for _, in := range loaded.Inputs {
				f.to(time.Unix(0, in.At))
				if in.Clock != nil {
					f.corr.Measured(in.Clock.Node, f.clk.Now(), in.Clock.OffsetNS)
					continue
				}
				f.handle(*in.Item)
			}
			f.to(f.clk.Now().Add(3500 * time.Millisecond)) // the last look, and its event
			ended := map[string]bool{}
			for _, call := range f.sh.Calls() {
				ended[call.CallID] = call.State != assembly.Confirmed
				f.sh.CloseCall(call, assembly.CloseShutdown, f.clk.Now())
			}
			begun := 0
			for _, m := range f.moved {
				before, after, _ := strings.Cut(m, " > ")
				if before == "-" {
					begun++
				}
				if after == "-" {
					begun--
				}
			}
			if begun != 0 || len(f.moved) < 2*len(f.stored) {
				t.Errorf("%s: %d calls still count as in progress: %q", c.Dir, begun, f.moved)
			}
			for id, r := range f.stored {
				var got, want []string
				for _, p := range f.last[id] {
					until := p.Until
					if !ended[id] {
						until = nil
					}
					got = append(got, say(p.Rule, p.Severity, p.Direction, p.Threshold.Unit, p.Threshold.Value, p.Since, until))
				}
				for _, x := range r.Findings {
					if x.Rule != "media.one-way" && x.Rule != "media.none" {
						continue
					}
					to := x.To
					if !ended[id] {
						to = nil
					}
					want = append(want, say(x.Rule, x.Severity.String(), x.Direction, x.Threshold.Unit, x.Threshold.Value, *x.From, to))
				}
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("%s, %s, %s:\n so far %s\n stored %s", c.ID, profile, id, strings.Join(got, "\n        "), strings.Join(want, "\n        "))
				}
				compared++
				found += len(got)
			}
		}
	}
	if compared < 100 || found < 6 {
		t.Errorf("%d calls compared, with %d findings", compared, found)
	}
}

var (
	noon = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	from = netip.MustParseAddrPort("192.0.2.10:5060")
	to   = netip.MustParseAddrPort("198.51.100.20:5060")
)

const callID = "so-far@example.com"

func at(sec float64) time.Time { return noon.Add(time.Duration(sec * float64(time.Second))) }

// message of the call of these tests. The caller has media at port 40000 and
// the callee at 50000.
func (f *floor) message(sec float64, line string, cseq int, back bool, direction string) {
	f.t.Helper()
	f.to(at(sec))
	src, dst, media, tags := from, to, "192.0.2.10 40000", [2]string{"a", "b"}
	method, isRequest := strings.CutPrefix(line, "!")
	first := "SIP/2.0 200 OK"
	if isRequest {
		first = method + " sip:1002@example.org SIP/2.0"
	}
	if back {
		src, dst, media = to, from, "198.51.100.20 50000"
	}
	toTag := ";tag=" + tags[1]
	if method == "INVITE" && isRequest && cseq == 1 {
		toTag = ""
	}
	body := ""
	if direction != "" {
		ip, port, _ := strings.Cut(media, " ")
		body = fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 %[1]s\r\ns=-\r\nc=IN IP4 %[1]s\r\nt=0 0\r\nm=audio %[2]s RTP/AVP 0\r\na=%[3]s\r\n", ip, port, direction)
	}
	raw := fmt.Sprintf("%s\r\nVia: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK%d%s\r\nFrom: <sip:1001@example.com>;tag=%s\r\nTo: <sip:1002@example.org>%s\r\nCall-ID: %s\r\nCSeq: %d %s\r\nContent-Type: application/sdp\r\nContent-Length: %d\r\n\r\n%s",
		first, cseq, method, tags[0], toTag, callID, cseq, method, len(body), body)
	it, err := ingest.NewSIP(ingest.SourceAgent, "edge", at(sec).UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, []byte(raw))
	if err != nil {
		f.t.Fatal(err)
	}
	f.handle(it)
}

func (f *floor) answered() {
	f.message(0, "!INVITE", 1, false, "sendrecv")
	f.message(1, "INVITE", 1, true, "sendrecv")
	f.message(1.1, "!ACK", 1, false, "")
}

// media tells every second what a flow had until then, from a moment to
// another. There are 50 packets for each second with media.
type media struct {
	back     bool
	from, to float64
	pause    [2]float64 // without packets
}

func (f *floor) media(until float64, flows ...media) {
	f.t.Helper()
	for sec := f.clk.Now().Sub(noon).Truncate(time.Second).Seconds() + 1; sec <= until; sec++ {
		f.to(at(sec))
		for _, m := range flows {
			if sec < m.from {
				continue
			}
			last := min(sec, m.to)
			st := &agentv1.RtpStats{FirstAtNs: at(m.from).UnixNano()}
			talk := last - m.from
			if m.pause[1] > 0 && sec > m.pause[0] {
				if last < m.pause[1] {
					last = m.pause[0]
					talk = last - m.from
				} else {
					gap := m.pause[1] - m.pause[0]
					talk -= gap
					ns := int64(gap * 1e9)
					st.SilenceCount, st.SilenceTotalNs, st.SilenceLongestNs = 1, ns, ns
					st.SilenceRecent = []*agentv1.SilencePeriod{{StartNs: at(m.pause[0]).UnixNano(), LengthNs: ns}}
				}
			}
			st.LastAtNs, st.Packets, st.Bytes = at(last).UnixNano(), uint64(50*talk)+1, uint64(50*talk)*160
			src, dst, dir := netip.MustParseAddrPort("192.0.2.10:40000"), netip.MustParseAddrPort("198.51.100.20:50000"), agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER
			if m.back {
				src, dst, dir = dst, src, agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
			}
			ep := func(a netip.AddrPort) *agentv1.Endpoint {
				return &agentv1.Endpoint{Ip: a.Addr().AsSlice(), Port: uint32(a.Port())}
			}
			it, err := ingest.FromFlowSnapshot("edge", &agentv1.FlowSnapshot{
				CallId: []byte(callID), Key: &agentv1.FlowKey{Src: ep(src), Dst: ep(dst)}, Direction: dir, Stats: st,
			})
			if err != nil {
				f.t.Fatal(err)
			}
			f.handle(it)
		}
	}
}

func (f *floor) now() []live.Provisional {
	f.t.Helper()
	rows := f.index.Part(0).Len()
	if rows != 1 {
		f.t.Fatalf("%d calls", rows)
	}
	return f.last[callID]
}

func one(t *testing.T, list []live.Provisional, rule, direction string) live.Provisional {
	t.Helper()
	if len(list) != 1 || list[0].Rule != rule || list[0].Direction != direction {
		t.Fatalf("got %+v, want one of %s %s", list, rule, direction)
	}
	return list[0]
}

func near(t *testing.T, name string, got, want time.Time, within time.Duration) {
	t.Helper()
	if d := got.Sub(want); d < -within || d > within {
		t.Errorf("%s is %s, want %s", name, got.Format("15:04:05.000"), want.Format("15:04:05.000"))
	}
}

// Requirements: 006/FR-026
func TestOneWayMediaSoFar(t *testing.T) {
	f := newFloor(t, noon, "")
	f.answered()
	there, back := media{from: 1, to: 1e6}, media{back: true, from: 1, to: 1e6, pause: [2]float64{30, 50}}
	f.media(39, there, back)
	if got := f.now(); len(got) != 0 {
		t.Fatalf("before the minimum duration: %+v", got)
	}
	f.media(44, there, back) // 10 s, and not more than 5 later
	p := one(t, f.now(), "media.one-way", writeq.FromCallee)
	if !p.Open() || p.Severity != "warning" || p.Threshold != (live.Threshold{Value: 10, Unit: "s"}) {
		t.Errorf("%+v", p)
	}
	near(t, "the start", p.Since, at(30), 200*time.Millisecond)
	f.media(56, there, back) // the media came back
	p = one(t, f.now(), "media.one-way", writeq.FromCallee)
	if p.Open() {
		t.Fatal("it goes on although the media came back")
	}
	near(t, "the end", *p.Until, at(50), time.Second) // the precision of a snapshot
	f.media(120, there, back)                         // and it stays
	if got := f.now(); len(got) != 1 {
		t.Errorf("later: %+v", got)
	}
	f.message(121, "!BYE", 2, false, "")
	f.to(at(130))
	if got := f.now(); len(got) != 1 || got[0].Open() {
		t.Errorf("after the end: %+v", got)
	}
	for _, c := range f.sh.Calls() {
		f.sh.CloseCall(c, assembly.CloseBye, f.clk.Now())
	}
	// It counts as a call in progress with a finding while that lasts.
	if len(f.moved) != 4 || !strings.HasPrefix(f.moved[0], "- > ") || !strings.HasSuffix(f.moved[1], "finding=true") ||
		!strings.HasSuffix(f.moved[2], "finding=false") || !strings.HasSuffix(f.moved[3], " > -") {
		t.Errorf("it moved %d times: %q", len(f.moved), f.moved)
	}
}

// Requirements: 006/FR-026
func TestHoldEndsAFindingSoFar(t *testing.T) {
	f := newFloor(t, noon, "")
	f.answered()
	there, back := media{from: 1, to: 1e6}, media{back: true, from: 1, to: 1e6, pause: [2]float64{20, 1e5}}
	f.media(35, there, back)
	if p := one(t, f.now(), "media.one-way", writeq.FromCallee); !p.Open() {
		t.Fatalf("%+v", p)
	}
	f.media(40, there, back)
	f.message(40, "!INVITE", 2, false, "sendonly")
	f.message(40.1, "INVITE", 2, true, "recvonly")
	f.media(44, there, back)
	p := one(t, f.now(), "media.one-way", writeq.FromCallee)
	if p.Open() {
		t.Fatal("it goes on while the call is on hold")
	}
	near(t, "the end", *p.Until, at(40.1), 200*time.Millisecond)
	f.media(90, there, back)
	if again := one(t, f.now(), "media.one-way", writeq.FromCallee); !again.Same(p) {
		t.Errorf("on hold it changed to %+v", again)
	}
}

// Requirements: 006/FR-025, 006/FR-026
func TestNoMediaSoFar(t *testing.T) {
	f := newFloor(t, noon, "")
	f.answered()
	both := []media{{from: 1, to: 20}, {back: true, from: 1, to: 20}}
	f.media(26, both...)
	if got := f.now(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	f.media(34, both...)
	p := one(t, f.now(), "media.none", "")
	if !p.Open() {
		t.Error("it ended")
	}
	near(t, "the start", p.Since, at(20), 200*time.Millisecond)
}

// An agent that is not connected says nothing of the media.
//
// Requirements: 006/FR-025, 006/FR-026
func TestAnAgentThatIsLateGivesNoFinding(t *testing.T) {
	f := newFloor(t, noon, "")
	f.heard = func(string) (int64, bool) { return min(f.clk.Now().UnixNano(), at(20.5).UnixNano()), true }
	f.answered()
	f.media(20, media{from: 1, to: 1e6}, media{back: true, from: 1, to: 1e6})
	f.to(at(60))
	if got := f.now(); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

// Requirements: 006/FR-026, 006/FR-038
func TestLooksGiveWayUnderPressure(t *testing.T) {
	f := newFloor(t, noon, "")
	f.paused = true
	f.answered()
	there := media{from: 1, to: 1e6}
	back := media{back: true, from: 1, to: 5}
	f.media(40, there, back)
	if n := f.reg.Histogram("collector_analysis_seconds", "live").Count(); n != 0 || len(f.now()) != 0 {
		t.Errorf("%d looks under pressure, found %+v", n, f.now())
	}
	f.paused = false
	f.media(43, there, back)
	one(t, f.now(), "media.one-way", writeq.FromCallee)
}

// Media that was missing before the first evaluation is found by it, and a
// silence that lasts until the end of the call is not taken for its end.
//
// Requirements: 006/FR-026
func TestOnlyCallsWithTheirMediaAreNotEvaluated(t *testing.T) {
	for name, back := range map[string]media{
		"late":           {back: true, from: 7, to: 1e6},
		"stops early":    {back: true, from: 1, to: 1e6, pause: [2]float64{2, 9}},
		"until the end":  {back: true, from: 1, to: 14},
		"after a while":  {back: true, from: 1, to: 1e6, pause: [2]float64{40, 46}},
		"never answered": {back: true, from: 1e5, to: 1e6},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFloor(t, noon, "")
			f.answered()
			there := media{from: 1, to: 1e6}
			f.media(18, there, back)
			if back.pause[0] == 40 {
				if n := f.reg.Histogram("collector_analysis_seconds", "live").Count(); n != 0 {
					t.Errorf("%d evaluations before the silence", n)
				}
				f.media(50, there, back)
			}
			f.message(51, "!BYE", 2, false, "")
			f.to(at(60))
			if n := f.reg.Histogram("collector_analysis_seconds", "live").Count(); n == 0 {
				t.Error("the rules never ran")
			}
		})
	}
}

// Requirements: 006/FR-009, 006/FR-026
func TestARuleOffStopsItsFindingsSoFar(t *testing.T) {
	f := newFloor(t, noon, "")
	f.answered()
	there, back := media{from: 1, to: 1e6}, media{back: true, from: 1, to: 5}
	f.media(20, there, back)
	one(t, f.now(), "media.one-way", writeq.FromCallee)
	off := map[string]definitions.RuleChange{"media.one-way": {Enabled: new(false)}, "media.none": {Enabled: new(false)}}
	f.set = definitions.Compile(&definitions.Document{Rules: off})
	f.media(28, there, back)
	if got := f.now(); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

// Requirements: 006/FR-026, 006/FR-038
func TestLooksEndWithTheCall(t *testing.T) {
	f := newFloor(t, noon, "")
	f.answered()
	f.media(20, media{from: 1, to: 1e6}, media{back: true, from: 1, to: 1e6})
	calm := f.reg.Histogram("collector_analysis_seconds", "live").Count()
	if calm != 0 {
		t.Errorf("the rules ran %d times on a call with media in both directions", calm)
	}
	f.message(21, "!BYE", 2, false, "")
	f.to(at(30))
	if n := f.reg.Histogram("collector_analysis_seconds", "live").Count(); n != 0 {
		t.Errorf("the rules ran %d times after its end", n)
	}
	n := f.reg.Histogram("collector_analysis_seconds", "live").Count()
	f.to(at(40))
	if after := f.reg.Histogram("collector_analysis_seconds", "live").Count(); after != n {
		t.Errorf("%d looks after the end", after-n)
	}
	f.to(at(80))
	if f.sh.Len() != 0 || f.sh.Looks() != 0 {
		t.Errorf("%d calls and %d looks are left", f.sh.Len(), f.sh.Looks())
	}
}

// The cost of the looks at 5,000 calls for a second, which 006 SC-013 limits
// to 3 % of a core: 30 ms. calm have media in both directions; the others
// miss one.
func BenchmarkLooks(b *testing.B) {
	for _, x := range []struct {
		name string
		back media
	}{{"calm", media{back: true, from: 1, to: 1e6}}, {"one-way", media{back: true, from: 1, to: 30}}} {
		b.Run(x.name, func(b *testing.B) {
			f := newFloor(b, noon, "")
			f.answered()
			f.media(120, media{from: 1, to: 1e6}, x.back)
			f.message(120.1, "!INFO", 2, false, "") // something changed, so that the rules run
			f.media(122, media{from: 1, to: 1e6}, x.back)
			c := f.sh.Calls()[0]
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				f.sh.LookNow(c, f.clk.Now())
			}
			b.ReportMetric(2500*float64(b.Elapsed().Microseconds())/1000/float64(b.N), "ms/s-at-5000-calls")
		})
	}
}
