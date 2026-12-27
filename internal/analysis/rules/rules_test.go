// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

const byRTP = callv1.CoverageBasis_COVERAGE_BASIS_RTP

// trial is a call and what one rule must say of it under each profile:
// "finding", "not_met", or the reasons why it was not evaluated.
type trial struct {
	name  string
	build func(l *lab.Lab)
	want  [3]string // conservative, standard, strict
	doc   *definitions.Document
	see   func(t *testing.T, f *writeq.Finding) // of the first profile with a finding
}

func all(s string) [3]string { return [3]string{s, s, s} }

func try(t *testing.T, rule string, trials []trial) {
	for _, c := range trials {
		t.Run(c.name, func(t *testing.T) {
			seen := false
			for i, profile := range definitions.ProductProfiles {
				l := lab.New(t)
				c.build(l)
				r := analyze(l, c.doc, profile)
				x := r.Outcomes[definitions.RuleIndex(rule)]
				got := x.Result
				if got == analysis.ResultNotEvaluated {
					got = strings.Join(x.Reasons, " ")
				}
				if got != c.want[i] {
					t.Errorf("%s: %s, want %s", profile, got, c.want[i])
				}
				n := slices.IndexFunc(r.Findings, func(f writeq.Finding) bool { return f.Rule == rule })
				if (n >= 0) != (got == analysis.ResultFinding) {
					t.Errorf("%s: %s with findings %+v", profile, got, r.Findings)
				}
				if n < 0 || seen {
					continue
				}
				seen = true
				f := &r.Findings[n]
				if f.Version != x.Version || f.Severity != definitions.Rules[definitions.RuleIndex(rule)].Severity[i] || len(f.Evidence) == 0 || f.From == nil {
					t.Errorf("%s: finding %+v", profile, f)
				}
				if c.see != nil {
					c.see(t, f)
				}
			}
			if c.see != nil && !seen {
				t.Error("no finding to look at")
			}
		})
	}
}

func analyze(l *lab.Lab, doc *definitions.Document, profile string) *analysis.Result {
	if doc == nil {
		doc = &definitions.Document{Format: 1}
	}
	set, ok := definitions.Compile(doc).WithProfile(profile)
	if !ok {
		panic(profile)
	}
	return analysis.Analyze(l.Rec, l.Detail, set, analysis.Options{Rules: All})
}

// measured checks a value beside its threshold.
func measured(value float64, unit string, threshold float64) func(*testing.T, *writeq.Finding) {
	return func(t *testing.T, f *writeq.Finding) {
		t.Helper()
		if f.Measured == nil || f.Measured.Value != value || f.Measured.Unit != unit {
			t.Errorf("measured %+v, want %v %s", f.Measured, value, unit)
		}
		if f.Threshold == nil || f.Threshold.Value != threshold || f.Threshold.Unit != unit || f.Threshold.Origin != writeq.OriginDefault {
			t.Errorf("threshold %+v, want %v", f.Threshold, threshold)
		}
	}
}

// caller is the media of the caller only, for some seconds after the answer.
func caller(l *lab.Lab, length int64) {
	l.Answered("0")
	l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.B, 20000), lab.Caller, 1000, 1000+length, 0)
	l.Bye(1000 + length)
	l.Cover("edge", lab.A, lab.B, byRTP)
}

