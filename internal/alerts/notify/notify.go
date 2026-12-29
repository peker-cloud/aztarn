// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/peker-cloud/aztarn/internal/alerts"
)

// Limits of a delivery (R-09).
const (
	MaxQueue  = 1000
	MaxBatch  = 100 // alerts in one message
	Timeout   = 10 * time.Second
	MaxAnswer = 64 << 10
	// Attempts is after how many failures a destination is silent.
	Attempts = 3

	firstWait = time.Second
	leastWait = 5 * time.Second // between attempts to a silent destination
	mostWait  = 5 * time.Minute
	// Every is how often a destination hears what is periodic.
	Every = time.Minute

	maxErrorText = 300
)

// Kinds of message.
const (
	KindAlerts  = "alerts"
	KindTest    = "test"
	KindRunning = "running"
)

// Message is what goes to a destination at once.
type Message struct {
	ID      string // the same in each attempt
	Kind    string
	At      time.Time
	Notices []alerts.Notice
}

// Sender is a kind of destination. Its methods can be called at once from
// several goroutines, and return when the context ends.
type Sender interface {
	// Send delivers a message. It returns nil when the destination took it, a
	// Refusal when it does not want it, Each when it differs by notice, or
	// another error to try again.
	Send(ctx context.Context, m *Message) error
	Close()
}

// Periodic is a Sender that also says something each Every.
type Periodic interface {
	Period(ctx context.Context) error
}

// Reminded is a Sender that takes reminders.
type Reminded interface{ TakesReminders() }

// Refusal is an answer that says no: trying again changes nothing.
type Refusal struct {
	Text   string
	Status int // of HTTP; 0 without one
}

func (r Refusal) Error() string { return r.Text }

// Each has one error, or nil, for each notice of a message.
type Each []error

func (e Each) Error() string {
	for _, err := range e {
		if err != nil {
			return err.Error()
		}
	}
	return "no error"
}

// outcome classifies an error of Send.
func outcome(err error) string {
	var no Refusal
	switch {
	case err == nil:
		return alerts.Delivered
	case errors.As(err, &no):
		return alerts.Refused
	}
	return alerts.Failed
}

// idOf names a message by what it has, so that it is the same in each attempt,
// also after a restart.
func idOf(to, kind string, at time.Time, list []alerts.Notice) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n", to, kind)
	if len(list) == 0 {
		fmt.Fprintln(h, at.UnixNano())
	}
	for i := range list {
		n := &list[i]
		fmt.Fprintf(h, "%s %d %s", n.Alert.ID, n.Change, n.Event)
		if n.Event == alerts.EventReminder {
			fmt.Fprint(h, " ", n.Alert.RemindedAt.Unix())
		}
		fmt.Fprintln(h)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Printable makes a text of somebody else short and safe to show.
func Printable(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, " "))), " ")
	if len(s) > maxErrorText {
		s = strings.ToValidUTF8(s[:maxErrorText], "") + "…"
	}
	return s
}
