// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Audit reads what everybody did.
type Audit interface {
	Read(ctx context.Context, who string, f *audit.Filter, cursor string, limit int) (*audit.Page, error)
	Export(ctx context.Context, who string, f *audit.Filter, format string, out io.Writer, started func() error) error
	// Last is the last verification of both records; nil before the first.
	Last() *audit.Chain
}

// AuditRecords is the answer of GET /audit.
type AuditRecords struct {
	Records []audit.JSONEntry `json:"records"` // the newest first
	Next    *string           `json:"next"`    // cursor of the next page; null at the end
	Partial bool              `json:"partial"` // the time of a search ended: next goes on
	Chain   *audit.Chain      `json:"chain"`   // the last verification, which is done at start and once a day; null before the first one
}

// AuditExport is the answer of GET /audit/export in JSON.
type AuditExport struct {
	Records      []audit.JSONEntry `json:"records"`       // the newest first
	Complete     bool              `json:"complete"`      // false when it has the most that an export can, or took too long
	CompleteFrom *time.Time        `json:"complete_from"` // time from which it has everything; null when it is complete
}

// AuditRequest says which records are wanted.
type AuditRequest struct {
	Range  query.RangeText
	Filter audit.Filter // without its times
	Cursor string
	Limit  int
}

var viewAudit = access.Rule{Permission: access.ViewAudit, Whole: true}

// AuditFilters are the names of the parameters that choose records.
var AuditFilters = []string{"user", "token", "action", "object", "address", "result", "record"}

func auditParams(more ...param) []param {
	return append(append(rangeParams[:len(rangeParams):len(rangeParams)],
		param{name: "user", doc: "ID or name of a person, or the name of who ran a command on the server."},
		param{name: "token", doc: "ID or name of a token, also of the one that a person used."},
		param{name: "action", doc: "Such as call.read_raw or user.change, whole, or a family of them such as call.*."},
		param{name: "object", doc: "Exact text inside of what it was about: a call, a number, a name."},
		param{name: "address", doc: "Address that it came from."},
		param{name: "result", doc: "ok, partial, refused or error."},
		param{name: "record", doc: "administrative or access. Both by default."},
	), more...)
}

func auditEndpoints() []endpoint {
	return []endpoint{
		{
			method: http.MethodGet, path: "/audit", doc: "What everybody did: the administrative record and the access record in one list, the newest first. It needs a range.",
			rule: viewAudit, answer: AuditRecords{}, records: []accesslog.Action{accesslog.AuditSearch},
			params: auditParams(
				param{name: "limit", doc: "Records per page, 1 to 1,000. 100 by default.", kind: "integer"},
				param{name: "cursor", doc: "The value of next of the page before, with the same range and filters."},
			),
			serve: func(c *call) error {
				limit, err := c.number("limit", 100, 1, audit.MaxPage)
				if err != nil {
					return err
				}
				r := AuditRequest{Range: c.rangeText(), Filter: AuditFilterOf(c.params), Cursor: c.params.Get("cursor"), Limit: limit}
				return reply(c, http.StatusOK)(c.AuditRecords(r))
			},
		},
		{
			method: http.MethodGet, path: "/audit/export", doc: "The records of a range and filters, 100,000 at most, as a table or in JSON. It leaves an audit record.",
			rule: viewAudit, answer: AuditExport{}, text: "text/csv",
			params: auditParams(param{name: "format", doc: "csv or json. csv by default. In a table, a text that a spreadsheet would run as a formula has an apostrophe before it, and a last row with the result incomplete says from when it has everything."}),
			serve: func(c *call) error {
				format := audit.CSV
				if c.params.Has("format") {
					format = c.params.Get("format")
				}
				return c.ExportAudit(AuditRequest{Range: c.rangeText(), Filter: AuditFilterOf(c.params)}, format, func() (io.Writer, error) {
					ExportHeaders(c.w.Header(), format, c.s.o.Clock.Now())
					return c.begin(http.StatusOK)
				})
			},
		},
	}
}

