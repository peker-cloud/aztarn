// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// EventType is data-model.md `Collector event.type`.
type EventType string

// Collector event types and their codes.
const (
	EventClockOffset    EventType = "clock_offset"     // AZ-1170
	EventClockStep      EventType = "clock_step"       // AZ-1171
	EventWriteQueueFull EventType = "write_queue_full" // AZ-1161
	EventCapReached     EventType = "cap_reached"      // AZ-1162
	EventNodeReplaced   EventType = "node_replaced"    // AZ-1180
	EventSinkFailing    EventType = "sink_failing"     // AZ-1160

	// Storage maintenance (spec 003).
	EventDaysNotPrepared    EventType = "storage_days_not_prepared"   // AZ-1211
	EventStorageStepFailed  EventType = "storage_step_failed"         // AZ-1212
	EventDropUnarchived     EventType = "storage_dropped_unarchived"  // AZ-1215
	EventStoragePaused      EventType = "storage_paused"              // AZ-1210
	EventEarlyDrop          EventType = "storage_early_drop"          // AZ-1214
	EventMaintenanceOverdue EventType = "storage_maintenance_overdue" // AZ-1216
	EventArchiveFailed      EventType = "storage_archive_failed"      // AZ-1213

	// Search and API (spec 004).
	EventCertificateUnusable EventType = "api_certificate_unusable" // AZ-1311
	EventCertificateExpiring EventType = "api_certificate_expiring" // AZ-1312
	EventAccessLogDeleted    EventType = "access_log_deleted"       // AZ-1340

	// Analysis (spec 006).
	EventDefinitionsDefaulted EventType = "definitions_defaulted" // AZ-1510
	EventQualityFolded        EventType = "quality_folded"        // AZ-1511
	EventRuleFailed           EventType = "rule_failed"           // AZ-1512
	EventRulesSkipped         EventType = "rules_skipped"         // AZ-1513

	// Events of correlation (spec 007).
	EventValueSetAside     EventType = "header_value_set_aside" // AZ-1613
	EventCorrelationMemory EventType = "correlation_memory"     // AZ-1614
	EventPlatformRefused   EventType = "platform_refused"       // AZ-1610
	EventPlatformSilent    EventType = "platform_silent"        // AZ-1611
	EventPlatformNoCallID  EventType = "platform_no_call_id"    // AZ-1612

	// Of 008.
	EventProviderState       EventType = "provider_state"        // AZ-1720
	EventRecordAltered       EventType = "record_altered"        // AZ-1721
	EventRecordsExpired      EventType = "records_expired"       // AZ-1722
	EventRecordsNotForwarded EventType = "records_not_forwarded" // AZ-1723
	EventAccountsUnreadable  EventType = "accounts_unreadable"   // AZ-1724

	// Alerts and metrics (spec 009).
	EventAlertDestination     EventType = "alert_destination"      // AZ-1820
	EventAlertsDropped        EventType = "alerts_dropped"         // AZ-1821
	EventAlertRuleMemory      EventType = "alert_rule_memory"      // AZ-1822
	EventAlertsLimit          EventType = "alerts_limit"           // AZ-1823
	EventAlertHistoryDeleted  EventType = "alert_history_deleted"  // AZ-1824
	EventAlertStateUnreadable EventType = "alert_state_unreadable" // AZ-1825
	EventMetricsFolded        EventType = "metrics_folded"         // AZ-1826
)

// EventTypes lists every type.
var EventTypes = []EventType{
	EventClockOffset, EventClockStep, EventWriteQueueFull, EventCapReached, EventNodeReplaced, EventSinkFailing,
	EventDaysNotPrepared, EventStorageStepFailed, EventDropUnarchived, EventMaintenanceOverdue, EventStoragePaused, EventEarlyDrop, EventArchiveFailed,
	EventCertificateUnusable, EventCertificateExpiring, EventAccessLogDeleted, EventDefinitionsDefaulted,
	EventQualityFolded, EventRuleFailed, EventRulesSkipped,
	EventValueSetAside, EventCorrelationMemory, EventPlatformRefused, EventPlatformSilent, EventPlatformNoCallID,
	EventProviderState, EventRecordAltered, EventRecordsExpired, EventRecordsNotForwarded, EventAccountsUnreadable,
	EventAlertDestination, EventAlertsDropped, EventAlertRuleMemory, EventAlertsLimit, EventAlertHistoryDeleted, EventAlertStateUnreadable, EventMetricsFolded,
}

