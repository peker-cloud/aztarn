// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The state of the system (FR-016): the collector, its storage and what it
// measured. Nothing is changed here.

var manageSettings = access.Rule{Permission: access.ManageSettings, Whole: true}

// eventsShown is how many events the page has, of those that are kept.
const eventsShown = 200

// The texts of the values of the status view. A test compares them with
// those of their packages.
var systemFailing = map[string]string{
	observe.ReadySink:          i18n.Key("ui.system.failing.sink"),
	observe.ReadyWriteQueue:    i18n.Key("ui.system.failing.write_queue"),
	observe.ReadyAgentListener: i18n.Key("ui.system.failing.agent_listener"),
	observe.ReadyStoragePaused: i18n.Key("ui.system.failing.storage_paused"),
}

var systemStorage = map[string]string{
	"ready":       i18n.Key("ui.system.storage.ready"),
	"paused":      i18n.Key("ui.system.storage.paused"),
	"unavailable": i18n.Key("ui.system.storage.unavailable"),
}

var systemDays = map[string]string{
	string(storage.TypeCall):          i18n.Key("ui.system.days.call"),
	string(storage.TypeDetail):        i18n.Key("ui.system.days.detail"),
	string(storage.TypeMinute):        i18n.Key("ui.system.days.minute"),
	string(storage.TypeNonInvite):     i18n.Key("ui.system.days.non_invite"),
	string(storage.TypeNonInviteTx):   i18n.Key("ui.system.days.non_invite_tx"),
	string(storage.TypeQualityMinute): i18n.Key("ui.system.days.quality_minute"),
	string(storage.TypeFindingAck):    i18n.Key("ui.system.days.finding_ack"),
	string(storage.TypeLegLink):       i18n.Key("ui.system.days.leg_link"),
}

var systemEvents = map[string]string{
	string(observe.EventClockOffset):          i18n.Key("ui.system.event.clock_offset"),
	string(observe.EventClockStep):            i18n.Key("ui.system.event.clock_step"),
	string(observe.EventWriteQueueFull):       i18n.Key("ui.system.event.write_queue_full"),
	string(observe.EventCapReached):           i18n.Key("ui.system.event.cap_reached"),
	string(observe.EventNodeReplaced):         i18n.Key("ui.system.event.node_replaced"),
	string(observe.EventSinkFailing):          i18n.Key("ui.system.event.sink_failing"),
	string(observe.EventDaysNotPrepared):      i18n.Key("ui.system.event.days_not_prepared"),
	string(observe.EventStorageStepFailed):    i18n.Key("ui.system.event.step_failed"),
	string(observe.EventDropUnarchived):       i18n.Key("ui.system.event.dropped_unarchived"),
	string(observe.EventStoragePaused):        i18n.Key("ui.system.event.paused"),
	string(observe.EventEarlyDrop):            i18n.Key("ui.system.event.early_drop"),
	string(observe.EventMaintenanceOverdue):   i18n.Key("ui.system.event.maintenance_overdue"),
	string(observe.EventArchiveFailed):        i18n.Key("ui.system.event.archive_failed"),
	string(observe.EventCertificateUnusable):  i18n.Key("ui.system.event.certificate_unusable"),
	string(observe.EventCertificateExpiring):  i18n.Key("ui.system.event.certificate_expiring"),
	string(observe.EventAccessLogDeleted):     i18n.Key("ui.system.event.access_log_deleted"),
	string(observe.EventDefinitionsDefaulted): i18n.Key("ui.system.event.definitions_defaulted"),
	string(observe.EventRuleFailed):           i18n.Key("ui.system.event.rule_failed"),
	string(observe.EventQualityFolded):        i18n.Key("ui.system.event.quality_folded"),
	string(observe.EventValueSetAside):        i18n.Key("ui.system.event.header_value_set_aside"),
	string(observe.EventCorrelationMemory):    i18n.Key("ui.system.event.correlation_memory"),
	string(observe.EventPlatformRefused):      i18n.Key("ui.system.event.platform_refused"),
	string(observe.EventPlatformSilent):       i18n.Key("ui.system.event.platform_silent"),
	string(observe.EventPlatformNoCallID):     i18n.Key("ui.system.event.platform_no_call_id"),
	string(observe.EventProviderState):        i18n.Key("ui.system.event.provider_state"),
	string(observe.EventRecordAltered):        i18n.Key("ui.system.event.record_altered"),
	string(observe.EventRecordsExpired):       i18n.Key("ui.system.event.records_expired"),
	string(observe.EventRecordsNotForwarded):  i18n.Key("ui.system.event.records_not_forwarded"),
	string(observe.EventAccountsUnreadable):   i18n.Key("ui.system.event.accounts_unreadable"),
	string(observe.EventRulesSkipped):         i18n.Key("ui.system.event.rules_skipped"),
	string(observe.EventAlertDestination):     i18n.Key("ui.system.event.alert_destination"),
	string(observe.EventAlertsDropped):        i18n.Key("ui.system.event.alerts_dropped"),
	string(observe.EventAlertRuleMemory):      i18n.Key("ui.system.event.alert_rule_memory"),
	string(observe.EventAlertsLimit):          i18n.Key("ui.system.event.alerts_limit"),
	string(observe.EventAlertHistoryDeleted):  i18n.Key("ui.system.event.alert_history_deleted"),
	string(observe.EventAlertStateUnreadable): i18n.Key("ui.system.event.alert_state_unreadable"),
	string(observe.EventMetricsFolded):        i18n.Key("ui.system.event.metrics_folded"),
}