// AuditFilterOf reads the filter of a request or a form.
func AuditFilterOf(v url.Values) audit.Filter {
	return audit.Filter{User: v.Get("user"), Token: v.Get("token"), Action: v.Get("action"), Object: v.Get("object"), Address: v.Get("address"), Result: v.Get("result"), Record: v.Get("record")}
}

// ExportHeaders say what an export is and how its file is called.
func ExportHeaders(h http.Header, format string, now time.Time) {
	kind := "text/csv; charset=utf-8"
	if format == audit.JSON {
		kind = "application/json; charset=utf-8"
	}
	h.Set("Content-Type", kind)
	h.Set("Content-Disposition", `attachment; filename="aztarn-audit-`+now.UTC().Format("20060102-150405")+"."+format+`"`)
}

// filter completes the filter with its range.
func (r *AuditRequest) filter(now time.Time) (*audit.Filter, error) {
	if r.Range.From == "" && r.Range.Last == "" {
		return nil, invalid("it needs a range: from, or last")
	}
	times, err := r.Range.Parse(now, 0)
	if err != nil {
		return nil, err
	}
	f := r.Filter
	f.From, f.To = times.From, times.To
	return &f, nil
}

// asked are the filters as a record has them.
func (r *AuditRequest) asked() []string {
	var out []string
	f := &r.Filter
	for i, v := range []string{f.User, f.Token, f.Action, f.Object, f.Address, f.Result, f.Record} {
		if v != "" {
			out = append(out, AuditFilters[i]+": "+v)
		}
	}
	return out
}

func (c *Caller) reader() string { return string(c.who.Kind) + ":" + c.who.ID }

// AuditRecords reads a page of both records. The first page of a search
// leaves a record.
func (c *Caller) AuditRecords(r AuditRequest) (*AuditRecords, error) {
	f, err := r.filter(c.s.o.Clock.Now())
	if err != nil {
		return nil, err
	}
	p, err := c.s.o.Audit.Read(c.ctx, c.reader(), f, r.Cursor, r.Limit)
	if r.Cursor == "" {
		o := &accesslog.Object{From: &f.From, To: &f.To}
		for _, x := range r.asked() {
			if o.Query == nil {
				o.Query = new(x)
			} else {
				*o.Query += ", " + x
			}
		}
		err = c.recordOutcome(accesslog.Record{Action: accesslog.AuditSearch, Object: o}, err)
	}
	if err != nil {
		return nil, err
	}
	out := &AuditRecords{Records: make([]audit.JSONEntry, len(p.Entries)), Partial: p.Partial, Chain: c.s.o.Audit.Last()}
	for i := range p.Entries {
		out.Records[i] = p.Entries[i].AsJSON()
	}
	if p.Next != "" {
		out.Next = &p.Next
	}
	return out, nil
}

// ExportAudit writes the records of a filter to what begin opens, once the
// audit record of it is written.
func (c *Caller) ExportAudit(r AuditRequest, format string, begin func() (io.Writer, error)) error {
	f, err := r.filter(c.s.o.Clock.Now())
	if err != nil {
		return err
	}
	w := &later{}
	return c.s.o.Audit.Export(c.ctx, c.reader(), f, format, w, func() error {
		target := f.From.UTC().Format(time.RFC3339) + "/" + f.To.UTC().Format(time.RFC3339)
		err := c.s.o.Admin.Record(c.actor(), admin.ActionAuditExport, target, append([]string{"format: " + format}, r.asked()...)...)
		if err == nil {
			w.Writer, err = begin()
		}
		return err
	})
}

// AuditedName is the name of what an action was about, when its record has
// the ID of something that is still there.
func (c *Caller) AuditedName(action, target string) string {
	kind, _, _ := strings.Cut(action, ".")
	switch kind {
	case "user":
		if u, err := c.s.o.Accounts.User(target); err == nil {
			return u.Name
		}
	case "role":
		if r, err := c.s.o.Accounts.Role(target); err == nil {
			return r.Name
		}
	}
	return ""
}

// later is a writer that is known once the answer begins.
type later struct{ io.Writer }
