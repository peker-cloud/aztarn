// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"fmt"
	"time"
)

// Close reasons (data-model.md "Active call", research R-08).
const (
	CloseBye             = "bye"
	CloseCancel          = "cancel"
	CloseFailureResponse = "failure_response"
	CloseNoMedia         = "no_media"
	CloseSessionTimer    = "session_timer"
	CloseMaxDuration     = "max_duration"
	CloseUnanswered      = "unanswered"
	CloseEvicted         = "evicted"
	CloseShutdown        = "collector_shutdown"
)

// CloseReasons lists every close reason.
var CloseReasons = []string{CloseBye, CloseCancel, CloseFailureResponse, CloseNoMedia, CloseSessionTimer, CloseMaxDuration, CloseUnanswered, CloseEvicted, CloseShutdown}

// ParseCloseReason accepts only the values of data-model.md.
func ParseCloseReason(s string) (string, error) {
	for _, r := range CloseReasons {
		if r == s {
			return r, nil
		}
	}
	return "", fmt.Errorf("%q is not a close reason", s)
}

// Timeouts are the close rules of contracts/configuration.md timeouts.*.
// A zero value takes its default.
type Timeouts struct {
	CloseGrace        time.Duration // after BYE or a final failure response
	NoMedia           time.Duration // no RTP or RTCP after answer
	SessionTimerExtra time.Duration // after Session-Expires without a refresh
	MaxDuration       time.Duration // any call
	Unanswered        time.Duration // after the last message of an unanswered INVITE
}

// Default close rules (R-08), the same as the agent's.
var DefaultTimeouts = Timeouts{
	CloseGrace: 32 * time.Second, NoMedia: 5 * time.Minute, SessionTimerExtra: 32 * time.Second,
	MaxDuration: 24 * time.Hour, Unanswered: 3 * time.Minute,
}

func (t Timeouts) withDefaults() Timeouts {
	d := DefaultTimeouts
	for _, p := range []struct{ v, def *time.Duration }{
		{&t.CloseGrace, &d.CloseGrace},
		{&t.NoMedia, &d.NoMedia},
		{&t.SessionTimerExtra, &d.SessionTimerExtra},
		{&t.MaxDuration, &d.MaxDuration},
		{&t.Unanswered, &d.Unanswered},
	} {
		if *p.v <= 0 {
			*p.v = *p.def
		}
	}
	return t
}

// deadline returns when the call closes by itself and why: the earliest of
// the rules that apply to its state. Times are on the collector's clock
// when the shard applied the messages, so a replay at another speed or a
// node with a skewed clock closes calls after the same real waits.
func (c *Call) deadline(t Timeouts) (int64, string) {
	at, why := c.createdAt+int64(t.MaxDuration), CloseMaxDuration
	pick := func(d int64, r string) {
		if d < at {
			at, why = d, r
		}
	}
	switch c.State {
	case Trying, Early:
		pick(c.activityAt+int64(t.Unanswered), CloseUnanswered)
	case Terminating:
		pick(c.activityAt+int64(t.CloseGrace), CloseBye)
	case Failed:
		r := CloseFailureResponse
		if c.cancelled {
			r = CloseCancel
		}
		pick(c.activityAt+int64(t.CloseGrace), r)
	case Confirmed:
		answered := c.answeredAt
		if answered == 0 {
			answered = c.createdAt // a partial call found confirmed
		}
		pick(max(answered, c.mediaAt)+int64(t.NoMedia), CloseNoMedia)
		if c.sessionExpires > 0 {
			pick(c.sessionAt+int64(c.sessionExpires)*int64(time.Second)+int64(t.SessionTimerExtra), CloseSessionTimer)
		}
	}
	return at, why
}
