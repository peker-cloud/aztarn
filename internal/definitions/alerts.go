// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Limits of alert rules (data-model.md of 009, Bounds).
const (
	MaxAlertRules       = 500
	MaxAlertQueries     = 50 // enabled and limited by a search
	MaxAlertBytes       = 512 << 10
	MaxAlertName        = 100
	MaxAlertNote        = 500
	MaxAlertNames       = 100 // of each list of limits
	MaxAlertQuery       = 1000
	MaxAlertUses        = 16 // destinations
	MaxAlertSchedule    = 7
	MaxAlertCodes       = 20
	DefaultAlertWindow  = 300
	DefaultAlertFor     = 300
	DefaultMinimumCalls = 50
)

// Alerts is the section of the alert rules (spec 009).
type Alerts struct {
	Rules []AlertRule `json:"rules,omitempty"`
	// SetupDismissed: somebody closed the offer to enable the rules about
	// Aztarn itself.
	SetupDismissed bool `json:"setup_dismissed,omitempty"`
}

// AlertRule says when there is an alert (data-model.md of 009, Rule). What is
// absent has its default, which the methods give.
type AlertRule struct {
	ID           string          `json:"id,omitempty"` // written by the collector
	Name         string          `json:"name"`
	Template     string          `json:"template,omitempty"` // that it comes from
	Enabled      bool            `json:"enabled,omitempty"`
	Type         string          `json:"type"`
	Parameters   AlertParameters `json:"parameters,omitzero"`
	Limits       AlertLimits     `json:"limits,omitzero"`
	By           string          `json:"by,omitempty"`            // `all`, `trunk`, `node`, `tenant` or `destination`
	Window       int             `json:"window,omitempty"`        // seconds
	For          *int            `json:"for,omitempty"`           // seconds that the condition must hold
	RecoverAfter *int            `json:"recover_after,omitempty"` // seconds on the other side of the threshold
	Warning      *float64        `json:"warning,omitempty"`
	Critical     *float64        `json:"critical,omitempty"`
	Severity     string          `json:"severity,omitempty"` // of a type without a value
	MinimumCalls int             `json:"minimum_calls,omitempty"`
	Destinations []string        `json:"destinations,omitempty"` // names of the configuration
	Schedule     []AlertSchedule `json:"schedule,omitempty"`
	Reminder     int             `json:"reminder,omitempty"` // seconds
	Note         string          `json:"note,omitempty"`
}

// AlertParameters are those of the types (contracts/rules.md of 009).
type AlertParameters struct {
	Metric       string   `json:"metric,omitempty"`
	Percentile   int      `json:"percentile,omitempty"`
	Direction    string   `json:"direction,omitempty"` // `above` or `below`
	Codes        []string `json:"codes,omitempty"`     // as 503 or 5xx
	Share        bool     `json:"share,omitempty"`     // percent of the calls instead of their number
	Finding      string   `json:"finding,omitempty"`   // rule of the analysis; any when absent
	AtLeast      string   `json:"at_least,omitempty"`  // severity of a finding
	Weeks        int      `json:"weeks,omitempty"`
	MinimumWeeks int      `json:"minimum_weeks,omitempty"`
	Usual        int      `json:"usual,omitempty"`    // attempts of previous weeks
	Attempts     int      `json:"attempts,omitempty"` // at least, in the window
	After        *float64 `json:"after,omitempty"`    // seconds
	Above        *float64 `json:"above,omitempty"`
	Below        *float64 `json:"below,omitempty"`
	Within       *float64 `json:"within,omitempty"`    // seconds
	LeaveOut     []string `json:"leave_out,omitempty"` // nodes
}

// AlertLimits are what a rule looks at: everything when empty. One name of
// each list that is present must agree.
type AlertLimits struct {
	Tenants      []string `json:"tenants,omitempty"`
	Trunks       []string `json:"trunks,omitempty"`
	Nodes        []string `json:"nodes,omitempty"`
	Destinations []string `json:"destinations,omitempty"` // groups of called numbers
	Query        string   `json:"query,omitempty"`        // a search instead of names
}

// Names tells whether there is a list of names.
func (l *AlertLimits) Names() bool {
	return len(l.Tenants)+len(l.Trunks)+len(l.Nodes)+len(l.Destinations) > 0
}

// AlertSchedule is a part of the week, in the time of its zone. When To is not
// after From, it ends the next day.
type AlertSchedule struct {
	Days []string `json:"days"` // `mon` to `sun`
	From string   `json:"from"` // as 08:30
	To   string   `json:"to"`
	Zone string   `json:"zone"`
}

// Weekdays by their name in a schedule, from Sunday as time.Weekday.
var Weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Divisions of a rule.
const (
	ByAll         = "all"
	ByTrunk       = "trunk"
	ByNode        = "node"
	ByTenant      = "tenant"
	ByDestination = "destination"
)

// Basis is which calls a type counts.
type Basis string

