// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"math"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Recalibration is a proposal of new values of similarity (007 FR-007).
type Recalibration struct {
	Current  SimilarityMeasured `json:"current"`
	Proposed SimilarityMeasured `json:"proposed"`
	Reviewed ReviewedLinks      `json:"reviewed"` // the links that were read
	Measured ReviewedLinks      `json:"measured"` // those of them that did not serve to propose, and give the figures
}

// SimilarityMeasured are values of similarity and what they would do.
type SimilarityMeasured struct {
	Threshold int            `json:"threshold"`
	Weights   map[string]int `json:"weights"`   // by the name of the signal
	Precision *float64       `json:"precision"` // percent of the links that they would make which were confirmed; null when they would make none
	Found     *float64       `json:"found"`     // percent of the confirmed links that they would make
}

// ReviewedLinks counts links that people reviewed.
type ReviewedLinks struct {
	Confirmed int `json:"confirmed"`
	Rejected  int `json:"rejected"`
}

// Recalibrate proposes new values of similarity. It changes nothing.
func (c *Caller) Recalibrate() (*Recalibration, error) {
	if c.s.o.Groups == nil || c.s.o.Groups.Storage == nil {
		return nil, errcode.New(errcode.APIStorageNotAvailable)
	}
	links, err := c.s.o.Groups.Reviewed(c.ctx, c.s.o.Clock.Now())
	var p correlation.Proposal
	if err == nil {
		var samples []correlation.Sample
		for i := range links {
			if s, ok := correlation.SampleOf(&links[i].Link); ok {
				samples = append(samples, s)
			}
		}
		var ok bool
		if p, ok = correlation.Recalibrate(samples, c.s.o.Definitions.Current().Correlation().Similarity); !ok {
			err = errcode.New(errcode.FewReviewedLinks, fmt.Sprintf("%d + %d", p.Reviewed.Confirmed, p.Reviewed.Rejected))
		}
	}
	rec := accesslog.Record{Action: accesslog.Search, Object: &accesslog.Object{State: "reviewed", Method: string(correlation.BySimilarity)}}
	if err == nil {
		rec.Calls = new(2 * len(links))
	}
	if err := c.recordOutcome(rec, err); err != nil {
		return nil, err
	}
	return &Recalibration{Current: similarityMeasured(&p.Current), Proposed: similarityMeasured(&p.Proposed), Reviewed: ReviewedLinks(p.Reviewed), Measured: ReviewedLinks(p.Measured)}, nil
}

func similarityMeasured(m *correlation.Measured) SimilarityMeasured {
	short := func(v *float64) *float64 {
		if v == nil {
			return nil
		}
		return new(math.Round(*v*10) / 10)
	}
	return SimilarityMeasured{Threshold: m.Threshold, Weights: definitions.WeightsByName(m.Weights), Precision: short(m.Precision), Found: short(m.Found)}
}
