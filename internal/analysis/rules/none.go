// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import "github.com/peker-cloud/aztarn/internal/analysis"

// none is media.none: no media in any direction after the answer.
func none(c *analysis.Call, e *analysis.Evaluation) {
	switch x := c.NoMedia(minimum(e)); {
	case x.Found:
		absent(c, e, &x)
	case x.Evaluated:
		e.NotMet()
	default:
		e.Skip(x.Reasons...)
	}
}