// The bases.
const (
	BasisEnded   Basis = "ended"
	BasisStarted Basis = "started"
	BasisNow     Basis = "now"
	BasisState   Basis = "state" // of the collector, not of calls
)

// Directions of a threshold.
const (
	AlertAbove = "above"
	AlertBelow = "below"
)

// Types of rule.
const (
	AlertMetric           = "metric"
	AlertAttempts         = "attempts"
	AlertConcurrency      = "concurrency"
	AlertCodes            = "codes"
	AlertFindings         = "findings"
	AlertMediaInProgress  = "media_in_progress"
	AlertChangeBefore     = "change_before"
	AlertChangeWeeks      = "change_weeks"
	AlertDestinationSpike = "destination_spike"
	AlertNoCalls          = "no_calls"

	AlertNodeSilent         = "node_silent"
	AlertClockOffset        = "clock_offset"
	AlertAgentDrops         = "agent_drops"
	AlertCollectorDrops     = "collector_drops"
	AlertWriteQueue         = "write_queue"
	AlertStorageUnavailable = "storage_unavailable"
	AlertStoragePaused      = "storage_paused"
	AlertDiskSpace          = "disk_space"
	AlertMaintenance        = "maintenance"
	AlertArchive            = "archive"
	AlertCertificate        = "certificate"
	AlertPlatform           = "platform"
	AlertProvider           = "provider"
	AlertDestinationSilent  = "destination_silent"
	AlertRecordAltered      = "record_altered"
)

// AlertType is what a type of rule takes.
type AlertType struct {
	Name  string
	Basis Basis // empty: that of the value it compares
	// By are its divisions, the default first; none for the state of Aztarn.
	By []string
	// Value: it has thresholds. Otherwise it has a severity.
	Value  bool
	Weeks  bool // it reads previous weeks
	Params []string
	// Limit is the parameter with the limit of a condition, its default,
	// range and unit.
	Limit    string
	Default  float64
	Min, Max float64
	Unit     string
	Nodes    bool // a condition of each node, which can be limited to some
	Window   bool // a condition that looks at a window
}

var (
	everyDivision = []string{ByTrunk, ByNode, ByTenant, ByDestination, ByAll}
	nowDivision   = []string{ByTrunk, ByNode, ByTenant, ByAll}
)

// AlertTypes are the types of contracts/rules.md of 009, in its order.
var AlertTypes = []AlertType{
	{Name: AlertMetric, Basis: BasisEnded, By: everyDivision, Value: true, Params: []string{"metric", "percentile"}},
	{Name: AlertAttempts, Basis: BasisStarted, By: everyDivision, Value: true, Params: []string{"direction"}},
	{Name: AlertConcurrency, Basis: BasisNow, By: nowDivision, Value: true, Params: []string{"direction"}},
	{Name: AlertCodes, Basis: BasisEnded, By: everyDivision, Value: true, Params: []string{"codes", "share"}},
	{Name: AlertFindings, Basis: BasisEnded, By: everyDivision, Value: true, Params: []string{"finding", "at_least", "share"}},
	{Name: AlertMediaInProgress, Basis: BasisNow, By: nowDivision, Value: true},
	{Name: AlertChangeBefore, By: everyDivision, Value: true, Params: []string{"metric", "percentile", "direction", "codes", "share"}},
	{Name: AlertChangeWeeks, By: everyDivision, Value: true, Weeks: true, Params: []string{"metric", "percentile", "direction", "codes", "share", "weeks", "minimum_weeks"}},
	{Name: AlertDestinationSpike, Basis: BasisStarted, By: []string{ByDestination}, Value: true, Weeks: true, Params: []string{"weeks", "minimum_weeks", "attempts"}},
	{Name: AlertNoCalls, Basis: BasisStarted, By: nowDivision, Weeks: true, Params: []string{"weeks", "minimum_weeks", "usual"}},

	{Name: AlertNodeSilent, Basis: BasisState, Nodes: true, Params: []string{"leave_out"}, Limit: "after", Default: 300, Min: 60, Max: 86_400, Unit: UnitSeconds},
	{Name: AlertClockOffset, Basis: BasisState, Nodes: true, Limit: "above", Default: 100, Min: 1, Max: 3_600_000, Unit: UnitMilliseconds},
	{Name: AlertAgentDrops, Basis: BasisState, Nodes: true, Window: true},
	{Name: AlertCollectorDrops, Basis: BasisState, Window: true},
	{Name: AlertWriteQueue, Basis: BasisState, Limit: "above", Default: 80, Min: 1, Max: 100, Unit: UnitPercent},
	{Name: AlertStorageUnavailable, Basis: BasisState},
	{Name: AlertStoragePaused, Basis: BasisState},
	{Name: AlertDiskSpace, Basis: BasisState, Limit: "below", Default: 15, Min: 1, Max: 99, Unit: UnitPercent},
	{Name: AlertMaintenance, Basis: BasisState},
	{Name: AlertArchive, Basis: BasisState},
	{Name: AlertCertificate, Basis: BasisState, Limit: "within", Default: 14 * 86_400, Min: 3600, Max: 365 * 86_400, Unit: UnitSeconds},
	{Name: AlertPlatform, Basis: BasisState},
	{Name: AlertProvider, Basis: BasisState},
	{Name: AlertDestinationSilent, Basis: BasisState},
	{Name: AlertRecordAltered, Basis: BasisState},
}

