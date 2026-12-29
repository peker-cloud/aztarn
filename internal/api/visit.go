// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/session"
)

// Cookies of a session (spec 005 R-04). The second one is for a listener
// that only this host can reach and that does not encrypt: some browsers do
// not send a Secure cookie there.
const (
	CookieSecure = "__Host-aztarn"
	CookieLocal  = "aztarn-local"
)

// HeaderPassive marks a request that a script makes by itself: it is no use
// of the session.
const HeaderPassive = "Aztarn-Passive"

// Pages hands every path outside the API to h. It is called before Serve.
func (s *Server) Pages(h http.Handler) { s.pages = h }

// secure tells whether the browser speaks HTTPS, with this listener or with
// a declared proxy, which client checks.
func (s *Server) secure(r *http.Request) bool {
	return s.cert != nil || trusted(remote(r.RemoteAddr), s.o.Config().TrustedProxies)
}

// identify finds the session of the cookie, and who is behind it.
func (s *Server) identify(r *http.Request, use bool) (*session.Session, *access.Identity) {
	if s.o.Sessions == nil {
		return nil, nil
	}
	name := CookieLocal
	if s.secure(r) {
		name = CookieSecure
	}
	c, err := r.Cookie(name)
	if err != nil {
		return nil, nil
	}
	x, who, ok := s.o.Sessions.Find(c.Value, use)
	if !ok {
		return nil, nil
	}
	return &x, who
}

// crossOrigin finds requests that another site made a browser send. Those
// that only read pass.
var crossOrigin = http.NewCrossOriginProtection()

// SameSite refuses a request that changes something and that comes from
// another site (AZ-1401).
func SameSite(r *http.Request) error {
	if err := crossOrigin.Check(r); err != nil {
		return errcode.Wrap(errcode.OtherSite, err)
	}
	return nil
}

// bound gives a request its time. The timer ends its context; an answer
// that begins stops it.
func (s *Server) bound(w http.ResponseWriter, r *http.Request) (ctx context.Context, timer *time.Timer, cancel context.CancelCauseFunc) {
	control := http.NewResponseController(w)
	if r.ContentLength != 0 {
		_ = control.SetReadDeadline(time.Now().Add(s.answerWithin))
	}
	_ = control.SetWriteDeadline(time.Now().Add(s.answerWithin + s.sendWithin))
	ctx, cancel = context.WithCancelCause(r.Context())
	return ctx, time.AfterFunc(s.answerWithin, func() { cancel(context.DeadlineExceeded) }), cancel
}

// Visit is a request of a page. It passes the limits of a request of the
// API, and has a session where that one has a token.
type Visit struct {
	ID       string
	Began    time.Time
	Streamed time.Time // when a live stream began; zero for any other answer
	From     netip.Addr
	Secure   bool             // the browser speaks HTTPS
	Session  *session.Session // nil for nobody
	Who      *access.Identity

	s      *Server
	w      http.ResponseWriter
	r      *http.Request
	ctx    context.Context
	timer  *time.Timer
	cancel context.CancelCauseFunc

	attempt *accesslog.Object // of a sign-in, for its refusal
}

// Visit begins a request of a page. After an error only Refuse and Send can
// be used. Close ends it.
func (s *Server) Visit(w http.ResponseWriter, r *http.Request) (*Visit, error) {
	v := &Visit{Began: s.o.Clock.Now(), s: s, w: w, r: r}
	v.ID = requestID(v.Began)
	v.ctx, v.timer, v.cancel = s.bound(w, r)
	var err error
	if v.From, err = client(r, s.o.Config().TrustedProxies); err != nil {
		return v, err
	}
	v.Secure = s.secure(r)
	return v, s.take(s.perAddress, host(v.From))
}

// Close releases what a visit holds.
func (v *Visit) Close() {
	v.timer.Stop()
	v.cancel(nil)
}

// Identify looks for the session. use tells that a person did something,
// which a script can deny. Without a session there is no error.
func (v *Visit) Identify(use bool) error {
	v.Session, v.Who = v.s.identify(v.r, use && v.r.Header.Get(HeaderPassive) == "")
	if v.Who == nil {
		return nil
	}
	return v.s.take(v.s.perIdentity, rateKey(v.Who))
}

func rateKey(who *access.Identity) string { return string(who.Kind) + "/" + who.ID }

// Caller decides whether the page may be answered.
func (v *Visit) Caller(rule access.Rule, place string, records []accesslog.Action) (*Caller, error) {
	r := Request{ID: v.ID, From: v.From, Client: userAgent(v.r), Who: v.Who, Rule: rule, Place: place, Records: records}
	if v.Session != nil {
		r.Session = v.Session.ID
	}
	return v.s.Caller(v.ctx, r)
}

// Form reads the fields of a form. One that is not in names is refused, or
// given twice when it is not in many, and so is a body where there is no form.
func (v *Visit) Form(names, many []string, most int64) (url.Values, error) {
	most = cmp.Or(most, maxBody)
	if v.r.Method != http.MethodPost {
		if v.r.ContentLength != 0 {
			return nil, invalid("no body is accepted here")
		}
		return nil, nil
	}
	if v.r.ContentLength > most {
		return nil, tooLarge(most)
	}
	if t, _, err := mime.ParseMediaType(v.r.Header.Get("Content-Type")); v.r.ContentLength != 0 && (err != nil || t != "application/x-www-form-urlencoded") {
		return nil, invalid("the body must be a form")
	}
	body, err := io.ReadAll(http.MaxBytesReader(v.w, v.r.Body, most))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, tooLarge(most)
		}
		return nil, invalid("the form was not received whole")
	}
	_ = http.NewResponseController(v.w).SetReadDeadline(time.Time{})
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, invalid("the form is not encoded correctly")
	}
	for name, values := range form {
		if !slices.Contains(names, name) || len(values) > 1 && !slices.Contains(many, name) {
			return nil, invalid("unknown field " + clip(name) + ", or given twice")
		}
	}
	return form, nil
}

