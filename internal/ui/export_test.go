// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
)

// Row is what a row of the table declares, for the tests from outside, which
// run a whole collector.
type Row struct {
	Method, Path             string
	Rule                     access.Rule
	Anyone, Monitoring, File bool
	Records                  []accesslog.Action
	Params                   []string
}

// Pages are pages that exist only in a test, and answer with their path.
func Pages(rows ...Row) (out []page) {
	for _, r := range rows {
		p := page{
			method: r.Method, path: r.Path, rule: r.Rule, anyone: r.Anyone, monitoring: r.Monitoring, file: r.File, records: r.Records, params: r.Params,
			serve: func(q *request) error { return q.Send(200, "text/plain", []byte(r.Path)) },
		}
		if !r.File {
			p.title = "ui.home.title"
		}
		out = append(out, p)
	}
	return out
}

// NewWith is New with more pages.
func NewWith(o Options, more ...page) (*Server, error) {
	return newServer(o, slices.Concat(table(), more))
}

// Finds answers the searches of the pages instead of the collector.
func (s *Server) Finds(f func(*api.Caller, api.SearchRequest) (*api.Calls, error)) { s.search = f }

// Opens answers how a call is opened by the pages instead of the collector.
func (s *Server) Opens(f func(*api.Caller, string) (*api.Opened, error)) { s.open = f }

// Follows answers how far a deep search is instead of the collector.
func (s *Server) Follows(f func(*api.Caller, string) (*api.DeepSearch, error)) { s.job = f }

// Names returns the values of the API that the pages have a text for.
func Names() (states, reasons, skipped map[string]string) {
	return deepStates, deepReasons, deepSkipped
}

// SystemNames returns the values of the status view that the pages have a
// text for.
func SystemNames() (failing, storage, days, events map[string]string) {
	return systemFailing, systemStorage, systemDays, systemEvents
}

// Shell is the line that a page writes for some words.
func Shell(words ...string) string { return shell(words...) }

// Rows returns the table of a server.
func (s *Server) Rows() (out []Row) {
	for _, p := range s.pages.rows {
		out = append(out, Row{p.method, p.path, p.rule, p.anyone, p.monitoring, p.file, p.records, p.params})
	}
	return out
}

// Remembers returns how many visits a server knows after n others began.
func Remembers(n int, now time.Time) (known int, firstAgain bool) {
	var v visits
	none := func() error { return nil }
	for i := range n {
		_ = v.once(visit{"s", "c", strconv.Itoa(i)}, now, none)
	}
	known = len(v.recorded)
	_ = v.once(visit{"s", "c", "0"}, now, func() error { firstAgain = true; return nil })
	return known, firstAgain
}