// TypeOf returns the type with a name, or nil.
func TypeOf(name string) *AlertType {
	for i := range AlertTypes {
		if AlertTypes[i].Name == name {
			return &AlertTypes[i]
		}
	}
	return nil
}

// AlertValue is what a rule can measure.
type AlertValue struct {
	Name       string
	Unit       string
	Under      bool // the threshold is crossed below it
	Min, Max   float64
	Percentile bool
	Counted    bool // a number of calls, which needs no minimum
	Basis      Basis
}

// AlertValues are the metrics of 006 that a rule can have.
var AlertValues = []AlertValue{
	{Name: "asr", Unit: UnitPercent, Under: true, Max: 100, Basis: BasisEnded},
	{Name: "ner", Unit: UnitPercent, Under: true, Max: 100, Basis: BasisEnded},
	{Name: "ser", Unit: UnitPercent, Under: true, Max: 100, Basis: BasisEnded},
	{Name: "seer", Unit: UnitPercent, Under: true, Max: 100, Basis: BasisEnded},
	{Name: "acd", Unit: UnitSeconds, Under: true, Max: 86_400, Basis: BasisEnded},
	{Name: "mos_p50", Under: true, Min: 1, Max: 5, Basis: BasisEnded},
	{Name: "ineffective", Unit: UnitPercent, Max: 100, Basis: BasisEnded},
	{Name: "one_way", Unit: UnitPercent, Max: 100, Basis: BasisEnded},
	{Name: "no_media", Unit: UnitPercent, Max: 100, Basis: BasisEnded},
	{Name: "loss", Unit: UnitPercent, Max: 100, Basis: BasisEnded},
	{Name: "srd", Unit: UnitSeconds, Max: 600, Percentile: true, Basis: BasisEnded},
	{Name: "jitter", Unit: UnitMilliseconds, Max: 10_000, Percentile: true, Basis: BasisEnded},
}

// What else a change can compare.
var (
	attemptsValue = AlertValue{Name: AlertAttempts, Max: 1e9, Counted: true, Basis: BasisStarted}
	codesValue    = AlertValue{Name: AlertCodes, Max: 1e9, Counted: true, Basis: BasisEnded}
)

// Compares tells whether the type compares a value with that of another time.
func (t *AlertType) Compares() bool { return t.Name == AlertChangeBefore || t.Name == AlertChangeWeeks }

// Measured returns what the rule measures, before any comparison; false for
// the state of Aztarn and for a rule that is not valid.
func (r *AlertRule) Measured() (AlertValue, bool) {
	p := &r.Parameters
	name := r.Type
	if t := TypeOf(r.Type); t != nil && (t.Compares() || r.Type == AlertMetric) {
		if name = p.Metric; r.Type == AlertMetric && (name == AlertAttempts || name == AlertCodes) {
			return AlertValue{}, false
		}
	}
	switch name {
	case AlertAttempts, AlertDestinationSpike, AlertNoCalls:
		return attemptsValue, true
	case AlertConcurrency, AlertMediaInProgress:
		return AlertValue{Name: name, Max: 1e9, Counted: true, Basis: BasisNow}, true
	case AlertCodes, AlertFindings:
		v := codesValue
		v.Name = name
		if p.Share {
			v.Unit, v.Max, v.Counted = UnitPercent, 100, false
		}
		return v, true
	}
	for _, v := range AlertValues {
		if v.Name == name {
			return v, true
		}
	}
	return AlertValue{}, false
}

// Threshold describes what warning and critical are compared with: that of
// Measured, or how much it changed.
func (r *AlertRule) Threshold() (AlertValue, bool) {
	v, ok := r.Measured()
	t := TypeOf(r.Type)
	if !ok || t == nil || !t.Value {
		return AlertValue{}, false
	}
	switch {
	case t.Compares():
		v.Unit, v.Min, v.Max, v.Under = UnitPercent, -100, 1e6, r.Parameters.Direction == AlertBelow
	case r.Type == AlertDestinationSpike:
		v.Unit, v.Min, v.Max = "x", 1, 1000
	case slices.Contains(t.Params, "direction"):
		v.Under = r.Parameters.Direction == AlertBelow
	}
	return v, true
}

// Basis is which calls the rule counts.
func (r *AlertRule) Basis() Basis {
	if v, ok := r.Measured(); ok {
		return v.Basis
	}
	return BasisState
}