// Requirements: 006/FR-008, 006/FR-010, 006/FR-025
func TestOneWay(t *testing.T) {
	try(t, "media.one-way", []trial{
		{name: "one direction", build: func(l *lab.Lab) { caller(l, 30000) }, want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			measured(30, "s", 10)(t, f)
			if f.Direction != writeq.FromCallee || f.Node != "edge" || f.Confidence == nil || *f.Confidence != 0.9 || !slices.Equal(f.Evidence, []string{"stream:edge:0", "message:3", "range:20261227T100001.000Z:20261227T100031.000Z"}) {
				t.Errorf("finding %+v", f)
			}
		}},
		{name: "seven seconds", build: func(l *lab.Lab) { caller(l, 7000) }, want: [3]string{"short", "short", "finding"}},
		{name: "both directions", build: func(l *lab.Lab) {
			l.Answered("0")
			l.Both("edge", 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, want: all("not_met")},
		{name: "not covered", build: func(l *lab.Lab) { caller(l, 30000); l.Detail.Coverage = nil }, want: all("one_direction_observed")},
	})
}

// Requirements: 006/FR-008, 006/FR-025
func TestNone(t *testing.T) {
	quiet := func(l *lab.Lab, length int64) {
		l.Answered("0")
		l.Bye(1000 + length)
		l.Cover("edge", lab.A, lab.B, byRTP)
	}
	try(t, "media.none", []trial{
		{name: "none", build: func(l *lab.Lab) { quiet(l, 30000) }, want: all("finding"), see: measured(30, "s", 10)},
		{name: "seven seconds", build: func(l *lab.Lab) { quiet(l, 7000) }, want: [3]string{"short", "short", "finding"}},
		{name: "one direction", build: func(l *lab.Lab) { caller(l, 30000) }, want: all("not_met")},
		{name: "not covered", build: func(l *lab.Lab) { quiet(l, 30000); l.Detail.Coverage = nil }, want: all("not_covered")},
	})
}

// lossy has a loss of the caller, in packets of 1501, and nothing else.
func lossy(l *lab.Lab, lost uint64) {
	l.Answered("0")
	_, back := l.Both("edge", 1000, 31000)
	st := l.Detail.Flows[0].Snapshot.Stats
	st.Packets, st.Lost = st.Packets-lost, lost
	back.Snapshot.Stats.JitterMs = new(2.0)
	l.Bye(31000)
}

func with(rule string, params map[string]any) *definitions.Document {
	return &definitions.Document{Format: 1, Rules: map[string]definitions.RuleChange{rule: {Parameters: params}}}
}

// Requirements: 006/FR-008, 006/FR-009, 006/FR-010
func TestLoss(t *testing.T) {
	try(t, "media.loss", []trial{
		{name: "four percent", build: func(l *lab.Lab) { lossy(l, 60) }, want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			measured(3.997, "%", 3)(t, f)
			if f.Direction != writeq.FromCaller || f.Parameters["source"] != "either" || f.Parameters["max_loss_pct"] != 3.0 || f.Parameters["min_packets"] != 250.0 {
				t.Errorf("finding %+v", f)
			}
		}},
		{name: "two percent", build: func(l *lab.Lab) { lossy(l, 30) }, want: [3]string{"not_met", "not_met", "finding"}},
		{name: "few packets", build: func(l *lab.Lab) {
			l.Answered("0")
			l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.B, 20000), lab.Caller, 1000, 3000, 50)
			l.Bye(3000)
		}, want: all("short no_rtcp")},
		{name: "only the receiver is looked at", build: func(l *lab.Lab) { lossy(l, 60) }, doc: with("media.loss", map[string]any{"source": "endpoint"}), want: all("no_rtcp")},
		{name: "no media", build: func(l *lab.Lab) { l.Answered("0"); l.Bye(31000) }, want: all("no_media_point")},
		{name: "fax", build: func(l *lab.Lab) {
			l.Answered("video 96", "rtpmap:96 H264/90000")
			l.Both("edge", 1000, 31000)
			l.Bye(31000)
		}, want: all("not_voice")},
	})
}

// Requirements: 006/FR-008, 006/FR-010
func TestJitter(t *testing.T) {
	shaky := func(ms float64) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			lossy(l, 0)
			l.Detail.Flows[1].Snapshot.Stats.JitterMs = &ms
		}
	}
	try(t, "media.jitter", []trial{
		{name: "forty", build: shaky(40), want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			measured(40, "ms", 30)(t, f)
			if f.Direction != writeq.FromCallee || !slices.Equal(f.Evidence, []string{"stream:edge:1"}) {
				t.Errorf("finding %+v", f)
			}
		}},
		{name: "twenty-five", build: shaky(25), want: [3]string{"not_met", "not_met", "finding"}},
		{name: "ten", build: shaky(10), want: all("not_met")},
	})
}

