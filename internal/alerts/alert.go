// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

// KindSystem is an alert about a part of Aztarn, or about the alerts
// themselves. The other kinds are the divisions of a rule.
const KindSystem = "system"

// Object is what an alert is about.
type Object struct {
	Kind   string `json:"kind"` // `all`, `trunk`, `node`, `tenant`, `destination` or `system`
	Name   string `json:"name,omitempty"`
	Tenant string `json:"tenant,omitempty"` // of the trunk or node
}

// States of an alert, and of a rule for an object without one.
const (
	StateFiring   = "firing"
	StateSilenced = "silenced" // it fires and nobody is told
	StateEnded    = "ended"

	StateWithin          = "within"
	StatePending         = "pending"
	StateFewCalls        = "few_calls"
	StateCollecting      = "collecting"
	StateOutsideSchedule = "outside_schedule"
	StateNotEvaluated    = "not_evaluated"
	StateNotApplicable   = "not_applicable"
	StateDisabled        = "disabled"
)

// Reasons why a rule is not evaluated.
const (
	ReasonMemory        = "memory"
	ReasonWeeks         = "weeks"
	ReasonStorage       = "storage"
	ReasonMissingObject = "missing_object"
)

// Reasons of an end.
const (
	EndRecovered       = "recovered"
	EndWithoutData     = "without_data"
	EndOutsideSchedule = "outside_schedule"
	EndRuleChanged     = "rule_changed"
	EndObjectRemoved   = "object_removed"
	EndExpired         = "expired"
	EndRestored        = "restored"
)

// EndReasons lists them all.
var EndReasons = []string{EndRecovered, EndWithoutData, EndOutsideSchedule, EndRuleChanged, EndObjectRemoved, EndExpired, EndRestored}

// Severities of an alert, in rising order.
var Severities = []string{"info", "notice", "warning", "critical"}

// Rank is the position of a severity, from 1; 0 for none.
func Rank(severity string) int { return slices.Index(Severities, severity) + 1 }

// Highest is the highest severity of those that fire and are not silenced;
// empty without any.
func Highest(list []Alert) (severity string) {
	for i := range list {
		if a := &list[i]; a.State == StateFiring && Rank(a.Severity) > Rank(severity) {
			severity = a.Severity
		}
	}
	return severity
}

// Value is what was measured at a moment.
type Value struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty"`
	// Calls is in how many it was measured, and Matching how many the link
	// shows.
	Calls    int64     `json:"calls"`
	Matching int64     `json:"matching"`
	At       time.Time `json:"at"`
	// Measured is the value itself, when Value says how much it changed, and
	// Usual what it was compared with.
	Measured *float64 `json:"measured,omitempty"`
	Usual    *float64 `json:"usual,omitempty"`
}

// Kinds of Link.
const (
	LinkSearch = "search"
	LinkLive   = "live"
	LinkNode   = "node"
	LinkState  = "state"
)

// Link leads to what is behind an alert.
type Link struct {
	Kind  string    `json:"kind"`
	Query string    `json:"query,omitempty"`
	Node  string    `json:"node,omitempty"`
	From  time.Time `json:"from,omitzero"` // range of the search, by the start of the calls
	To    time.Time `json:"to,omitzero"`
}