func systemPage(q *request) error {
	s := q.CollectorStatus()
	return q.show(http.StatusOK, view{title: html.T("ui.system.title"), body: []html.Part{
		q.factCard("collector", html.T("ui.system.collector"), html.A(html.Class("button"), html.Href(q.to("/system")), html.Icon("refresh"), html.T("ui.system.again")), q.collectorFacts(&s)),
		q.storageCard(s.Storage), q.eventCard(),
	}})
}

func (q *request) factCard(id string, title html.Text, more html.Part, facts []fact) html.Node {
	return html.Div(
		html.Class("card"), html.ID(id), html.Header(html.H2(title), more),
		html.Dl(html.Class("body pairs facts"), html.Each(facts, func(p fact) html.Node {
			return html.Div(html.Dt(p.term), html.Dd(html.DataAttr("value", p.name), or(p.value)))
		})),
	)
}

// namesInMetrics say who sees the names of trunks and tenants in the metrics.
var namesInMetrics = map[string]string{"local": i18n.Key("ui.system.metrics.local"), "token": i18n.Key("ui.system.metrics.token"), "off": i18n.Key("ui.system.metrics.off")}

func (q *request) say(t html.Text) *string { return new(t.In(q.loc)) }

func (q *request) of(n, limit string) *string { return q.say(html.T("ui.system.of", n, limit)) }

