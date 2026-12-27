// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import "github.com/peker-cloud/aztarn/internal/analysis"

// oneWay is media.one-way: media in only one direction after the answer.
func oneWay(c *analysis.Call, e *analysis.Evaluation) {
	for _, x := range c.OneWay(minimum(e)) {
		switch {
		case x.Found:
			absent(c, e, &x)
		case x.Evaluated:
			e.NotMet()
		default:
			e.Skip(x.Reasons...)
		}
	}
}