// Requirements: 006/FR-003, 006/FR-008
func TestMOS(t *testing.T) {
	try(t, "media.mos", []trial{
		{name: "much loss", build: func(l *lab.Lab) { lossy(l, 150) }, want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			if f.Measured.Value >= 3.6 || f.Measured.Value < 2 || f.Threshold.Value != 3.6 || f.Direction != writeq.FromCaller {
				t.Errorf("measured %+v, threshold %+v", f.Measured, f.Threshold)
			}
		}},
		{name: "no loss", build: func(l *lab.Lab) { lossy(l, 0) }, want: all("not_met")},
		{name: "a codec without reference", build: func(l *lab.Lab) {
			l.Answered("96", "rtpmap:96 X-OWN/8000")
			l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.B, 20000), lab.Caller, 1000, 31000, 60).Snapshot.Stats.PayloadType = 96
			l.Bye(31000)
		}, want: all("codec_without_reference")},
		{name: "no media", build: func(l *lab.Lab) { l.Answered("0"); l.Bye(31000) }, want: all("no_media_point")},
	})
}

// Requirements: 006/FR-008
func TestEarly(t *testing.T) {
	trunk := &definitions.Document{Format: 1, Trunks: []definitions.Trunk{{Name: "carrier-a", EarlyMediaExpected: true}}}
	ringing := func(media bool) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			l.Rec.TrunkOut = new("carrier-a")
			l.Say(0, lab.Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
			l.Say(500, lab.Callee, "183 INVITE", lab.Media(lab.B, 20000, "0"))
			l.Say(9000, lab.Callee, "200 INVITE", lab.Media(lab.B, 20000, "0"))
			from := int64(9000)
			if media {
				from = 600
			}
			l.Both("edge", from, 20000)
			l.Cover("edge", lab.A, lab.B, byRTP)
			l.Bye(20000)
		}
	}
	try(t, "media.early-missing", []trial{
		{name: "announced and missing", build: ringing(false), doc: trunk, want: all("finding"), see: measured(8.5, "s", 2)},
		{name: "announced and there", build: ringing(true), doc: trunk, want: all("not_met")},
		{name: "a trunk that does not say so", build: ringing(false), want: all("disabled")},
		{name: "not announced", build: func(l *lab.Lab) { caller(l, 20000); l.Rec.Trunk = new("carrier-a") }, doc: trunk, want: all("no_sdp")},
	})
}

// Requirements: 006/FR-008
func TestAddress(t *testing.T) {
	other := func(l *lab.Lab, announced bool) {
		lossy(l, 0)
		for _, f := range l.Detail.Flows {
			f.Snapshot.SdpOrigin = 1
		}
		if announced {
			f := l.Detail.Flows[1].Snapshot
			f.SdpAddressMismatch = mismatch("10.0.0.7", 20000, lab.S, 20000)
			f.Key.Src = f.SdpAddressMismatch.Observed
		}
	}
	contact := func(of string) func(l *lab.Lab) {
		return func(l *lab.Lab) { l.Contact = "1001@" + of; other(l, false) }
	}
	look := with("sdp.address-mismatch", map[string]any{"contact": true})
	try(t, "sdp.address-mismatch", []trial{
		{name: "another address", build: func(l *lab.Lab) { other(l, true) }, want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			if f.Direction != writeq.FromCallee || !slices.Equal(f.Evidence, []string{"stream:edge:1"}) || f.Threshold != nil {
				t.Errorf("finding %+v", f)
			}
		}},
		{name: "the same", build: func(l *lab.Lab) { other(l, false) }, want: all("not_met")},
		{name: "announced on another side of a server", build: func(l *lab.Lab) {
			other(l, true)
			l.ReInvite(20000, lab.Media(lab.A, 10000, "0"), lab.Media(lab.S, 20000, "0"))
		}, want: all("not_met")},
		{name: "another in Contact, not asked for", build: contact("10.0.0.7:5060"), want: all("not_met")},
		{name: "another in Contact", build: contact("10.0.0.7:5060"), doc: look, want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			if f.Direction != writeq.FromCaller || f.Evidence[0] != "message:1" {
				t.Errorf("finding %+v", f)
			}
		}},
		{name: "the same in Contact", build: contact(lab.A + ";transport=udp"), doc: look, want: all("not_met")},
		{name: "a name in Contact", build: contact("phone.example.com"), doc: look, want: all("not_met")},
		{name: "no media", build: func(l *lab.Lab) { l.Answered("0") }, want: all("no_media_point")},
	})
}