// NeedsCalls tells whether the value needs a minimum number of calls.
func (r *AlertRule) NeedsCalls() bool {
	v, ok := r.Measured()
	t := TypeOf(r.Type)
	return ok && t != nil && (t.Compares() || !v.Counted)
}

func or[T comparable](v, other T) T {
	var zero T
	if v == zero {
		return other
	}
	return v
}

func secondsOf(n *int, other int) time.Duration {
	if n != nil {
		other = *n
	}
	return time.Duration(other) * time.Second
}

// WindowTime is the window in use.
func (r *AlertRule) WindowTime() time.Duration {
	d := DefaultAlertWindow
	if t := TypeOf(r.Type); t != nil && t.Weeks {
		d = 900
	}
	return time.Duration(or(r.Window, d)) * time.Second
}

// ForTime is how long the condition must hold.
func (r *AlertRule) ForTime() time.Duration { return secondsOf(r.For, DefaultAlertFor) }

// RecoverTime is how long it must not hold for the end.
func (r *AlertRule) RecoverTime() time.Duration { return secondsOf(r.RecoverAfter, DefaultAlertFor) }

// Calls is the minimum number of calls in use, 0 when none is needed.
func (r *AlertRule) Calls() int {
	if !r.NeedsCalls() {
		return 0
	}
	return or(r.MinimumCalls, DefaultMinimumCalls)
}

// Division is the one in use; empty for the state of Aztarn.
func (r *AlertRule) Division() string {
	if t := TypeOf(r.Type); r.By == "" && t != nil && len(t.By) > 0 {
		return t.By[0]
	}
	return r.By
}

// AlertSeverity is that of a rule without a value.
func (r *AlertRule) AlertSeverity() string { return or(r.Severity, "warning") }

// Percentile, weeks and the rest, in use.
func (p *AlertParameters) PercentileInUse() int { return or(p.Percentile, 95) }

// WeeksInUse returns how many weeks are read, and how many are needed.
func (p *AlertParameters) WeeksInUse() (weeks, least int) {
	weeks = or(p.Weeks, 4)
	return weeks, or(p.MinimumWeeks, min(2, weeks))
}

// FindingSeverity is the lowest of the findings that count.
func (p *AlertParameters) FindingSeverity() string { return or(p.AtLeast, "info") }

// UsualInUse is what previous weeks must have had.
func (p *AlertParameters) UsualInUse() int { return or(p.Usual, 20) }

// AttemptsInUse is how many there must be now.
func (p *AlertParameters) AttemptsInUse() int { return or(p.Attempts, 50) }

func (p *AlertParameters) pointer(name string) **float64 {
	switch name {
	case "after":
		return &p.After
	case "above":
		return &p.Above
	case "below":
		return &p.Below
	case "within":
		return &p.Within
	}
	return nil
}

func (p *AlertParameters) limit(name string) *float64 {
	if x := p.pointer(name); x != nil {
		return *x
	}
	return nil
}

// LimitInUse is that of a condition of Aztarn.
func (r *AlertRule) LimitInUse() float64 {
	t := TypeOf(r.Type)
	if t == nil {
		return 0
	}
	if v := r.Parameters.limit(t.Limit); v != nil {
		return *v
	}
	return t.Default
}

// SameAlerts tells whether the alerts of a rule go on when it becomes another
// one: nothing that is measured changed (data-model.md of 009, States).
func SameAlerts(a, b *AlertRule) bool { return a.Measures() == b.Measures() }

