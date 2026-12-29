// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Bounds of a search in the history (data-model.md Bounds).
const (
	DefaultHistoryRange = 7 * 24 * time.Hour
	defaultHistoryPage  = 100
	historyWithin       = 10 * time.Second
)

// AlertHistory is the answer of GET /alerts/history.
type AlertHistory struct {
	From   time.Time   `json:"from"`
	To     time.Time   `json:"to"`
	Alerts []PastAlert `json:"alerts"` // the latest end first
	Next   *string     `json:"next"`   // cursor of the next page
}

// PastAlert is an alert that ended.
type PastAlert struct {
	Alert
	HighestSeverity string `json:"highest_severity"`
}

func historyEndpoints() []endpoint {
	return []endpoint{{
		method: http.MethodGet, path: "/alerts/history", doc: "The alerts that ended in a time, the last 7 days by default. Whoever has limits sees those about their tenants, trunks and nodes.",
		rule: access.Rule{Permission: access.ViewCalls}, records: []accesslog.Action{accesslog.AlertView}, answer: AlertHistory{},
		params: slices.Concat(alertFilters, []param{
			{name: "end_reason", doc: "Why it ended: `" + strings.Join(alerts.EndReasons, "`, `") + "`.", many: true},
			{name: "from", doc: "Begin of the range, by the end of the alerts."},
			{name: "to", doc: "End of the range; now by default."},
			{name: "last", doc: "A duration before now instead of from and to, such as 24h."},
			{name: "tz", doc: "IANA time zone of from and to without an offset."},
			{name: "limit", doc: "Alerts of a page, up to 1000; 100 by default.", kind: "integer"},
			{name: "cursor", doc: "The alerts after those of the page that gave it. The other parameters must be the same."},
		}),
		serve: func(c *call) error {
			f, err := c.alertFilter()
			if err != nil {
				return err
			}
			r := AlertHistoryRequest{Filter: f, Range: c.rangeText(), Cursor: c.params.Get("cursor")}
			r.Filter.Reasons = c.params["end_reason"]
			for _, s := range r.Filter.Reasons {
				if !slices.Contains(alerts.EndReasons, s) {
					return invalid("end_reason is not one of " + strings.Join(alerts.EndReasons, ", "))
				}
			}
			if r.Limit, err = c.number("limit", defaultHistoryPage, 1, alerts.MaxHistoryPage); err != nil {
				return err
			}
			p, err := c.AlertHistory(r)
			if err != nil {
				return err
			}
			out := AlertHistory{From: p.Range.From, To: p.Range.To, Alerts: make([]PastAlert, len(p.Alerts)), Next: text(p.Next)}
			w := c.alertWriter()
			for i := range p.Alerts {
				a := &p.Alerts[i]
				out.Alerts[i] = PastAlert{w.alert(a), cmp.Or(a.HighestSeverity, a.Severity)}
			}
			return c.answer(http.StatusOK, out)
		},
	}}
}

// AlertHistoryRequest is a page of the history.
type AlertHistoryRequest struct {
	Filter alerts.Filter
	Range  query.RangeText
	Limit  int
	Cursor string
}

// AlertHistoryPage are the alerts of a page.
type AlertHistoryPage struct {
	Range  query.Range
	Alerts []alerts.Alert
	Next   string
}

// historyCursor is where the next page begins. It has nothing that somebody
// may not know: what they see is decided for every page.
type historyCursor struct {
	From time.Time `json:"f"`
	To   time.Time `json:"t"`
	At   time.Time `json:"a"`
	ID   string    `json:"i"`
}

func (x historyCursor) text() string {
	b, _ := json.Marshal(x)
	return base64.RawURLEncoding.EncodeToString(b)
}

func openHistoryCursor(s string) (*historyCursor, error) {
	var x historyCursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(s) > 1024 || json.Unmarshal(b, &x) != nil || x.ID == "" || !x.From.Before(x.To) {
		return nil, errcode.New(errcode.SearchCursorInvalid)
	}
	return &x, nil
}

// AlertHistory returns alerts that ended and that the caller may see. The
// first page is recorded.
func (c *Caller) AlertHistory(r AlertHistoryRequest) (*AlertHistoryPage, error) {
	out := &AlertHistoryPage{}
	var before *alerts.HistoryPlace
	if r.Cursor != "" {
		x, err := openHistoryCursor(r.Cursor)
		if err != nil {
			return nil, err
		}
		out.Range, before = query.Range{From: x.From, To: x.To}, &alerts.HistoryPlace{EndedAt: x.At, ID: x.ID}
	} else {
		var err error
		if out.Range, err = r.Range.Parse(c.s.o.Clock.Now(), DefaultHistoryRange); err != nil {
			return nil, err
		}
		o := &accesslog.Object{From: &out.Range.From, To: &out.Range.To, Rule: clip(strings.Join(r.Filter.Rules, ", "))}
		if err := c.record(accesslog.Record{Action: accesslog.AlertView, Object: o}); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(c.ctx, historyWithin)
	defer cancel()
	list, more, err := c.s.o.Alerts.History.Search(ctx, alerts.HistoryRequest{
		From: out.Range.From, To: out.Range.To, Limit: r.Limit, Before: before, Waiting: c.s.o.Alerts.Engine.Ended(),
		Match: func(a *alerts.Alert) bool { return a.Visible(c.scope) && r.Filter.Match(a) },
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, errcode.New(errcode.SearchNoProgress)
	}
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Withhold(c.scope)
	}
	if out.Alerts = list; more {
		last := &list[len(list)-1]
		out.Next = historyCursor{out.Range.From, out.Range.To, *last.EndedAt, last.ID}.text()
	}
	return out, nil
}
