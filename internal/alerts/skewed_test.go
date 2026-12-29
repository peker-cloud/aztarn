// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

// skewed is the clock of a server that somebody moved.
type skewed struct {
	l  *lab
	by *time.Duration
}

func (s *skewed) Now() time.Time                                  { return s.l.clk.Now().Add(*s.by) }
func (s *skewed) NewTimer(d time.Duration) clock.Timer            { return s.l.clk.NewTimer(d) }
func (s *skewed) NewTicker(d time.Duration) clock.Ticker          { return s.l.clk.NewTicker(d) }
func (s *skewed) AfterFunc(d time.Duration, f func()) clock.Timer { return s.l.clk.AfterFunc(d, f) }