// Requirements: 006/FR-008
func TestNegotiation(t *testing.T) {
	answer := func(offer, reply string) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			l.Say(0, lab.Caller, "INVITE", lab.Media(lab.A, 10000, offer, "rtpmap:101 telephone-event/8000"))
			if len(reply) == 3 {
				l.Say(100, lab.Callee, reply+" INVITE", "")
				return
			}
			l.Say(100, lab.Callee, "200 INVITE", lab.Media(lab.B, 20000, reply, "rtpmap:97 G729/8000", "rtpmap:101 telephone-event/8000"))
		}
	}
	try(t, "sdp.negotiation-failure", []trial{
		{name: "488", build: answer("0 8", "488"), want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			if f.Measured.Value != 488 || !slices.Equal(f.Evidence, []string{"message:1", "message:2"}) {
				t.Errorf("finding %+v", f)
			}
		}},
		{name: "606", build: answer("0 8", "606"), want: all("finding")},
		{name: "486", build: answer("0 8", "486"), want: all("not_met")},
		{name: "none in common", build: answer("0 8", "9 "), want: all("finding")},
		{name: "the same with another number", build: answer("0 18", "97 "), want: all("not_met")},
		{name: "only the tones are common", build: answer("0 101", "8 101"), want: all("finding")},
		{name: "488 without an offer", build: func(l *lab.Lab) {
			l.Say(0, lab.Caller, "INVITE", "")
			l.Say(100, lab.Callee, "488 INVITE", "")
		}, want: all("no_sdp")},
	})
}

// Requirements: 006/FR-008
func TestAckTimeout(t *testing.T) {
	unacked := func(repeats int, change func(l *lab.Lab)) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			l.Say(0, lab.Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
			ok := l.Say(1000, lab.Callee, "200 INVITE", lab.Media(lab.B, 20000, "0"))
			for i := range repeats {
				l.Again(1500+int64(i)*1000, ok)
			}
			if change != nil {
				change(l)
			}
		}
	}
	bye := func(l *lab.Lab) { l.CSeq++; l.Say(33000, lab.Callee, "BYE", "") }
	try(t, "sip.ack-timeout", []trial{
		{name: "three times", build: unacked(3, bye), want: all("finding"), see: measured(3, "", 3)},
		{name: "twice", build: unacked(2, bye), want: [3]string{"not_met", "not_met", "finding"}},
		{name: "with an ACK", build: unacked(4, func(l *lab.Lab) { l.Say(9000, lab.Caller, "ACK", ""); bye(l) }), want: all("not_met")},
		{name: "the end was not seen", build: unacked(4, nil), want: all("partial_call")},
		{name: "the start was not seen", build: unacked(4, func(l *lab.Lab) { l.Rec.Partial = true; bye(l) }), want: all("partial_call")},
		{name: "one direction", build: unacked(4, func(l *lab.Lab) { bye(l); l.Detail.Hops = l.Detail.Hops[1:] }), want: all("one_direction_observed")},
		{name: "messages not kept", build: unacked(4, func(l *lab.Lab) { bye(l); l.Rec.Overflow = map[string]uint64{"hops": 1} }), want: all("overflow")},
		{name: "not answered", build: func(l *lab.Lab) { l.Say(0, lab.Caller, "INVITE", ""); l.Say(100, lab.Callee, "486 INVITE", "") }, want: all("not_answered")},
	})
}

