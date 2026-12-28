// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"fmt"
	"math"

	"github.com/peker-cloud/aztarn/internal/analysis/lab"
)

// run measures a call with the definitions of a new installation.
func run(l *lab.Lab) *Result { return Analyze(l.Rec, l.Detail, lab.Defaults(), Options{}) }

func near(a *float64, b, by float64) bool { return a != nil && math.Abs(*a-b) <= by }

func show[T any](p *T) string {
	if p == nil {
		return "absent"
	}
	return fmt.Sprint(*p)
}
