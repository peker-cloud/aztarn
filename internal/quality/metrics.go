// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Close reasons after which the result of a call that was not answered is
// not known: the collector stopped, or needed the memory.
var unfinished = []string{"collector_shutdown", "evicted"}

// Statuses by what they say of a call that was not answered (R-13). The
// documentation has the same table.
var (
	// UserStatuses: the person called did not want or could not answer.
	UserStatuses = []int{480, 486, 600, 603}
	// IneffectiveStatuses: something on the way did not work (RFC 6076 4.8).
	IneffectiveStatuses = []int{408, 500, 503, 504}
	// RungStatuses count as effective after 180 or 183: it rang and nobody
	// answered.
	RungStatuses = []int{0, 408, 487}
)

// Of returns what a call adds. It only uses what is in the row of the call,
// so that the same comes out when it is computed again from the storage.
func Of(r *writeq.CallRecord) *Values {
	v := &Values{}
	v.Counts[Calls] = 1
	v.attempt(r)
	v.media(r)
	some := false
	for i := range r.Findings {
		f := &r.Findings[i]
		x := Found{Rule: f.Rule, Severity: f.Severity, Suppressed: f.SuppressedBy != ""}
		some = some || !x.Suppressed
		// A rule can have several findings in a call, which count once.
		if !slices.ContainsFunc(v.Findings, func(o Found) bool {
			return o.Rule == x.Rule && o.Severity == x.Severity && o.Suppressed == x.Suppressed
		}) {
			x.N = 1
			v.found(x)
		}
	}
	v.Counts[FindingCalls] = int64(flag(some))
	return v
}

// attempt counts the result of a call whose start was observed.
func (v *Values) attempt(r *writeq.CallRecord) {
	answered := r.AnswerAt != nil
	status := 0
	if r.FinalStatus != nil && *r.FinalStatus >= 300 {
		status = *r.FinalStatus
	}
	if r.Partial || !answered && status == 0 && slices.Contains(unfinished, r.CloseReason) {
		return
	}
	n := &v.Counts
	n[Attempts] = 1
	rang := r.SetupMS != nil
	if answered {
		n[Answered], n[Effective], n[UserDecided] = 1, 1, 1
		if r.DurationMS != nil {
			n[DurationMS] = *r.DurationMS
		}
		if rang {
			v.Setup.Count(SetupScale.Position(float64(*r.SetupMS)), 1)
		}
		return
	}
	v.code(Code{status, 1})
	switch {
	case slices.Contains(UserStatuses, status):
		n[Effective], n[UserDecided] = 1, 1
	case rang && slices.Contains(RungStatuses, status):
		n[Effective] = 1
	}
	n[Redirected] = int64(flag(status/100 == 3))
	n[Ineffective] = int64(flag(slices.Contains(IneffectiveStatuses, status)))
	if rang {
		v.Failed.Count(SetupScale.Position(float64(*r.SetupMS)), 1)
	}
}

// Jitter is that of the direction of a call that is further from none;
// negative when it is not known.
func Jitter(r *writeq.CallRecord) time.Duration {
	out := -time.Second
	for _, d := range [...]*writeq.RTPTotals{r.RTPFwd, r.RTPRev} {
		if d != nil && d.JitterUS != nil {
			out = max(out, time.Duration(*d.JitterUS)*time.Microsecond)
		}
	}
	return out
}

func (v *Values) media(r *writeq.CallRecord) {
	n := &v.Counts
	if r.MediaClass != nil && r.AnswerAt != nil {
		n[MediaKnown] = 1
		n[MediaOneWay] = int64(flag(*r.MediaClass == writeq.MediaOneWay))
		n[MediaNone] = int64(flag(*r.MediaClass == writeq.MediaNone))
	}
	// Of each call, the direction that is further from none.
	loss := -1.0
	for _, d := range [...]*writeq.RTPTotals{r.RTPFwd, r.RTPRev} {
		if d == nil {
			continue
		}
		if expected := d.Packets + d.Lost; expected > 0 {
			n[PacketsExpected] += int64(expected)
			n[PacketsLost] += int64(d.Lost)
			loss = max(loss, 100*float64(d.Lost)/float64(expected))
		}
	}
	if loss >= 0 {
		v.Loss.Count(LossScale.Position(loss), 1)
	}
	if j := Jitter(r); j >= 0 {
		v.Jitter.Count(JitterScale.Position(float64(j/time.Microsecond)/1000), 1)
	}
	if r.MOSx100 != nil {
		v.MOS.Count(MOSScale.Position(float64(*r.MOSx100)/100), 1)
	}
}

// Metric computes a value of definitions.ViewMetrics. of is what it is a
// share of, or how many calls it was measured in; the value is unknown when
// it is 0.
func (v *Values) Metric(name string) (value float64, of int64) {
	n := &v.Counts
	share := func(part, of int64) (float64, int64) {
		if of <= 0 {
			return 0, 0
		}
		return 100 * float64(part) / float64(of), of
	}
	percentile := func(d Distribution, s *Scale, p int64) (float64, int64) {
		at, ok := d.Percentile(p)
		if !ok {
			return 0, 0
		}
		return s.Middle(at), d.Total()
	}
	switch name {
	case "attempts":
		return float64(n[Attempts]), max(n[Attempts], 0)
	case "ner":
		return share(n[Effective], n[Attempts])
	case "asr":
		return share(n[Answered], n[Attempts])
	case "ser":
		return share(n[Answered], n[Attempts]-n[Redirected])
	case "seer":
		return share(n[UserDecided], n[Attempts]-n[Redirected])
	case "ineffective":
		return share(n[Ineffective], n[Attempts])
	case "acd":
		if n[Answered] <= 0 {
			return 0, 0
		}
		return float64(n[DurationMS]) / 1000 / float64(n[Answered]), n[Answered]
	case "srd_p95":
		x, of := percentile(v.Setup, SetupScale, 95)
		return x / 1000, of
	case "one_way":
		return share(n[MediaOneWay], n[MediaKnown])
	case "no_media":
		return share(n[MediaNone], n[MediaKnown])
	case "loss":
		x, _ := share(n[PacketsLost], n[PacketsExpected])
		return x, max(v.Loss.Total(), 0)
	case "jitter_p95":
		return percentile(v.Jitter, JitterScale, 95)
	case "mos_p50":
		return percentile(v.MOS, MOSScale, 50)
	}
	return 0, 0
}

// MetricNames are the metrics of the views, in their order.
func MetricNames() []string {
	out := make([]string, len(definitions.ViewMetrics))
	for i, m := range definitions.ViewMetrics {
		out[i] = m.Name
	}
	return out
}