// Measures tells rules apart by what they measure: a short text that is the
// same as long as their alerts go on. A default that is written measures the
// same as one that is absent.
func (r *AlertRule) Measures() string {
	x := *r
	x.Name, x.Template, x.Note, x.Destinations, x.Reminder = "", "", "", nil, 0
	x.Schedule = slices.Clone(r.Schedule)
	for i := range x.Schedule {
		x.Schedule[i].To = ""
	}
	x.By, x.MinimumCalls = r.Division(), r.Calls()
	if v, _ := r.Measured(); v.Percentile {
		x.Parameters.Percentile = r.Parameters.PercentileInUse()
	}
	x.Window = int(r.WindowTime() / time.Second)
	x.For, x.RecoverAfter = new(int(r.ForTime()/time.Second)), new(int(r.RecoverTime()/time.Second))
	if t := TypeOf(r.Type); t != nil {
		if !t.Value {
			x.Severity = r.AlertSeverity()
		}
		if t.Limit != "" {
			*x.Parameters.pointer(t.Limit) = new(r.LimitInUse())
		}
		if t.Weeks {
			x.Parameters.Weeks, x.Parameters.MinimumWeeks = r.Parameters.WeeksInUse()
		}
		if slices.Contains(t.Params, "usual") {
			x.Parameters.Usual = r.Parameters.UsualInUse()
		}
		if slices.Contains(t.Params, "attempts") {
			x.Parameters.Attempts = r.Parameters.AttemptsInUse()
		}
	}
	b, _ := json.Marshal(x)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// AlertRule returns a rule by its ID, or nil. Nobody may change it.
func (d *Document) AlertRule(id string) *AlertRule {
	i := slices.IndexFunc(d.Alerts.Rules, func(r AlertRule) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return &d.Alerts.Rules[i]
}

// Within tells whether every alert that a rule can have is of some tenants, so
// that a destination that is reserved for them can get it (R-17 of 009).
func (s *Set) Within(r *AlertRule, tenants []string) bool {
	ours := func(names []string, owner func(string) string) bool {
		return len(names) > 0 && !slices.ContainsFunc(names, func(n string) bool { return !slices.Contains(tenants, owner(n)) })
	}
	l := &r.Limits
	switch nodes := ours(l.Nodes, func(n string) string { return s.tenants.nodes[n] }); {
	case l.Query != "":
		return false // nothing shows in advance whose calls it finds
	case r.Division() == ByNode || TypeOf(r.Type) != nil && TypeOf(r.Type).Basis == BasisState:
		return nodes // what an alert names is the node
	default:
		return ours(l.Tenants, func(n string) string { return n }) || ours(l.Trunks, func(n string) string { return s.tenants.trunks[n] })
	}
}

// checkReserved refuses that a rule could send something of others to a
// destination that is reserved for some tenants, because of the rule (AZ-1804)
// or because the tenants have something else (AZ-1810). What was so before is
// no reason to refuse another change: it is not sent.
func checkReserved(cur *Set, next *Document, reserved map[string][]string) error {
	if len(reserved) == 0 || len(next.Alerts.Rules) == 0 {
		return nil
	}
	after := Compile(next)
	for i := range next.Alerts.Rules {
		r := &next.Alerts.Rules[i]
		for _, name := range r.Destinations {
			tenants := reserved[name]
			if len(tenants) == 0 || after.Within(r, tenants) {
				continue
			}
			old := cur.doc.AlertRule(r.ID)
			switch {
			case r.ID == "" || old == nil || !reflect.DeepEqual(old, r):
				return errcode.New(errcode.AlertDestinationTenants, name)
			case cur.Within(old, tenants):
				return errcode.New(errcode.AlertTenantsChange, r.Name, name)
			}
		}
	}
	return nil
}

// RulesUsing lists the names of the alert rules that are limited to a trunk,
// node, tenant or destination group.
func (d *Document) RulesUsing(kind, name string) (out []string) {
	for i := range d.Alerts.Rules {
		r := &d.Alerts.Rules[i]
		list := map[string][]string{ByTrunk: r.Limits.Trunks, ByNode: r.Limits.Nodes, ByTenant: r.Limits.Tenants, ByDestination: r.Limits.Destinations}[kind]
		if slices.Contains(list, name) {
			out = append(out, r.Name)
		}
	}
	return out
}

// RulesLosing lists the names of the alert rules of next that are limited to a
// trunk, tenant or destination group that is not in it any more.
func (d *Document) RulesLosing(next *Document) (out []string) {
	lost := func(before, after []string) (out []string) {
		for _, n := range before {
			if !slices.Contains(after, n) {
				out = append(out, n)
			}
		}
		return out
	}
	names := func(x *Document) (trunks, tenants, groups []string) {
		for i := range x.Trunks {
			trunks = append(trunks, x.Trunks[i].Name)
		}
		for i := range x.Tenants {
			tenants = append(tenants, x.Tenants[i].Name)
		}
		for i := range x.Destinations {
			groups = append(groups, x.Destinations[i].Name)
		}
		return trunks, tenants, groups
	}
	trunks, tenants, groups := names(d)
	trunksNow, tenantsNow, groupsNow := names(next)
	for _, x := range []struct {
		kind  string
		names []string
	}{{ByTrunk, lost(trunks, trunksNow)}, {ByTenant, lost(tenants, tenantsNow)}, {ByDestination, lost(groups, groupsNow)}} {
		for _, n := range x.names {
			out = append(out, next.RulesUsing(x.kind, n)...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (a *Alerts) giveIDs() {
	for i := range a.Rules {
		for a.Rules[i].ID == "" {
			var b [8]byte
			_, _ = rand.Read(b[:]) // it never fails
			id := hex.EncodeToString(b[:])
			if !slices.ContainsFunc(a.Rules, func(r AlertRule) bool { return r.ID == id }) {
				a.Rules[i].ID = id
			}
		}
	}
}

var (
	alertIDRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[0-9a-f]{16}$`) })
	codeRe    = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[1-6](xx|[0-9]{2})$`) })
	timeRe    = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`) })
	useRe     = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9-]{1,64}$`) })
)

