// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
)

// advance applies one new message to the call's state and dialogs
// (data-model.md "Active call" state transitions, research R-08). It
// returns false when a dialog could not be created (dialogs_cap).
func (c *Call) advance(s *ingest.SIP, correctedNS int64, maxDialogs int) bool {
	from, to := string(s.FromTag), string(s.ToTag)
	ok := true
	switch {
	case s.IsRequest && s.Method == "INVITE" && to == "":
		// An initial INVITE; a new one with a higher CSeq after a
		// failure (a 401 or 407 challenge, a 3xx) starts the call again.
		if s.CSeq > c.initialCSeq {
			if c.initialCSeq != 0 && c.State == Failed {
				c.State = Trying
			}
			c.initialCSeq = s.CSeq
		}
	case s.IsRequest && s.Method == "BYE":
		if d, found := c.dialog(from, to, maxDialogs); found {
			d.State = Terminating
		} else {
			ok = false
		}
		if c.State == Confirmed || c.State == Early || (c.Partial && c.State == Trying) {
			c.State = Terminating
		}
	case !s.IsRequest && s.CSeqMethod == "INVITE" && to != "":
		d, found := c.dialog(from, to, maxDialogs)
		if !found {
			ok = false
		}
		initial := s.CSeq == c.initialCSeq || c.initialCSeq == 0
		switch {
		case s.Status > 100 && s.Status < 200:
			if c.State == Trying {
				c.State = Early
			}
		case s.Status >= 200 && s.Status < 300:
			if d != nil {
				d.State = Confirmed
				if d.EstablishedNS == 0 {
					d.EstablishedNS = correctedNS
				}
				if s.SessionExpires > 0 {
					d.SessionExpires = s.SessionExpires
				}
			}
			if initial && (c.State == Trying || c.State == Early || c.State == Failed) {
				c.State = Confirmed
				if c.AnsweredNS == 0 {
					c.AnsweredNS = correctedNS
					c.answered()
				}
			}
		case s.Status >= 300:
			if d != nil && d.State == Early {
				d.State = Failed
			}
			if initial && (c.State == Trying || c.State == Early) {
				c.State = Failed
			}
		}
	case !s.IsRequest && s.CSeqMethod == "INVITE" && s.Status >= 300:
		// A failure without a To tag still ends the attempt.
		if (s.CSeq == c.initialCSeq || c.initialCSeq == 0) && (c.State == Trying || c.State == Early) {
			c.State = Failed
		}
	case s.IsRequest && to != "" && s.Method != "ACK":
		// Other in-dialog requests (re-INVITE, UPDATE, PRACK, INFO, …).
		if _, found := c.dialog(from, to, maxDialogs); !found {
			ok = false
		}
	}
	return ok
}
