// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"cmp"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// RenderAlerts is the list of active alerts and of silences for people.
func RenderAlerts(loc i18n.Localizer, r *admin.AlertsReply) string {
	var b strings.Builder
	line := func(key string, args ...any) { b.WriteString(loc.T(view+"alerts."+key, args...) + "\n") }
	if len(r.Alerts) == 0 {
		line("none")
	}
	for i := range r.Alerts {
		a := &r.Alerts[i]
		silenced := ""
		if a.State == alerts.StateSilenced {
			silenced = loc.T(view + "alerts.silenced")
		}
		line("row", stamp(a.Started), a.Severity, a.Summary, silenced)
	}
	if len(r.Silences) > 0 {
		line("silences")
	}
	for i := range r.Silences {
		s := &r.Silences[i]
		covers := strings.Join(slices.Concat(s.Rules, s.Trunks, s.Nodes, s.Tenants), ", ")
		if s.Everything {
			covers = loc.T(view + "alerts.everything")
		}
		line("silence_row", stamp(s.StartsAt), stamp(s.EndsAt), covers, s.Reason, s.By)
	}
	return b.String()
}

// list answers the command `alerts list`. Texts have the language of the
// notifications.
func (a *alerting) list() admin.AlertsReply {
	cfg := a.rt.Config()
	texts := notify.NewTexts(cfg.Alerts.Language)
	out := admin.AlertsReply{V: admin.Version, Alerts: []admin.ActiveAlert{}, Silences: []admin.Silence{}}
	if at, _ := a.engine.Evaluated(); !at.IsZero() {
		out.EvaluatedAt = new(at.UTC())
	}
	list := a.engine.Alerts()
	for i := range list {
		x := &list[i]
		out.Alerts = append(out.Alerts, admin.ActiveAlert{Item: notify.ItemOf(x, x.Change, "", texts, cfg.Alerts.PublicURL), State: x.State, Silence: x.Silence})
	}
	names := map[string]string{}
	rules := a.rt.Definitions.Current().Document().Alerts.Rules
	for i := range rules {
		names[rules[i].ID] = rules[i].Name
	}
	now := a.rt.Clock.Now()
	for _, s := range a.engine.Silences() {
		if s.Over(now) {
			continue
		}
		var of []string
		for _, id := range s.Rules {
			of = append(of, cmp.Or(names[id], id))
		}
		out.Silences = append(out.Silences, admin.Silence{
			ID: s.ID, Rules: of, Trunks: s.Trunks, Nodes: s.Nodes, Tenants: s.Tenants, Everything: s.Everything, MinimumSeverity: s.MinimumSeverity, StartsAt: s.StartsAt, EndsAt: s.EndsAt, Reason: s.Reason, By: s.CreatedBy.User,
		})
	}
	return out
}

// status is the part of the alerts in the status view.
func (a *alerting) status() statusview.AlertsStatus {
	n := a.engine.Counts()
	out := statusview.AlertsStatus{Rules: n.Rules, Destinations: []statusview.DestinationStatus{}}
	if at, _ := a.engine.Evaluated(); !at.IsZero() {
		out.EvaluatedAt = new(at.UTC())
	}
	for k, x := range n.Alerts {
		if k[1] == "true" {
			out.Silenced += x
		} else {
			out.Active += x
		}
	}
	kinds := map[string]string{}
	for _, d := range a.rt.Config().Alerts.Destinations {
		kinds[d.Name] = d.Kind
	}
	for _, s := range a.hub.Status() {
		d := statusview.DestinationStatus{Name: s.Name, Kind: kinds[s.Name], State: s.State, Error: s.Error, Queued: s.Queued, Dropped: s.Dropped}
		if !s.Since.IsZero() {
			d.Since = new(s.Since.UTC())
		}
		out.Destinations = append(out.Destinations, d)
	}
	return out
}
