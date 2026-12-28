// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// jitter is media.jitter: the mean of the jitter over the threshold.
func jitter(c *analysis.Call, e *analysis.Evaluation) {
	quality(c, e, definitions.UnitMilliseconds,
		func(p *analysis.Phase) *float64 { return p.JitterMeanMS }, func(r *analysis.Report) *float64 { return r.JitterMeanMS })
}
