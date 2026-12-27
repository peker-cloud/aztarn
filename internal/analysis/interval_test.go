// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

const (
	byRTP = callv1.CoverageBasis_COVERAGE_BASIS_RTP
	bySIP = callv1.CoverageBasis_COVERAGE_BASIS_SIP
)

// tenSeconds are the minimums of the rules by default.
func tenSeconds(string) (bool, time.Duration, time.Duration) {
	return true, 10 * time.Second, 30 * time.Second
}

// check compares what was found, "" meaning that the condition was not met.
func check(t *testing.T, x Interval, reason string) {
	t.Helper()
	switch {
	case reason == "" && (x.Found || !x.Evaluated):
		t.Errorf("not evaluated for %v, or found %v", x.Reasons, x.Found)
	case reason != "" && (x.Found || x.Evaluated || !slices.Equal(x.Reasons, []string{reason})):
		t.Errorf("found %v, evaluated %v, reasons %v; want %s", x.Found, x.Evaluated, x.Reasons, reason)
	}
}

func found(t *testing.T, x Interval, from, to int64) {
	t.Helper()
	if !x.Found || !x.From.Equal(when(lab.MS(from))) || !x.To.Equal(when(lab.MS(to))) {
		t.Errorf("found %v from %s to %s (%v)", x.Found, x.From, x.To, x.Reasons)
	}
}

// there is media of the caller only.
func there(l *lab.Lab, from, to int64) *callv1.Flow {
	return l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.B, 20000), Caller, from, to, 0)
}

func back(l *lab.Lab, from, to int64) *callv1.Flow {
	return l.Stream("edge", lab.At(lab.B, 20000), lab.At(lab.A, 10000), Callee, from, to, 0)
}