func (v *validator) alerts(a *Alerts) {
	v.most("alerts.rules", len(a.Rules), MaxAlertRules)
	// As they are written, so that the rest of the document has its own room.
	if b, err := json.MarshalIndent(a, "  ", "  "); err != nil || len(b) > MaxAlertBytes {
		v.errs = append(v.errs, Error{Path: "alerts", Key: i18n.Key("definitions.error.alert_size"), Args: []any{MaxAlertBytes >> 10}, Limit: true})
		return
	}
	names, ids, queries := map[string]bool{}, map[string]bool{}, 0
	for i := range a.Rules {
		r, path := &a.Rules[i], fmt.Sprintf("alerts.rules[%d]", i)
		switch name := strings.ToLower(r.Name); {
		case strings.TrimSpace(r.Name) != r.Name || r.Name == "" || !printable(r.Name, MaxAlertName):
			v.add(path+".name", i18n.Key("definitions.error.alert_text"), MaxAlertName)
		case names[name]:
			v.add(path+".name", i18n.Key("definitions.error.repeated"), r.Name)
		default:
			names[name] = true
		}
		if r.ID != "" && (!alertIDRe().MatchString(r.ID) || ids[r.ID]) {
			v.add(path+".id", i18n.Key("definitions.error.alert_id"))
		}
		ids[r.ID] = true
		if r.Enabled && r.Limits.Query != "" {
			queries++
		}
		v.alertRule(path, r)
	}
	if queries > MaxAlertQueries {
		v.errs = append(v.errs, Error{Path: "alerts.rules", Key: i18n.Key("definitions.error.alert_queries"), Args: []any{MaxAlertQueries}, Limit: true})
	}
}

func (v *validator) alertRule(path string, r *AlertRule) {
	if r.Template != "" && !useName(r.Template) {
		v.add(path+".template", i18n.Key("definitions.error.name"))
	}
	if !printableLines(r.Note, MaxAlertNote) {
		v.add(path+".note", i18n.Key("definitions.error.text"), MaxAlertNote)
	}
	v.names(path+".destinations", r.Destinations, MaxAlertUses, func(s string) bool { return useRe().MatchString(s) })
	if r.Reminder != 0 {
		v.between(path+".reminder", r.Reminder, 900, 7*86_400)
	}
	for _, x := range []struct {
		name  string
		value *int
	}{{".for", r.For}, {".recover_after", r.RecoverAfter}} {
		if x.value != nil {
			v.between(path+x.name, *x.value, 0, 86_400)
		}
	}
	v.schedule(path+".schedule", r.Schedule)
	t := TypeOf(r.Type)
	if t == nil {
		v.add(path+".type", i18n.Key("definitions.error.alert_type"))
		return
	}
	v.alertParameters(path+".parameters", r, t)
	v.alertLimits(path+".limits", r, t)
	switch {
	case len(t.By) == 0 && r.By != "":
		v.add(path+".by", i18n.Key("definitions.error.not_for_type"))
	case r.By != "":
		v.option(path+".by", r.By, t.By)
	}
	low := 60
	if t.Weeks {
		low = 900
	}
	switch b := r.Basis(); {
	case r.Window == 0:
	case b == BasisNow || b == BasisState && !t.Window:
		v.add(path+".window", i18n.Key("definitions.error.not_for_type"))
	default:
		v.between(path+".window", r.Window, low, 3600)
	}
	if r.MinimumCalls != 0 {
		if !r.NeedsCalls() {
			v.add(path+".minimum_calls", i18n.Key("definitions.error.not_for_type"))
		} else {
			v.between(path+".minimum_calls", r.MinimumCalls, 1, MaxMinimumCalls)
		}
	}
	v.thresholds(path, r, t)
}

func useName(s string) bool { return nameRe().MatchString(s) }

func printableLines(s string, most int) bool {
	return utf8.RuneCountInString(s) <= most && printable(strings.NewReplacer("\n", " ", "\r", " ").Replace(s), most)
}

func (v *validator) thresholds(path string, r *AlertRule, t *AlertType) {
	if !t.Value {
		if r.Warning != nil {
			v.add(path+".warning", i18n.Key("definitions.error.not_for_type"))
		}
		if r.Critical != nil {
			v.add(path+".critical", i18n.Key("definitions.error.not_for_type"))
		}
		if _, ok := writeq.ParseSeverity(r.Severity); r.Severity != "" && !ok {
			v.add(path+".severity", i18n.Key("definitions.error.option"), "info, notice, warning, critical")
		}
		return
	}
	if r.Severity != "" {
		v.add(path+".severity", i18n.Key("definitions.error.not_for_type"))
	}
	if r.Warning == nil && r.Critical == nil {
		v.add(path+".warning", i18n.Key("definitions.error.alert_threshold"))
		return
	}
	m, ok := r.Threshold()
	if !ok {
		return // the parameters say why
	}
	for _, x := range []struct {
		name  string
		value *float64
	}{{".warning", r.Warning}, {".critical", r.Critical}} {
		if x.value != nil && !(*x.value >= m.Min && *x.value <= m.Max) {
			v.add(path+x.name, i18n.Key("definitions.error.range"), number64(m.Min), number64(m.Max))
		}
	}
	if a, b := r.Warning, r.Critical; a != nil && b != nil && *a != *b && (*b < *a) != m.Under {
		v.add(path+".critical", i18n.Key("definitions.error.order"), number64(*a))
	}
}

