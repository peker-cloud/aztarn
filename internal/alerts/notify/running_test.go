// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
)

// The signal goes each minute, only to who asked for it, and its failures
// make the destination silent as any other.
//
// Requirements: 009/FR-022
func TestRunningSignal(t *testing.T) {
	s, plain := &target{}, &target{}
	inTime(t, map[string]Sender{"signal": s, "noc": plain}, func(r *rig) {
		r.after(10*time.Minute + time.Second)
		want(t, "signals", s.heard(), strings.Join([]string{"running", "running", "running", "running", "running", "running", "running", "running", "running", "running", "running"}, ", "))
		want(t, "the other one", plain.heard(), "")
		s.set(func() { s.err = errors.New("no") })
		r.after(2 * time.Minute)
		if st := r.state("signal"); st.State != StateSilent {
			t.Errorf("%+v", st)
		}
		r.change("a", alerts.EventStarted, "signal")
		s.set(func() { s.err = nil })
		r.after(5 * time.Minute)
		if got := s.heard(); !strings.HasPrefix(got, "a 1 started, running") || r.state("signal").State != StateAnswers {
			t.Errorf("%q %+v", got, r.state("signal"))
		}
	})
}

type periodic struct {
	*target
	n   int
	err error
}

func (p *periodic) Period(context.Context) error { p.n++; return p.err }

// Requirements: 009/FR-008
func TestPeriod(t *testing.T) {
	p := &periodic{target: &target{}}
	inTime(t, map[string]Sender{"noc": p}, func(r *rig) {
		r.after(5*time.Minute + time.Second)
		if p.n != 6 {
			t.Errorf("%d times", p.n)
		}
		p.err, p.n = errors.New("no"), 0
		r.after(time.Minute + 3*time.Second)
		if st := r.state("noc"); st.State != StateSilent || p.n != 3 {
			t.Errorf("%+v after %d", st, p.n)
		}
		p.err = nil
		r.after(time.Minute)
		if st := r.state("noc"); st.State != StateAnswers {
			t.Errorf("%+v", st)
		}
	})
}
