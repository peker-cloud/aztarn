// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/build"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/ui/format"
	"github.com/peker-cloud/aztarn/internal/ui/html"
	"github.com/peker-cloud/aztarn/internal/ui/panel"
)

// policy is what a page may load and where it may send something (R-05).
const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

const typeHTML = "text/html; charset=utf-8"

// Options configure a Server.
type Options struct {
	API       *api.Server // with sessions
	SourceURL string      // server.source_url
	Build     build.Info  // of this binary
	Panels    *panel.Boards
	// Preferences of those who sign in.
	Preferences *session.Preferences
	Clock       clock.Clock
	Metrics     *metrics.Registry
	Log         *slog.Logger
}

// Server answers the pages. It does so on the listener of the API, with its
// limits.
type Server struct {
	o      Options
	pages  *pages
	search func(*api.Caller, api.SearchRequest) (*api.Calls, error)
	open   func(c *api.Caller, uuid string) (*api.Opened, error) // without captured text
	job    func(c *api.Caller, id string) (*api.DeepSearch, error)
	visits accesslog.Once // that read captured text (R-09)
}

// New checks the table of pages.
func New(o Options) (*Server, error) { return newServer(o, table()) }

func newServer(o Options, rows []page) (*Server, error) {
	p, err := newPages(rows)
	if err != nil {
		return nil, err
	}
	return &Server{o: o, pages: p, search: (*api.Caller).Search, open: func(c *api.Caller, uuid string) (*api.Opened, error) { return c.OpenCall(uuid, false) }, job: (*api.Caller).DeepSearch}, nil
}

// request is what a page answers.
type request struct {
	*api.Visit
	*api.Caller

	s      *Server
	w      *answer
	r      *http.Request
	page   *page             // nil when there is no such page
	vars   map[string]string // of the path
	params url.Values        // of the address
	form   url.Values        // of the body

	choice session.Choice // of the person, or the defaults
	theme  string         // empty for that of the system
	loc    i18n.Localizer
	format *format.Format
}

// answer remembers the status, for the metrics.
type answer struct {
	http.ResponseWriter
	status int // 0 until the answer begins
}

// WriteHeader implements http.ResponseWriter.
func (a *answer) WriteHeader(status int) {
	if a.status == 0 {
		a.status = status
	}
	a.ResponseWriter.WriteHeader(status)
}

// Unwrap is for http.ResponseController.
func (a *answer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := &request{s: s, w: &answer{ResponseWriter: w}, r: r}
	var err error
	q.Visit, err = s.o.API.Visit(q.w, r)
	defer q.Close()
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", policy)
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Request-Id", q.ID)
	q.choose()

	if err == nil {
		err = q.run()
	}
	place, cut := q.place(), false
	switch {
	case err == nil:
	case r.Context().Err() != nil:
		q.w.status = 499 // the browser left
	case q.w.status != 0: // the end of the answer cannot be sent
		cut = true
		s.o.Log.Error("a page was cut", "request_id", q.ID, "page", place, "error", err)
	default:
		if err := q.refuse(err); err != nil {
			cut = true
		}
	}
	s.o.Metrics.Counter("collector_ui_requests_total", place, strconv.Itoa(q.w.status)).Inc()
	end := q.Streamed
	if end.IsZero() {
		end = s.o.Clock.Now()
	}
	s.o.Metrics.Histogram("collector_ui_request_seconds", place).Observe(end.Sub(q.Began).Seconds())
	if cut {
		panic(http.ErrAbortHandler) // so that the browser does not take it for a whole answer
	}
}

func (q *request) place() string {
	if q.page == nil {
		return "other"
	}
	return q.page.path
}