func (v *validator) alertParameters(path string, r *AlertRule, t *AlertType) {
	p := &r.Parameters
	metric := p.Metric
	if r.Type == AlertCodes {
		metric = AlertCodes
	}
	// What a change does not use depends on what it compares.
	used := func(name string) bool {
		switch {
		case name == t.Limit:
			return true
		case !slices.Contains(t.Params, name):
			return false
		case name == "percentile":
			m, ok := r.Measured()
			return ok && m.Percentile
		case name == "codes", name == "share" && t.Compares():
			return metric == AlertCodes
		}
		return true
	}
	for _, x := range []struct {
		name string
		set  bool
	}{
		{"metric", p.Metric != ""},
		{"percentile", p.Percentile != 0},
		{"direction", p.Direction != ""},
		{"codes", len(p.Codes) > 0},
		{"share", p.Share},
		{"finding", p.Finding != ""},
		{"at_least", p.AtLeast != ""},
		{"weeks", p.Weeks != 0},
		{"minimum_weeks", p.MinimumWeeks != 0},
		{"usual", p.Usual != 0},
		{"attempts", p.Attempts != 0},
		{"after", p.After != nil},
		{"above", p.Above != nil},
		{"below", p.Below != nil},
		{"within", p.Within != nil},
		{"leave_out", len(p.LeaveOut) > 0},
	} {
		if x.set && !used(x.name) {
			v.add(path+"."+x.name, i18n.Key("definitions.error.not_for_type"))
		}
	}
	if slices.Contains(t.Params, "metric") {
		var names []string
		for _, m := range AlertValues {
			names = append(names, m.Name)
		}
		if t.Compares() {
			names = append(names, AlertAttempts, AlertCodes)
		}
		v.option(path+".metric", p.Metric, names)
	}
	if slices.Contains(t.Params, "direction") {
		v.option(path+".direction", p.Direction, []string{AlertAbove, AlertBelow})
	}
	if p.Percentile != 0 {
		v.between(path+".percentile", p.Percentile, 50, 99)
	}
	if used("codes") {
		if len(p.Codes) == 0 {
			v.add(path+".codes", i18n.Key("definitions.error.needed"))
		}
		v.most(path+".codes", len(p.Codes), MaxAlertCodes)
		for i, c := range p.Codes {
			if !codeRe().MatchString(c) || slices.Index(p.Codes, c) != i {
				v.add(fmt.Sprintf("%s.codes[%d]", path, i), i18n.Key("definitions.error.alert_codes"))
			}
		}
	}
	if p.Finding != "" && RuleIndex(p.Finding) < 0 {
		v.add(path+".finding", i18n.Key("definitions.error.rule"))
	}
	if _, ok := writeq.ParseSeverity(p.AtLeast); p.AtLeast != "" && !ok {
		v.add(path+".at_least", i18n.Key("definitions.error.option"), "info, notice, warning, critical")
	}
	if p.Weeks != 0 {
		v.between(path+".weeks", p.Weeks, 1, 4)
	}
	if p.MinimumWeeks != 0 {
		v.between(path+".minimum_weeks", p.MinimumWeeks, 1, or(p.Weeks, 4))
	}
	if p.Usual != 0 {
		v.between(path+".usual", p.Usual, 1, MaxMinimumCalls)
	}
	if p.Attempts != 0 {
		v.between(path+".attempts", p.Attempts, 1, MaxMinimumCalls)
	}
	if n := p.limit(t.Limit); n != nil && !(*n >= t.Min && *n <= t.Max) {
		v.add(path+"."+t.Limit, i18n.Key("definitions.error.range"), number64(t.Min), number64(t.Max))
	}
	v.names(path+".leave_out", p.LeaveOut, MaxAlertNames, validNode)
}

func validNode(s string) bool { return s != "" && printable(s, maxNode) }

// names checks a list of names, each one once.
func (v *validator) names(path string, list []string, most int, ok func(string) bool) {
	v.most(path, len(list), most)
	seen := map[string]bool{}
	for i, s := range list {
		at := fmt.Sprintf("%s[%d]", path, i)
		switch {
		case !ok(s):
			v.add(at, i18n.Key("definitions.error.name"))
		case seen[s]:
			v.add(at, i18n.Key("definitions.error.repeated"), s)
		}
		seen[s] = true
	}
}

// notAtClose are fields that a stored call can get later: they are not known
// when it ends.
var notAtClose = []string{"group"}

