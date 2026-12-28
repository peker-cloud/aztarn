// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import "time"

// Looks is the number of calls that wait for a look.
func (s *Shard) Looks() int { return s.looks.len() }

// LookNow does what the look at a call does.
func (s *Shard) LookNow(c *Call, now time.Time) {
	shortest, longest, _ := s.d.Looks.Wait(c)
	if s.toLook(c, now.UnixNano(), shortest, longest) {
		s.lookAt(c, now)
	}
}
