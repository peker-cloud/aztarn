// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
)

// early is media.early-missing: a trunk that sends media before the answer
// announced it and sent none.
func early(c *analysis.Call, e *analysis.Evaluation) {
	if !c.EarlyMediaExpected() {
		e.Skip(analysis.ReasonDisabled)
		return
	}
	x := c.Early(func(node string) (bool, time.Duration, time.Duration) {
		s := e.Settings(node)
		return s.Enabled, analysis.Seconds(s.Params[0].Value), 0
	})
	switch {
	case x.Found:
		absent(c, e, &x)
	case x.Evaluated:
		e.NotMet()
	default:
		e.Skip(x.Reasons...)
	}
}