func (v *validator) alertLimits(path string, r *AlertRule, t *AlertType) {
	l := &r.Limits
	name := func(s string) bool { return useName(s) }
	v.names(path+".tenants", l.Tenants, MaxAlertNames, name)
	v.names(path+".trunks", l.Trunks, MaxAlertNames, name)
	v.names(path+".nodes", l.Nodes, MaxAlertNames, validNode)
	v.names(path+".destinations", l.Destinations, MaxAlertNames, name)
	basis := r.Basis()
	for _, x := range []struct {
		name string
		set  bool
		ok   bool
	}{
		{"tenants", len(l.Tenants) > 0, basis != BasisState},
		{"trunks", len(l.Trunks) > 0, basis != BasisState},
		{"nodes", len(l.Nodes) > 0, basis != BasisState || t.Nodes},
		{"destinations", len(l.Destinations) > 0, basis == BasisEnded || basis == BasisStarted},
		{"query", l.Query != "", basis == BasisEnded && !t.Weeks},
	} {
		if x.set && !x.ok {
			v.add(path+"."+x.name, i18n.Key("definitions.error.not_for_type"))
		}
	}
	if t.Weeks {
		by := r.Division()
		trunk, group := by == ByTrunk || len(l.Trunks) > 0, by == ByDestination || len(l.Destinations) > 0
		node, tenant := by == ByNode || len(l.Nodes) > 0, by == ByTenant || len(l.Tenants) > 0
		if trunk && group || node && tenant && (trunk || group) {
			v.add(path, i18n.Key("definitions.error.alert_weeks"))
		}
	}
	if l.Query == "" {
		return
	}
	if l.Names() {
		v.add(path+".query", i18n.Key("definitions.error.alert_query_only"))
	}
	if utf8.RuneCountInString(l.Query) > MaxAlertQuery {
		v.add(path+".query", i18n.Key("definitions.error.text"), MaxAlertQuery)
		return
	}
	q, err := query.Parse(l.Query, query.Calls)
	if err != nil {
		why := err.Error()
		var e *query.Error
		if errors.As(err, &e) {
			why = e.Error()
		}
		v.add(path+".query", i18n.Key("definitions.error.alert_query"), why)
		return
	}
	q.Conditions(func(c *query.Condition) {
		if slices.Contains(notAtClose, c.Field.Name) {
			v.add(path+".query", i18n.Key("definitions.error.alert_query_field"), c.Field.Name)
		}
	})
}

func (v *validator) schedule(path string, list []AlertSchedule) {
	v.most(path, len(list), MaxAlertSchedule)
	for i := range list {
		s, path := &list[i], fmt.Sprintf("%s[%d]", path, i)
		if len(s.Days) == 0 {
			v.add(path+".days", i18n.Key("definitions.error.empty"))
		}
		for j, d := range s.Days {
			if !slices.Contains(Weekdays, d) || slices.Index(s.Days, d) != j {
				v.add(fmt.Sprintf("%s.days[%d]", path, j), i18n.Key("definitions.error.alert_day"))
			}
		}
		if !timeRe().MatchString(s.From) {
			v.add(path+".from", i18n.Key("definitions.error.alert_time"))
		}
		if !timeRe().MatchString(s.To) {
			v.add(path+".to", i18n.Key("definitions.error.alert_time"))
		}
		if _, err := time.LoadLocation(s.Zone); err != nil || s.Zone == "" || s.Zone == "Local" {
			v.add(path+".zone", i18n.Key("definitions.error.alert_zone"))
		}
	}
}

// checkAlertNames refuses a rule that names something that does not exist.
// One that was there before stays: what it names could have been deleted, and
// it is shown as not evaluated (009 R-07). Nodes are not definitions: whoever
// saves the rule looks at them.
func checkAlertNames(cur, next *Document) error {
	v := &validator{}
	trunks, tenants, groups := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := range next.Trunks {
		trunks[next.Trunks[i].Name] = true
	}
	for i := range next.Tenants {
		tenants[next.Tenants[i].Name] = true
	}
	for i := range next.Destinations {
		groups[next.Destinations[i].Name] = true
	}
	for i := range next.Alerts.Rules {
		r := &next.Alerts.Rules[i]
		old := &AlertRule{}
		if x := cur.AlertRule(r.ID); r.ID != "" && x != nil {
			old = x
		}
		for _, x := range []struct {
			name     string
			now, was []string
			has      map[string]bool
		}{{"tenants", r.Limits.Tenants, old.Limits.Tenants, tenants}, {"trunks", r.Limits.Trunks, old.Limits.Trunks, trunks}, {"destinations", r.Limits.Destinations, old.Limits.Destinations, groups}} {
			for j, name := range x.now {
				if !x.has[name] && !slices.Contains(x.was, name) {
					v.add(fmt.Sprintf("alerts.rules[%d].limits.%s[%d]", i, x.name, j), i18n.Key("definitions.error.no_name"), name)
				}
			}
		}
	}
	return v.errs.Err()
}