// run answers a request, or returns why it was not. The order is that of the
// API.
func (q *request) run() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = api.Recovered(p)
		}
	}()
	p, vars, allow := q.s.pages.find(q.r.Method, q.r.URL.EscapedPath())
	q.page, q.vars = p, vars
	site := api.SameSite(q.r)
	// The files of a page are for anyone: they do not take from the rate of
	// who opens it.
	if p == nil || !p.file || !p.rule.Public {
		err := q.Identify(p != nil && !p.rule.Public && !p.passive && site == nil)
		q.choose()
		if err != nil {
			return err
		}
	}
	switch {
	case p == nil && len(allow) == 0:
		return errcode.New(errcode.APINotFound)
	case p == nil:
		slices.Sort(allow)
		q.w.Header().Set("Allow", strings.Join(allow, ", "))
		return api.WithStatus(invalid("this method is not accepted here"), http.StatusMethodNotAllowed)
	case site != nil:
		return site
	case q.Who == nil && !p.rule.Public:
		return q.askToSignIn()
	case !p.rule.Public && q.settingUp() && !p.setup:
		if p.file {
			return errcode.New(errcode.APIUnauthenticated)
		}
		next := ""
		if q.r.Method == http.MethodGet {
			next = q.r.URL.RequestURI()
		}
		return q.redirect(q.stepAddress(q.Step(), next))
	case p.setup && !q.settingUp() && q.Who.Kind == access.KindUser:
		return q.redirect(q.to("/"))
	case q.monitoring() && !p.monitoring:
		return errcode.New(errcode.NotForMonitoring)
	}
	if !p.rule.Public && !p.passive {
		if text := q.Renewed(); text != "" {
			q.setCookie(text, q.Session.Kind)
		}
	}
	if q.Caller, err = q.Visit.Caller(p.rule, p.path, p.records); err != nil {
		return err
	}
	if q.params, err = p.query(q.r.URL.RawQuery); err != nil {
		return err
	}
	if q.form, err = q.Form(p.form, p.many, p.most); err != nil {
		return err
	}
	return p.serve(q)
}

func invalid(why string) error { return errcode.New(errcode.APIRequestInvalid, why) }

func (q *request) monitoring() bool { return q.Session != nil && q.Session.Kind == session.Monitoring }

// to is the address of a page.
func (q *request) to(path string, vars ...string) html.Address {
	return q.s.pages.paths.To(path, vars...)
}

// redirect sends the browser to another page, which it asks for with GET.
func (q *request) redirect(a html.Address) error {
	q.w.Header().Set("Location", a.String())
	return q.Send(http.StatusSeeOther, typeHTML, nil)
}

// askToSignIn answers a request without a session. The browser leaves the
// cookie out when a link of another site brought it here: then the page
// loads itself again, and that request is of this site. It cannot repeat,
// because a browser says so of the second one.
func (q *request) askToSignIn() error {
	if q.page.file {
		return errcode.New(errcode.APIUnauthenticated)
	}
	here, ok := q.s.pages.next(q.r.URL.RequestURI())
	if ok && q.r.Method == http.MethodGet && q.r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return q.goOn(here)
	}
	return q.redirect(q.signIn(here, ok && q.r.Method == http.MethodGet))
}

// signIn is the address of the sign-in page, which then leads to next.
func (q *request) signIn(next html.Address, ok bool) html.Address {
	a := q.to("/sign-in")
	if ok && next != q.to("/") {
		a = a.With("next", next.String())
	}
	return a
}

// refusal records an error and says how to answer it.
func (q *request) refusal(err error) api.Refusal {
	x := q.Refuse(err, q.place(), q.loc)
	if x.Wait > 0 {
		q.w.Header().Set("Retry-After", strconv.Itoa(x.Wait))
	}
	return x
}

// refuse answers with an error: a page that explains it, or a line for what
// no person looks at.
func (q *request) refuse(err error) error {
	x := q.refusal(err)
	if q.page != nil && q.page.file {
		return q.Send(x.Status, "text/plain; charset=utf-8", []byte(x.Error.Localized(q.loc)+"\n"))
	}
	return q.errorPage(&x)
}

// language chooses among the languages of the catalogs what a browser
// prefers.
func language(accept []string) string {
	best, weight := i18n.Fallback, 0.0
	for _, part := range strings.Split(strings.Join(accept, ","), ",") {
		name, q, _ := strings.Cut(part, ";")
		tag, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(name)), "-")
		w := 1.0
		if q, ok := strings.CutPrefix(strings.ReplaceAll(q, " ", ""), "q="); ok {
			var err error
			if w, err = strconv.ParseFloat(q, 64); err != nil {
				continue
			}
		}
		if slices.Contains(i18n.Languages, tag) && w > weight {
			best, weight = tag, w
		}
	}
	return best
}

// document sends a whole page.
func (q *request) document(status int, d html.Document) error {
	d.Lang, d.Theme, d.NoShortcuts = q.loc.Lang(), q.theme, !q.choice.Shortcuts
	d.Title = html.T("ui.title", d.Title)
	d.Favicon, d.Styles = q.asset("favicon.svg"), []html.Address{q.asset("app.css")}
	d.Modules = append([]html.Address{q.asset("app.js")}, d.Modules...)
	return q.Send(status, typeHTML, d.Append(nil))
}