func (q *request) collectorFacts(s *statusview.Status) []fact {
	f := q.format
	number := func(n int) string { return f.Number(int64(n)) }
	ready := q.say(html.T("ui.system.ready.yes"))
	if !s.Ready {
		var why []string
		for _, x := range s.Failing {
			why = append(why, named(systemFailing, x).In(q.loc))
		}
		ready = q.say(html.T("ui.system.ready.no", strings.Join(why, "; ")))
	}
	uptime := time.Duration(s.UptimeS) * time.Second
	out := []fact{
		{"ready", html.T("ui.system.ready"), ready},
		{"version", html.T("ui.system.version"), &s.Version},
		{"started", html.T("ui.system.started"), new(f.Time(q.s.o.Clock.Now().Add(-uptime)))},
		{"agents", html.T("ui.system.agents"), q.say(html.T("ui.system.agents.counts", number(s.Agents.Connected), number(s.Agents.Enrolled), number(s.Agents.Revoked)))},
		{"hep", html.T("ui.system.hep"), new(number(len(s.HEP)))},
		{"calls", html.T("ui.system.calls"), q.of(number(s.Calls.Active), number(s.Calls.Cap))},
		{"write_queue", html.T("ui.system.write_queue"), q.of(f.Bytes(s.WriteQ.Bytes), f.Bytes(s.WriteQ.MaxBytes))},
	}
	analysis := html.T("ui.system.analysis.profile", s.Analysis.Profile, s.Analysis.Version)
	if s.Analysis.Unreadable != "" {
		analysis = html.T("ui.system.analysis.unreadable", s.Analysis.Unreadable)
	}
	out = append(out, fact{"analysis", html.T("ui.system.analysis"), q.say(analysis)})
	names := q.say(named(namesInMetrics, s.Metrics.Names))
	if s.Metrics.PlainToken {
		names = new(*names + " " + html.T("ui.system.metrics.plain").In(q.loc))
	}
	out = append(out, fact{"metrics", html.T("ui.system.metrics"), names})
	if a := s.API; a != nil {
		how := html.T("ui.system.api.plain", a.Listen)
		if a.Encrypted {
			how = html.T("ui.system.api.encrypted", a.Listen)
		}
		out = append(out, fact{"api", html.T("ui.system.api"), q.say(how)})
		if a.CertificateNotAfter != nil {
			out = append(out, fact{"certificate", html.T("ui.system.certificate"), new(f.Time(*a.CertificateNotAfter))})
		}
		var jobs []string
		for _, state := range slices.Sorted(maps.Keys(a.DeepSearches)) {
			if n := a.DeepSearches[state]; n > 0 {
				jobs = append(jobs, named(deepStates, state).In(q.loc)+" "+number(n))
			}
		}
		if len(jobs) == 0 {
			jobs = []string{"0"}
		}
		out = append(
			out, fact{"tokens", html.T("ui.system.tokens"), new(number(a.Tokens))}, fact{"connections", html.T("ui.system.connections"), new(number(a.Connections))},
			fact{"streams", html.T("ui.system.streams"), new(number(a.Streams))}, fact{"deep_searches", html.T("ui.system.deep_searches"), new(strings.Join(jobs, ", "))},
		)
	}
	if u := s.UI; u != nil {
		out = append(out, fact{"sessions", html.T("ui.system.sessions"), q.say(html.T("ui.system.sessions.counts", number(u.Sessions[string(session.Normal)]), number(u.Sessions[string(session.Monitoring)])))})
	}
	return out
}

func (q *request) storageCard(s *statusview.StorageStatus) html.Node {
	if s == nil {
		return html.Group()
	}
	f := q.format
	state := named(systemStorage, s.State).In(q.loc)
	facts := []fact{{"state", html.T("ui.system.storage.state"), &state}, {"backend", html.T("ui.system.storage.backend"), &s.Backend}}
	if s.FreePct != nil {
		facts = append(facts, fact{"free", html.T("ui.system.storage.free"), q.say(html.T("ui.system.at_least", f.Percent(*s.FreePct), f.Percent(float64(s.MinFreePct))))})
	}
	var size *string
	if s.Bytes != nil {
		if size = new(f.Bytes(*s.Bytes)); s.MaxBytes > 0 {
			size = q.of(f.Bytes(*s.Bytes), f.Bytes(s.MaxBytes))
		}
	}
	facts = append(facts, fact{"bytes", html.T("ui.system.storage.bytes"), size})
	for _, t := range storage.DayTypes {
		var days *string
		if s.Days != nil {
			days = new(f.Number(int64(s.Days[t])))
		}
		facts = append(facts, fact{"days_" + string(t), html.T("ui.system.storage.days", named(systemDays, string(t))), days})
	}
	var last *string
	if m := s.LastMaintenance; m != nil {
		result := html.T("ui.system.maintenance.ok", f.Time(m.At))
		if m.Result != storage.JobOK {
			result = html.T("ui.system.maintenance.failed", f.Time(m.At))
		}
		last = q.say(result)
	}
	facts = append(
		facts, fact{"maintenance", html.T("ui.system.maintenance"), last}, fact{"prepared", html.T("ui.system.storage.prepared"), &s.PreparedUntil},
		fact{"waiting", html.T("ui.system.storage.waiting"), new(f.Number(int64(s.WaitingArchive)))},
	)
	return q.factCard("storage", html.T("ui.system.storage"), nil, facts)
}