// Requirements: 006/FR-008
func TestRetransmissions(t *testing.T) {
	again := func(n int) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			inv := l.Say(0, lab.Caller, "INVITE", "")
			for i := range n {
				l.Again(500<<i, inv)
			}
			l.Say(40000, lab.Callee, "200 INVITE", "")
		}
	}
	try(t, "sip.retransmissions", []trial{
		{name: "four times", build: again(4), want: all("finding"), see: measured(4, "", 4)},
		{name: "three times", build: again(3), want: [3]string{"not_met", "finding", "finding"}},
		{name: "twice", build: again(2), want: [3]string{"not_met", "not_met", "finding"}},
		{name: "once", build: again(1), want: all("not_met")},
	})
}

// Requirements: 006/FR-008
func TestAuthLoop(t *testing.T) {
	asked := func(n int, then string) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			for i := range n {
				l.Say(int64(i)*100, lab.Caller, "INVITE", "")
				l.Say(int64(i)*100+50, lab.Callee, "407 INVITE", "")
				l.CSeq++
			}
			l.Say(int64(n)*100, lab.Caller, "INVITE", "")
			l.Say(int64(n)*100+50, lab.Callee, then+" INVITE", "")
		}
	}
	try(t, "sip.auth-loop", []trial{
		{name: "four", build: asked(4, "403"), want: all("finding"), see: measured(4, "", 4)},
		{name: "three", build: asked(3, "403"), want: [3]string{"not_met", "finding", "finding"}},
		{name: "the usual one", build: asked(1, "200"), want: all("not_met")},
	})
}

// Requirements: 006/FR-005, 006/FR-008
func TestSetupTime(t *testing.T) {
	after := func(ms int64) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			l.Say(0, lab.Caller, "INVITE", "")
			l.Say(10, lab.Callee, "100 INVITE", "")
			l.Say(ms, lab.Callee, "180 INVITE", "")
		}
	}
	try(t, "session.srd", []trial{
		{name: "nine seconds", build: after(9000), want: all("finding"), see: func(t *testing.T, f *writeq.Finding) {
			measured(9, "s", 8)(t, f)
			if !slices.Equal(f.Evidence, []string{"message:1", "message:3"}) {
				t.Errorf("evidence %v", f.Evidence)
			}
		}},
		{name: "six seconds", build: after(6000), want: [3]string{"not_met", "not_met", "finding"}},
		{name: "one second", build: after(1000), want: all("not_met")},
		{name: "seen from the middle", build: func(l *lab.Lab) { after(9000)(l); l.Rec.Partial = true }, want: all("partial_call")},
		{name: "no response", build: func(l *lab.Lab) { l.Say(0, lab.Caller, "INVITE", "") }, want: all("not_answered")},
	})
}

// Requirements: 006/FR-008
func TestClockOffset(t *testing.T) {
	ahead := func(ms int64) func(l *lab.Lab) {
		return func(l *lab.Lab) {
			l.Say(0, lab.Caller, "INVITE", "")
			if ms != 0 {
				l.Detail.Hops[0].Observations[0].Correction = &callv1.ClockCorrection{NodeId: "edge", OffsetNs: ms * 1e6}
			}
		}
	}
	try(t, "clock.offset-applied", []trial{
		{name: "120 ms behind", build: ahead(-120), want: all("finding"), see: measured(-120, "ms", 50)},
		{name: "20 ms", build: ahead(20), want: all("not_met")},
		{name: "no correction", build: ahead(0), want: all("not_met")},
	})
}