// Sent is what a destination knows of an alert.
type Sent struct {
	Change   int       `json:"change"`             // the last one that it got, or refused
	Severity string    `json:"severity,omitempty"` // that it knows; empty when it never got it
	At       time.Time `json:"at"`
	Result   string    `json:"result"` // Delivered, Refused or Failed
	Attempts int       `json:"attempts,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// Results of a delivery.
const (
	Delivered = "delivered"
	Refused   = "refused" // the destination does not want it: it is not repeated
	Failed    = "failed"
)

// Events of a change.
const (
	EventStarted         = "started"
	EventSeverityChanged = "severity_changed"
	EventReminder        = "reminder"
	EventEnded           = "ended"
)

// Delivery is a line of the history of an alert.
type Delivery struct {
	Alert       string    `json:"-"` // ID
	Severity    string    `json:"-"` // that was sent
	Destination string    `json:"destination"`
	Change      int       `json:"change"`
	Event       string    `json:"event,omitempty"`
	At          time.Time `json:"at"`
	Result      string    `json:"result"`
	Attempts    int       `json:"attempts,omitempty"`
	Error       string    `json:"error,omitempty"`
}

// MaxDeliveries is how many an alert keeps; the rest is a number.
const MaxDeliveries = 50

// Alert is one rule firing about one object (data-model.md Alert).
type Alert struct {
	ID       string `json:"id"`
	Rule     string `json:"rule"`
	RuleName string `json:"rule_name"`
	Type     string `json:"type"`
	Metric   string `json:"metric,omitempty"`
	Note     string `json:"note,omitempty"`
	Object   Object `json:"object"`

	Threshold *float64          `json:"threshold,omitempty"`
	Unit      string            `json:"unit,omitempty"`
	Direction string            `json:"direction,omitempty"` // `above` or `below`
	Window    int               `json:"window,omitempty"`    // seconds
	Basis     definitions.Basis `json:"basis"`

	State          string    `json:"state"`
	Severity       string    `json:"severity"`
	StartedAt      time.Time `json:"started_at"`
	ConditionSince time.Time `json:"condition_since"`
	First          *Value    `json:"first,omitempty"`
	Highest        *Value    `json:"highest,omitempty"` // the furthest from the threshold
	Last           *Value    `json:"last,omitempty"`
	CallsFrom      time.Time `json:"calls_from,omitzero"`
	Link           Link      `json:"link"`                   // to what is behind Last
	HighestLink    *Link     `json:"highest_link,omitempty"` // and behind Highest

	// Measures is that of the rule: with another one the alert ends.
	Measures   string    `json:"measures,omitempty"`
	RemindedAt time.Time `json:"reminded_at,omitzero"`

	Change int             `json:"change"` // from 1
	Sent   map[string]Sent `json:"sent,omitempty"`
	// Silence is the one that covers it. HighestSeverity is the highest that
	// it had.
	Silence         string     `json:"silence,omitempty"`
	HighestSeverity string     `json:"highest_severity,omitempty"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	EndReason       string     `json:"end_reason,omitempty"`

	Silences       []string   `json:"silences,omitempty"` // those that covered it, up to MaxSilencesOfAlert
	Deliveries     []Delivery `json:"deliveries,omitempty"`
	MoreDeliveries int        `json:"more_deliveries,omitempty"`
	// Destinations are those of the rule when it ended.
	Destinations []string `json:"destinations,omitempty"`

	// NotEvaluated: the alert goes on, and its value is of before.
	NotEvaluated bool `json:"-"`
}

// MaxSilencesOfAlert bounds Alert.Silences.
const MaxSilencesOfAlert = 20

// Ended tells whether it is over.
func (a *Alert) Ended() bool { return a.State == StateEnded }

// Clone returns a copy that shares nothing that changes.
func (a *Alert) Clone() Alert {
	out := *a
	out.Sent = maps.Clone(a.Sent)
	out.Deliveries, out.Silences, out.Destinations = slices.Clone(a.Deliveries), slices.Clone(a.Silences), slices.Clone(a.Destinations)
	return out
}

// ObjectMore is the name of the alert, of kind KindSystem, that says how many
// alerts a rule has beyond the limit.
const ObjectMore = "more"

// More tells whether it is that alert.
func (a *Alert) More() bool { return a.Object.Kind == KindSystem && a.Object.Name == ObjectMore }

func newID() string {
	var u [16]byte
	_, _ = rand.Read(u[:]) // it never fails
	u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
	s := hex.EncodeToString(u[:])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

// delivered writes a result in the alert.
func (a *Alert) delivered(d Delivery) {
	if d.Event != EventReminder {
		if a.Sent == nil {
			a.Sent = map[string]Sent{}
		}
		s := a.Sent[d.Destination]
		if d.Result != Failed {
			s.Change = max(s.Change, d.Change)
		}
		if d.Result == Delivered {
			s.Severity = d.Severity
		}
		s.At, s.Result, s.Attempts, s.Error = d.At, d.Result, d.Attempts, d.Error
		a.Sent[d.Destination] = s
	}
	if len(a.Deliveries) < MaxDeliveries {
		a.Deliveries = append(a.Deliveries, d)
	} else {
		a.MoreDeliveries++
	}
}
