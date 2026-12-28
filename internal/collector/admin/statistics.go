// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"context"
	"errors"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// CmdStatisticsRecompute computes a part of the statistics of a day again
// (spec 006 contracts/configuration.md). The client asks for one part after
// the other, so that it can be stopped at any moment.
const CmdStatisticsRecompute = "statistics_recompute"

// recomputeFor is how long one request goes on with more parts.
const recomputeFor = 2 * time.Second

// Why a day, or its next part, was not computed.
const (
	RecomputeBusy         = "busy" // for now: ask again
	RecomputeNotComplete  = "not_complete"
	RecomputeNoCalls      = "no_calls"
	RecomputeNoStatistics = "no_statistics"
)

var recomputeReasons = map[error]string{
	quality.ErrBusy: RecomputeBusy, quality.ErrNotComplete: RecomputeNotComplete, quality.ErrNoCalls: RecomputeNoCalls, quality.ErrNoStatistics: RecomputeNoStatistics,
}

// StatisticsReply answers CmdStatisticsRecompute.
type StatisticsReply struct {
	V      int    `json:"v"`
	Calls  int    `json:"calls"`
	Rows   int    `json:"rows"` // of difference
	Next   int    `json:"next"` // the part to ask for next; 0 when the day is complete
	Reason string `json:"reason,omitempty"`
}

func (s *Server) statisticsRecompute(p Peer, req Request) (any, error) {
	day, err := writeq.ParseDate(req.Day)
	if err != nil || req.Part < 0 {
		return nil, errcode.New(errcode.CollectorAdminBadRequest, "it needs a day as YYYY-MM-DD")
	}
	ctx, cancel := context.WithTimeout(context.Background(), LongTimeout)
	defer cancel()
	out := StatisticsReply{V: Version, Next: req.Part}
	began := s.d.Clock.Now()
	for check := req.Part == 0 && !req.DryRun; ; check = false {
		// The record comes before the first change, and only for a day that
		// can be computed.
		x, err := s.d.Recompute(ctx, day, out.Next, req.DryRun || check)
		if err != nil {
			for e, reason := range recomputeReasons {
				if errors.Is(err, e) {
					out.Reason = reason
					return out, nil
				}
			}
			return nil, err
		}
		if check {
			if err := s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: p.actor(), Action: ActionStatisticsRecompute, Target: day.String(), Result: ResultOK}); err != nil {
				return nil, err
			}
			continue
		}
		out.Calls += x.Calls
		out.Rows += x.Rows
		if out.Next = x.Next; out.Next == 0 || s.d.Clock.Now().Sub(began) >= recomputeFor {
			return out, nil
		}
	}
}

func dayOnly(s string) string {
	d, err := writeq.ParseDate(s)
	if err != nil {
		return ""
	}
	return d.String()
}