// Media in one direction is found only where the other one would have been
// seen, and after the times that explain it were taken away.
//
// Requirements: 006/FR-025
func TestOneWayInterval(t *testing.T) {
	hold := func(l *lab.Lab, at int64) {
		l.ReInvite(at, lab.Media(lab.A, 10000, "0", "sendonly"), lab.Media(lab.B, 20000, "0", "recvonly"))
	}
	resume := func(l *lab.Lab, at int64) {
		l.ReInvite(at, lab.Media(lab.A, 10000, "0"), lab.Media(lab.B, 20000, "0"))
	}
	for _, c := range []struct {
		name     string
		build    func(l *lab.Lab)
		reason   string
		from, to int64 // when found
	}{
		{"covered by media", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 1000, 31000},
		{"covered by signaling", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.B, lab.A, bySIP)
		}, "", 1000, 31000},
		{"not covered", func(l *lab.Lab) { l.Answered("0"); there(l, 1000, 31000); l.Bye(31000) }, ReasonOneDirection, 0, 0},
		{"covered at another node", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			l.Bye(31000)
			l.Cover("other", lab.A, lab.B, byRTP)
		}, ReasonOneDirection, 0, 0},
		{"the media stopped before the end", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			back(l, 1000, 12000)
			l.Bye(60000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 12000, 31000},
		{"both", func(l *lab.Lab) {
			l.Answered("0")
			l.Both("edge", 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", -1, 0},
		{"on hold until the end", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			back(l, 1000, 5000)
			hold(l, 5000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, ReasonOnHold, 0, 0},
		{"after a hold", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 41000)
			back(l, 1000, 5000)
			hold(l, 5000)
			resume(l, 20000)
			l.Bye(41000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 20050, 41000},
		{"the callee moves to another address", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 10000)
			back(l, 1000, 10000)
			l.ReInvite(10000, lab.Media(lab.A, 10000, "0"), lab.Media(lab.S, 30000, "0"))
			l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.S, 30000), Caller, 10000, 31000, 0)
			l.Stream("edge", lab.At(lab.S, 30000), lab.At(lab.A, 10000), Callee, 10000, 31000, 0)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
			l.Cover("edge", lab.A, lab.S, byRTP)
		}, "", -1, 0},
		{"the node dropped data", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 21000)
			l.Bye(21000)
			l.Cover("edge", lab.A, lab.B, byRTP)
			l.Drop("edge", 10000, 12000)
		}, ReasonNodeDropped, 0, 0},
		{"another node dropped data", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 21000)
			l.Bye(21000)
			l.Cover("edge", lab.A, lab.B, byRTP)
			l.Drop("other", 10000, 12000)
		}, "", 1000, 21000},
		{"with silence suppression", func(l *lab.Lab) {
			l.Answered("0 13")
			there(l, 1000, 41000)
			back(l, 1000, 16000)
			l.Bye(41000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", -1, 0},
		{"with silence suppression, for longer", func(l *lab.Lab) {
			l.Answered("0 13")
			there(l, 1000, 51000)
			back(l, 1000, 16000)
			l.Bye(51000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 16000, 51000},
		{"a pause of the callee", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 61000)
			f := back(l, 1000, 61000)
			f.Series = &callv1.StreamSeries{StartNs: f.Snapshot.Stats.FirstAtNs, StepMs: 5000, Packets: []uint32{250, 250, 0, 0, 0, 250, 250, 250, 250, 250, 250, 250}}
			l.Bye(61000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 11000, 26000},
		{"short", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 8000)
			l.Bye(8000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, ReasonShort, 0, 0},
		{"not answered", func(l *lab.Lab) {
			l.Say(0, Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
			l.Say(100, Callee, "486 INVITE", "")
		}, ReasonNotAnswered, 0, 0},
		{"seen from the middle", func(l *lab.Lab) { there(l, 1000, 31000); l.Rec.Partial = true; l.Bye(31000) }, ReasonPartial, 0, 0},
		{"over a limit", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			l.Rec.Overflow = map[string]uint64{"flows": 2}
		}, ReasonOverflow, 0, 0},
		{"coverage cut", func(l *lab.Lab) { l.Answered("0"); there(l, 1000, 31000); l.Detail.CoverageCut = true }, ReasonOverflow, 0, 0},
		{"no media", func(l *lab.Lab) { l.Answered("0"); l.Bye(31000) }, ReasonNoMediaPoint, 0, 0},
		{"video", func(l *lab.Lab) { l.Answered("video 96", "rtpmap:96 H264/90000"); there(l, 1000, 31000); l.Bye(31000) }, ReasonNotVoice, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := lab.New(t)
			c.build(l)
			x := measure(l.Rec, l.Detail, lab.Defaults()).OneWay(tenSeconds)
			if len(x) != 1 {
				t.Fatalf("%d intervals", len(x))
			}
			if c.to > 0 {
				found(t, x[0], c.from, c.to)
				if x[0].Direction != writeq.FromCallee || x[0].Node != "edge" || len(x[0].Streams) == 0 {
					t.Errorf("interval %+v", x[0])
				}
				return
			}
			check(t, x[0], c.reason)
		})
	}
}

// How the node is known to see both directions decides the confidence.
//
// Requirements: 006/FR-011, 006/FR-025
func TestConfidence(t *testing.T) {
	for basis, want := range map[callv1.CoverageBasis]float64{byRTP: 0.9, bySIP: 0.7} {
		l := lab.New(t)
		l.Answered("0")
		there(l, 1000, 31000)
		l.Bye(31000)
		l.Cover("edge", lab.A, lab.B, basis)
		if x := measure(l.Rec, l.Detail, lab.Defaults()).OneWay(tenSeconds)[0]; x.Confidence() != want {
			t.Errorf("%s: %v", basis, x.Confidence())
		}
	}
}

// No media is found only between addresses whose media the node counted
// before: signaling alone is not enough, because the media can go elsewhere.
//
// Requirements: 006/FR-025
func TestNoMediaInterval(t *testing.T) {
	for _, c := range []struct {
		name     string
		build    func(l *lab.Lab)
		reason   string
		from, to int64
	}{
		{"covered by media", func(l *lab.Lab) { l.Answered("0"); l.Bye(31000); l.Cover("edge", lab.A, lab.B, byRTP) }, "", 1000, 31000},
		{"covered by signaling", func(l *lab.Lab) { l.Answered("0"); l.Bye(31000); l.Cover("edge", lab.A, lab.B, bySIP) }, ReasonNotCovered, 0, 0},
		{"not covered", func(l *lab.Lab) { l.Answered("0"); l.Bye(31000) }, ReasonNotCovered, 0, 0},
		{"media at another node", func(l *lab.Lab) {
			l.Answered("0")
			l.Both("other", 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", -1, 0},
		{"one direction", func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", -1, 0},
		{"the media stopped", func(l *lab.Lab) {
			l.Answered("0")
			l.Both("edge", 1000, 10000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 10000, 31000},
		{"a re-INVITE with the same addresses", func(l *lab.Lab) {
			l.Answered("0")
			l.ReInvite(8000, lab.Media(lab.A, 10000, "0"), lab.Media(lab.B, 20000, "0"))
			l.Bye(15000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, "", 1000, 15000},
		{"on hold", func(l *lab.Lab) {
			l.Answered("0")
			l.Both("edge", 1000, 5000)
			l.ReInvite(5000, lab.Media(lab.A, 10000, "0", "inactive"), lab.Media(lab.B, 20000, "0", "inactive"))
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, ReasonOnHold, 0, 0},
		{"on hold with an empty address", func(l *lab.Lab) {
			l.Answered("0")
			l.Both("edge", 1000, 5000)
			l.ReInvite(5000, lab.Media("0.0.0.0", 10000, "0"), lab.Media(lab.B, 20000, "0"))
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		}, ReasonOnHold, 0, 0},
		{"the node dropped data", func(l *lab.Lab) {
			l.Answered("0")
			l.Bye(15000)
			l.Cover("edge", lab.A, lab.B, byRTP)
			l.Drop("edge", 5000, 9000)
		}, ReasonNodeDropped, 0, 0},
		{"fax", func(l *lab.Lab) { l.Answered("t38"); l.Bye(31000); l.Cover("edge", lab.A, lab.B, byRTP) }, ReasonNotVoice, 0, 0},
		{"no description", func(l *lab.Lab) {
			l.Say(0, Caller, "INVITE", "")
			l.Say(1000, Callee, "200 INVITE", "")
			l.Bye(31000)
		}, ReasonNoSDP, 0, 0},
		{"short", func(l *lab.Lab) { l.Answered("0"); l.Bye(5000); l.Cover("edge", lab.A, lab.B, byRTP) }, ReasonShort, 0, 0},
		{"one leg of a server is covered", func(l *lab.Lab) {
			l.Path = [2]string{lab.A, lab.S}
			l.Say(0, Caller, "INVITE", lab.Media(lab.A, 10000, "0"))
			l.Path = [2]string{lab.S, lab.B}
			l.Say(10, Caller, "INVITE", lab.Media(lab.S, 30000, "0"))
			l.Say(1000, Callee, "200 INVITE", lab.Media(lab.B, 20000, "0"))
			l.Path = [2]string{lab.A, lab.S}
			l.Say(1010, Callee, "200 INVITE", lab.Media(lab.S, 30002, "0"))
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.S, byRTP)
		}, "", 1010, 31000},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := lab.New(t)
			c.build(l)
			x := measure(l.Rec, l.Detail, lab.Defaults()).NoMedia(tenSeconds)
			if c.to > 0 {
				found(t, x, c.from, c.to)
				return
			}
			check(t, x, c.reason)
		})
	}
}

// The class of the media is that of the default values, whatever the
// settings are, and is absent when it could not be observed.
//
// Requirements: 006/FR-028
func TestMediaClass(t *testing.T) {
	for want, build := range map[string]func(l *lab.Lab){
		writeq.MediaBoth: func(l *lab.Lab) { l.Answered("0"); l.Both("edge", 1000, 31000); l.Bye(31000) },
		writeq.MediaOneWay: func(l *lab.Lab) {
			l.Answered("0")
			there(l, 1000, 31000)
			l.Bye(31000)
			l.Cover("edge", lab.A, lab.B, byRTP)
		},
		writeq.MediaNone: func(l *lab.Lab) { l.Answered("0"); l.Bye(31000); l.Cover("edge", lab.A, lab.B, byRTP) },
		"":               func(l *lab.Lab) { l.Answered("0"); there(l, 1000, 31000); l.Bye(31000) },
	} {
		l := lab.New(t)
		build(l)
		if r := run(l); r.MediaClass != want {
			t.Errorf("%q, want %q", r.MediaClass, want)
		}
	}
}