// Code returns the error code of the type.
func (t EventType) Code() errcode.Code {
	switch t {
	case EventClockOffset:
		return errcode.CollectorClockOffset
	case EventClockStep:
		return errcode.CollectorClockStep
	case EventWriteQueueFull:
		return errcode.CollectorWriteQueueFull
	case EventCapReached:
		return errcode.CollectorLimitReached
	case EventNodeReplaced:
		return errcode.CollectorNodeReplaced
	case EventCertificateUnusable:
		return errcode.APICertificateUnusable
	case EventCertificateExpiring:
		return errcode.APICertificateExpiring
	case EventDaysNotPrepared:
		return errcode.StorageDaysNotPrepared
	case EventStorageStepFailed:
		return errcode.StorageStepFailed
	case EventDropUnarchived:
		return errcode.StorageDropUnarchived
	case EventStoragePaused:
		return errcode.StoragePaused
	case EventEarlyDrop:
		return errcode.StorageEarlyDrop
	case EventArchiveFailed:
		return errcode.StorageArchiveFailed
	case EventMaintenanceOverdue:
		return errcode.StorageMaintenanceOverdue
	case EventAccessLogDeleted:
		return errcode.AccessLogDeleted
	case EventDefinitionsDefaulted:
		return errcode.DefinitionsDefaulted
	case EventQualityFolded:
		return errcode.QualityFolded
	case EventRuleFailed:
		return errcode.RuleFailed
	case EventRulesSkipped:
		return errcode.RulesSkipped
	case EventValueSetAside:
		return errcode.HeaderValueSetAside
	case EventCorrelationMemory:
		return errcode.CorrelationMemory
	case EventPlatformRefused:
		return errcode.PlatformRefused
	case EventPlatformSilent:
		return errcode.PlatformSilent
	case EventPlatformNoCallID:
		return errcode.PlatformWithoutCalls
	case EventProviderState:
		return errcode.ProviderState
	case EventRecordAltered:
		return errcode.RecordAltered
	case EventRecordsExpired:
		return errcode.RecordsExpired
	case EventRecordsNotForwarded:
		return errcode.RecordsNotForwarded
	case EventAccountsUnreadable:
		return errcode.AccountsUnreadable
	case EventAlertDestination:
		return errcode.AlertDestinationState
	case EventAlertsDropped:
		return errcode.AlertsDropped
	case EventAlertRuleMemory:
		return errcode.AlertRuleMemory
	case EventAlertsLimit:
		return errcode.AlertsLimit
	case EventAlertHistoryDeleted:
		return errcode.AlertHistoryDeleted
	case EventAlertStateUnreadable:
		return errcode.AlertStateUnreadable
	case EventMetricsFolded:
		return errcode.MetricsFolded
	}
	return errcode.CollectorSinkFailing
}

// ParseEventType accepts only the values of data-model.md.
func ParseEventType(s string) (EventType, error) {
	for _, t := range EventTypes {
		if string(t) == s {
			return t, nil
		}
	}
	return "", fmt.Errorf("%q is not a collector event type", s)
}

// Event is something that the collector measured: the value is shown
// next to its threshold.
type Event struct {
	Type      EventType `json:"type"`
	Subject   string    `json:"subject"` // what it is about, such as a node or a day
	Value     float64   `json:"value"`
	Threshold float64   `json:"threshold"`
	Unit      string    `json:"unit,omitempty"` // `ms`, `bytes`, `items`, `days`, `hours` or `percent`
	// Reason is a short fixed name of why, when the type has several.
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
	// Detail is the cause for the log only: it can name hosts.
	Detail string `json:"-"`
}

// RingSize is the number of events kept (R-15).
const RingSize = 1000

// LogEvery is how often each event type may be logged.
const LogEvery = time.Minute

// Events is the read side for status, diag and 009.
type Events interface {
	Recent(n int) []Event
}

// EventLog keeps the last RingSize events, counts them and logs each type
// at most once per LogEvery.
type EventLog struct {
	mu      sync.Mutex
	ring    []Event
	next    int
	full    bool
	logged  map[EventType]time.Time
	skipped map[EventType]int
	log     *slog.Logger
	clk     clock.Clock
	reg     *metrics.Registry
}

var _ Events = (*EventLog)(nil)

// NewEventLog returns an empty event log. log and reg may be nil.
func NewEventLog(log *slog.Logger, clk clock.Clock, reg *metrics.Registry) *EventLog {
	return &EventLog{ring: make([]Event, RingSize), logged: map[EventType]time.Time{}, skipped: map[EventType]int{}, log: log, clk: clk, reg: reg}
}

// Add records an event; At is set from the clock when zero, and is in UTC.
func (l *EventLog) Add(e Event) {
	if e.At.IsZero() {
		e.At = l.clk.Now()
	}
	e.At = e.At.UTC()
	l.mu.Lock()
	l.ring[l.next] = e
	l.next = (l.next + 1) % RingSize
	if l.next == 0 {
		l.full = true
	}
	last, seen := l.logged[e.Type]
	doLog := !seen || e.At.Sub(last) >= LogEvery
	skipped := 0
	if doLog {
		l.logged[e.Type] = e.At
		skipped, l.skipped[e.Type] = l.skipped[e.Type], 0
	} else {
		l.skipped[e.Type]++
	}
	l.mu.Unlock()
	if l.reg != nil {
		l.reg.Counter("collector_events_total", string(e.Type)).Inc()
	}
	if doLog && l.log != nil {
		attrs := []slog.Attr{
			slog.String("code", e.Type.Code().ID()), slog.String("type", string(e.Type)), slog.String("subject", e.Subject),
			slog.Float64("value", e.Value), slog.Float64("threshold", e.Threshold), slog.String("unit", e.Unit),
			slog.Int("not_logged_since_last", skipped),
		}
		if e.Reason != "" {
			attrs = append(attrs, slog.String("reason", e.Reason))
		}
		if e.Detail != "" {
			attrs = append(attrs, slog.String("detail", e.Detail))
		}
		l.log.LogAttrs(context.Background(), slog.LevelWarn, "collector event", attrs...)
	}
}

// Since counts the kept events of some types from a moment on, and returns
// when the latest was.
func (l *EventLog) Since(from time.Time, types ...EventType) (n int, last time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.ring {
		if e := &l.ring[i]; !e.At.Before(from) && slices.Contains(types, e.Type) {
			n++
			if e.At.After(last) {
				last = e.At
			}
		}
	}
	return n, last
}

// Recent returns up to n events, newest first.
func (l *EventLog) Recent(n int) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	size := l.next
	if l.full {
		size = RingSize
	}
	if n <= 0 || n > size {
		n = size
	}
	out := make([]Event, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, l.ring[(l.next-i+RingSize)%RingSize])
	}
	return out
}