// Recovered is the error of a panic, whose value is not logged: it can have
// what somebody sent.
func Recovered(p any) error { return &panicError{p, debug.Stack()} }

// WithStatus gives an error another status than that of its code.
func WithStatus(err error, status int) error { return statusError{err, status} }

// Refusal is an error as a page shows it.
type Refusal struct {
	Status  int
	Error   *errcode.Error
	Details *ErrorDetails // of a query
	Wait    int           // seconds until it can work, or 0
}

// Refuse logs, counts and records an error like those of the API, and says
// how to answer it.
func (v *Visit) Refuse(err error, place string, l i18n.Localizer) Refusal {
	return v.s.refused(v.ctx, err, refusedRequest{v.ID, place, v.From, userAgent(v.r), v.Who, v.attempt}, l)
}

// Stream answers with something that is long and is made while it is sent.
func (v *Visit) Stream(kind string, write func(io.Writer) error) error {
	v.w.Header().Set("Content-Type", kind)
	w, end := v.Begin()
	if err := write(w); err != nil {
		return err
	}
	return end()
}

// Begin starts such an answer, whose headers are set. One that is not ended
// must not look complete.
func (v *Visit) Begin() (w io.Writer, end func() error) {
	v.timer.Stop()
	_ = http.NewResponseController(v.w).SetWriteDeadline(time.Now().Add(v.s.sendWithin))
	h := v.w.Header()
	h.Set("Vary", "Accept-Encoding")
	if !AcceptsGzip(v.r) {
		v.w.WriteHeader(http.StatusOK)
		return v.w, func() error { return nil }
	}
	h.Set("Content-Encoding", "gzip")
	v.w.WriteHeader(http.StatusOK)
	z := fast.Get().(*gzip.Writer)
	z.Reset(v.w)
	return z, func() error {
		err := z.Close()
		fast.Put(z)
		return err
	}
}

// Follow answers with a live stream of a page. join gets what was asked and
// what the caller may see.
func (v *Visit) Follow(c *Caller, text string, join func(*query.Query, access.Scope) (Feed, error)) error {
	var f Feed
	return c.stream(v.w, text, func(q *query.Query, s access.Scope) (leave func(), err error) {
		if f, err = join(q, s); err != nil {
			return nil, err
		}
		return f.Close, nil
	}, func() {
		v.timer.Stop()
		v.Streamed = v.s.o.Clock.Now()
	}, func(st *liveStream) error { return c.feed(st, v.r.Context().Done(), f) })
}

// Send answers with a document of any type, compressed when that helps.
func (v *Visit) Send(status int, kind string, body []byte) error {
	v.timer.Stop()
	_ = http.NewResponseController(v.w).SetWriteDeadline(time.Now().Add(v.s.sendWithin))
	h := v.w.Header()
	h.Set("Content-Type", kind)
	h.Set("Vary", "Accept-Encoding")
	if len(body) < gzipFrom || !AcceptsGzip(v.r) {
		h.Set("Content-Length", strconv.Itoa(len(body)))
		v.w.WriteHeader(status)
		_, err := v.w.Write(body)
		return err
	}
	h.Set("Content-Encoding", "gzip")
	v.w.WriteHeader(status)
	z := fast.Get().(*gzip.Writer)
	defer fast.Put(z)
	z.Reset(v.w)
	if _, err := z.Write(body); err != nil {
		return err
	}
	return z.Close()
}

// SignIn exchanges a token for a session, and returns the text of its
// cookie. Whatever is wrong with the token gives AZ-1400. The session that
// the browser had ends.
func (v *Visit) SignIn(c *Caller, token string, kind session.Kind, zone string) (string, error) {
	result := "refused"
	defer func() {
		v.s.o.Metrics.Counter("collector_ui_sign_ins_total", result).Inc()
		v.s.o.Metrics.Counter("collector_sign_ins_total", methodToken, result).Inc()
	}()
	defer v.took(methodToken)()
	who, ok := v.s.o.Authenticate(strings.TrimSpace(token))
	if !ok {
		if err := v.s.take(v.s.failures, host(v.From)); err != nil {
			result = "rate"
			return "", err
		}
		return "", errcode.New(errcode.SignInRefused)
	}
	if err := v.tokenEnters(kind); err != nil {
		v.Who, v.attempt = who, &accesslog.Object{Method: methodToken}
		return "", err
	}
	c.who = who
	_, text, err := v.s.o.Sessions.Begin(who, kind, v.From, zone, func(session.Session) error {
		return c.record(accesslog.Record{Action: accesslog.SessionBegin, Object: &accesslog.Object{Session: string(kind), Method: methodToken}})
	})
	if err != nil {
		if errcode.Is(err, errcode.SessionLimit) {
			result = "limit"
		}
		return "", err
	}
	result = "ok"
	if v.Session != nil {
		v.end(c, v.Who)
	}
	return text, nil
}

// SignOut ends the session. It ends also when that cannot be recorded.
func (v *Visit) SignOut(c *Caller) { v.end(c, v.Who) }

func (v *Visit) end(c *Caller, who *access.Identity) {
	if !v.s.o.Sessions.End(v.Session.ID) {
		return // whoever ended it left the record
	}
	was := c.who
	c.who = who
	err := c.record(accesslog.Record{Action: accesslog.SessionEnd, Object: &accesslog.Object{Session: string(v.Session.Kind), Reason: string(session.SignOut)}})
	c.who = was
	if err != nil {
		v.s.o.Log.Error("the end of a session was not recorded", "request_id", v.ID, "error", err)
	}
}
