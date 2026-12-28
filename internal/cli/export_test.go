// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"testing"
	"time"
)

// Answer puts an operator who writes a line in place of the terminal.
func Answer(t *testing.T, line string) { answer(t, "", line) }

// SetRecomputeAgain sets the wait while the collector is busy.
func SetRecomputeAgain(d time.Duration) { recomputeAgain = d }