// measured writes a value of an event with its unit.
func (q *request) measured(v float64, unit string) html.Node {
	f := q.format
	switch unit {
	case "ms":
		return html.Data(f.Decimal(v, 1) + " " + unit)
	case "bytes":
		return html.Data(f.Bytes(int64(v)))
	case "percent":
		return html.Data(f.Percent(v))
	case "days":
		return html.T("ui.system.unit.days", f.Decimal(v, 1))
	case "hours":
		return html.T("ui.system.unit.hours", f.Decimal(v, 1))
	case "items":
		return html.Data(f.Number(int64(v)))
	}
	return absent()
}

func (q *request) eventCard() html.Node {
	list := q.CollectorEvents(eventsShown).Events
	if len(list) == 0 {
		return html.Div(html.Class("card"), html.ID("events"), html.Header(html.H2(html.T("ui.system.events"))), html.Div(html.Class("empty"), html.P(html.T("ui.system.events.none"))))
	}
	first, last := list[0].At, list[0].At
	for _, e := range list {
		if e.At.Before(first) {
			first = e.At
		}
		if e.At.After(last) {
			last = e.At
		}
	}
	times := q.format.Over(first, last)
	return html.Div(
		html.Class("card"), html.ID("events"), html.Header(html.H2(html.ID("events-title"), html.T("ui.system.events")), html.Span(html.Class("caption"), html.T("ui.system.events.about", strconv.Itoa(eventsShown)))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "events-title"), html.Table(
			html.Aria("labelledby", "events-title"),
			html.THead(html.Tr(
				col(html.T("ui.system.event.at", times.Heading())), col(html.T("ui.system.event.what")), col(html.T("ui.system.event.subject")),
				colNumber(html.T("ui.system.event.value")), colNumber(html.T("ui.system.event.threshold")), col(html.T("ui.system.event.code")),
			)),
			html.TBody(html.Each(list, func(e observe.Event) html.Node {
				value, threshold := absent(), absent()
				if e.Unit != "" {
					value, threshold = q.measured(e.Value, e.Unit), q.measured(e.Threshold, e.Unit)
				}
				return html.Tr(
					html.Td(html.Class("time"), html.Data(times.Cell(e.At))),
					html.Td(html.Class("wide"), named(systemEvents, string(e.Type)), html.If(e.Reason != "", html.Span(html.Class("caption block"), html.Data(e.Reason)))),
					html.Td(html.Data(e.Subject)), html.Td(html.Class("number"), value), html.Td(html.Class("number"), threshold), html.Td(html.Data(e.Type.Code().ID())),
				)
			})),
		)),
	)
}

// systemNotices are those of the state of the collector, for who can open
// it. A monitoring screen cannot.
func (q *request) systemNotices() (out []html.Part) {
	if q.Caller == nil || q.monitoring() || !q.may(manageSettings) {
		return nil
	}
	n, f := q.Notices(), q.format
	add := func(class, icon, at string, t html.Text) {
		out = append(out, html.Div(html.Class("notice "+class), html.DataAttr("notice", at), html.Icon(icon), html.P(t, html.Data(" "), html.A(html.Href(q.to("/system").At(at)), html.T("ui.notice.detail")))))
	}
	switch n.Storage {
	case "paused":
		why := html.T("ui.notice.paused.unknown")
		switch n.Pause.Reason {
		case storage.PauseFreeSpace:
			why = html.T("ui.notice.paused.free", f.Percent(n.Pause.Value), f.Percent(n.Pause.Threshold))
		case storage.PauseMaxBytes:
			why = html.T("ui.notice.paused.bytes", f.Bytes(int64(n.Pause.Value)), f.Bytes(int64(n.Pause.Threshold)))
		}
		add("warning", "warning", "storage", why)
	case "unavailable":
		add("warning", "warning", "storage", html.T("ui.notice.unavailable"))
	}
	if t := n.CertificateNotAfter; t != nil {
		add("warning", "clock", "collector", html.T("ui.notice.certificate", f.Time(*t)))
	}
	if n.CertificateUnusable {
		add("warning", "warning", "events", html.T("ui.notice.certificate.unusable"))
	}
	if n.Drops > 0 {
		add("notice-level", "about", "events", html.T("ui.notice.drops", f.Number(int64(n.Drops)), f.Time(n.DropsAt), query.LastText(statusview.DropsFor)))
	}
	return out
}
