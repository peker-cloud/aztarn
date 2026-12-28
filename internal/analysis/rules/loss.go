// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// loss is media.loss: packets lost over the threshold, as a node counted
// them or as the receiver reported them.
func loss(c *analysis.Call, e *analysis.Evaluation) {
	quality(c, e, definitions.UnitPercent,
		func(p *analysis.Phase) *float64 { return p.LossPct }, func(r *analysis.Report) *float64 { return r.LossPct })
}
