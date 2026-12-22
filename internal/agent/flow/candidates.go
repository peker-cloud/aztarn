// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package flow

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/rtp"
)

// Candidate is RTP in the configured ranges that matches no announced
// endpoint yet (data-model.md, Flow candidate).
type Candidate struct {
	Key     Key
	FirstAt int64
	Stats   rtp.Stats
}

// Candidate returns the candidate of k, creating it when there is room.
// ok is false when the candidate table is full; the packet is counted as
// a drop.
func (t *Table) Candidate(k Key, now int64) (*Candidate, bool) {
	if c, ok := t.candidates[k]; ok {
		return c, true
	}
	if len(t.candidates) >= t.MaxCandidates {
		t.Counters.CandidatesOverflow++
		return nil, false
	}
	var c *Candidate
	if n := len(t.candFree); n > 0 {
		c, t.candFree = t.candFree[n-1], t.candFree[:n-1]
	} else {
		c = new(Candidate)
	}
	*c = Candidate{Key: k, FirstAt: now}
	c.Stats.SilenceThreshold = t.SilenceThresh
	t.candidates[k] = c
	return c, true
}

func (t *Table) dropCandidate(k Key, c *Candidate) {
	delete(t.candidates, k)
	t.candFree = append(t.candFree, c)
}

// ExpireCandidates removes candidates older than CandidateTTL.
func (t *Table) ExpireCandidates(now int64) {
	for k, c := range t.candidates {
		if time.Duration(now-c.FirstAt) >= t.CandidateTTL {
			t.dropCandidate(k, c)
			t.Counters.CandidatesExpired++
		}
	}
}
