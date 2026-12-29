// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/search/saved"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Bounds of a request (data-model.md Bounds).
const (
	maxHeader = 16 << 10
	maxBody   = 64 << 10

	headerWithin = 10 * time.Second
	idleFor      = 2 * time.Minute
	gzipFrom     = 1400 // bytes; less fits in one packet
	burst        = 3    // times the rate
)

// AccessLog is the access record.
type AccessLog interface {
	Write(accesslog.Record) error
	Failure(netip.Addr, accesslog.Record) error
}

// Options configure a Server.
type Options struct {
	Config    func() config.API
	SourceURL string // server.source_url
	// Authenticate finds the identity of a token.
	Authenticate func(token string) (*access.Identity, bool)
	AccessLog    AccessLog
	Clock        clock.Clock
	Metrics      *metrics.Registry
	Event        func(observe.Event)
	Log          *slog.Logger

	// Search has the ranges of a search, for the pages.
	Search func() config.Search
	// What the endpoints show and do. Without a database Searcher and
	// Transactions are nil.
	Searcher     Searcher
	Opener       *search.Opener
	Transactions storage.TransactionReader
	Nodes        nodes.Nodes
	Admin        Administrator
	Collector    Collector
	Live         *live.Hub
	Deep         *deep.Manager // nil without a database
	Saved        *saved.Store
	Definitions  *definitions.Store // trunks and rules
	Suppressions *definitions.Suppressions
	Acknowledged Acknowledgements // nil without a database
	Groups       *search.Groups   // the legs of a whole call
	Quality      *quality.Views   // nil without a database
	Forms        query.Forms      // of the numbers; nil without other ones
	Sessions     *session.Store   // nil without the web interface
	Accounts     *accounts.Store
	SSO          SSO   // nil without providers
	Audit        Audit // both records
	Alerts       *Alerting
	// Collected serves /metrics, for tools that collect them with their
	// token. exists is false without a token; nil is the same.
	Collected func(w http.ResponseWriter, r *http.Request) (exists, ok bool)
	// Current returns who an identity is now: false once it is not valid.
	Current func(access.Ref) (*access.Identity, bool)
}

// Server serves the API on its own listener.
type Server struct {
	o      Options
	routes *routes
	srv    *http.Server
	ln     *listener

	stopped chan struct{} // closed by stop, when the last answer ended
	stop    func()

	cert  *certificate // nil when the API does not encrypt by itself
	pages http.Handler // of every other path; nil without the web interface

	perIdentity, perAddress, failures *rate
	streams                           streams
	tenants                           atomic.Pointer[[]definitions.Tenant] // for which streams began
	opens                             accesslog.Once                       // who has which call open
	evaluating                        chan struct{}                        // one place for each call that is evaluated again

	answerWithin, sendWithin time.Duration

	previews previews

	trials trials // sign-ins at a provider that let nobody in
}

// New returns a server; Listen opens it.
func New(o Options) (*Server, error) { return newServer(o, table(&o)) }

func newServer(o Options, table []endpoint) (*Server, error) {
	r, err := newRoutes(table)
	if err != nil {
		return nil, err
	}
	s := &Server{o: o, routes: r, answerWithin: 30 * time.Second, sendWithin: 2 * time.Minute, streams: streams{open: map[*liveStream]struct{}{}}, evaluating: make(chan struct{}, evaluations)}
	s.stopped = make(chan struct{})
	s.stop = sync.OnceFunc(func() { close(s.stopped) })
	perSecond := func(value func(config.API) int) func() (float64, float64) {
		return func() (float64, float64) {
			n := float64(value(o.Config()))
			return n, n * burst
		}
	}
	s.perIdentity = newRate(o.Clock, perSecond(func(c config.API) int { return c.Rate.PerIdentity }))
	s.perAddress = newRate(o.Clock, perSecond(func(c config.API) int { return c.Rate.PerAddress }))
	s.failures = newRate(o.Clock, func() (float64, float64) {
		n := float64(o.Config().Rate.FailuresPerMinute)
		return n / 60, n
	})
	s.srv = &http.Server{
		Handler: s, ReadHeaderTimeout: headerWithin, IdleTimeout: idleFor, MaxHeaderBytes: maxHeader,
		ErrorLog: slog.NewLogLogger(o.Log.Handler(), slog.LevelDebug),
	}
	if o.Definitions != nil {
		o.Definitions.Watch(s.tenantsChanged)
	}
	return s, nil
}

// Listen binds api.listen. With a certificate it encrypts.
func (s *Server) Listen() error {
	c := s.o.Config()
	if c.TLS.CertFile != "" {
		cert, err := openCertificate(func() (string, string) { t := s.o.Config().TLS; return t.CertFile, t.KeyFile }, s.o.Clock, s.o.Metrics, s.o.Event)
		if err != nil {
			return err
		}
		s.cert = cert
		s.srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: cert.get}
	}
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	s.ln = &listener{Listener: ln, s: s, encrypted: s.cert != nil}
	return nil
}

// Addr returns the bound address.
func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// Status is the API part of the status view, without its tokens.
func (s *Server) Status() *statusview.APIStatus {
	out := &statusview.APIStatus{Listen: s.Addr().String(), Encrypted: s.cert != nil, Connections: int(s.ln.open.Load()), DeepSearches: map[string]int{}}
	s.streams.mu.Lock()
	out.Streams = len(s.streams.open)
	s.streams.mu.Unlock()
	if s.o.Deep != nil {
		for state, n := range s.o.Deep.Counts() {
			out.DeepSearches[string(state)] = n
		}
	}
	if c := s.cert; c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		out.CertificateNotAfter = new(c.notAfter.UTC())
		if c.loadError != nil {
			out.CertificateError = c.loadError.Error()
		}
	}
	return out
}

// CertificateNotice returns the end of validity of the certificate when it is
// close, and whether newer files could not be used.
func (s *Server) CertificateNotice() (notAfter *time.Time, unusable bool) {
	c := s.cert
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.notAfter.Sub(c.clk.Now()) <= certificateNotice {
		notAfter = new(c.notAfter.UTC())
	}
	return notAfter, c.loadError != nil
}

// Close closes the listener and every connection at once.
func (s *Server) Close() {
	defer s.stop()
	_ = s.srv.Close()
	_ = s.ln.Close()
}

// Serve answers until Shutdown, and returns when the last answer ended.
func (s *Server) Serve() error {
	var err error
	if s.cert != nil {
		err = s.srv.ServeTLS(s.ln, "", "")
	} else {
		err = s.srv.Serve(s.ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
		<-s.stopped // at once it only does not accept others
		return nil
	}
	return err
}

// Run looks at the certificate until ctx ends.
func (s *Server) Run(ctx context.Context) {
	if s.cert != nil {
		s.cert.run(ctx)
	}
}

// Reload looks at the certificate now.
func (s *Server) Reload() {
	if s.cert != nil {
		s.cert.look(true)
	}
}

// Shutdown ends the live streams, waits for the requests in progress until ctx ends, and closes
// the rest.
func (s *Server) Shutdown(ctx context.Context) error {
	defer s.stop()
	s.stopStreams()
	err := s.srv.Shutdown(ctx)
	if err != nil {
		_ = s.srv.Close()
	}
	return err
}

// call is a request in progress.
type call struct {
	Caller

	w      http.ResponseWriter
	r      *http.Request
	ep     *endpoint
	vars   map[string]string // of the path
	params url.Values

	status   int       // 0 until the answer begins
	answered time.Time // when a stream began; an answer takes until its end
	timer    *time.Timer
	compress *gzip.Writer
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/metrics" && r.Method == http.MethodGet && s.o.Collected != nil && s.collected(w, r) {
		return
	}
	if s.pages != nil && !strings.HasPrefix(r.URL.Path, "/api/") {
		s.pages.ServeHTTP(w, r)
		return
	}
	began := s.o.Clock.Now()
	ctx, timer, cancel := s.bound(w, r)
	defer cancel(nil)
	defer timer.Stop()
	c := &call{Caller: Caller{s: s, ctx: ctx, id: requestID(began), client: userAgent(r), place: "other"}, w: w, r: r, timer: timer}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("X-Request-Id", c.id)

	err := c.run()
	cut := false
	switch {
	case err == nil:
	case r.Context().Err() != nil:
		c.status = 499 // the requester left
	case c.status != 0: // the end of the answer cannot be sent
		cut = true
		s.o.Log.Error("an answer of the API was cut", "request_id", c.id, "endpoint", c.place, "error", err)
	default:
		c.refuse(err)
	}
	if err := c.end(cut); err != nil && !cut {
		cut = true
	}
	if c.answered.IsZero() {
		c.answered = s.o.Clock.Now()
	}
	s.o.Metrics.Counter("collector_api_requests_total", c.place, strconv.Itoa(c.status)).Inc()
	s.o.Metrics.Histogram("collector_api_request_seconds", c.place).Observe(c.answered.Sub(began).Seconds())
	if cut {
		panic(http.ErrAbortHandler) // so that the client does not take it for a whole answer
	}
}

// collected answers /metrics, and is false when it is not offered.
func (s *Server) collected(w http.ResponseWriter, r *http.Request) bool {
	from, plain := client(r, s.o.Config().TrustedProxies)
	refuse := func(status int) bool {
		http.Error(w, http.StatusText(status), status)
		return true
	}
	if plain != nil {
		return false // the page that follows says why
	}
	if s.perAddress.take(host(from)) > 0 {
		return refuse(http.StatusTooManyRequests)
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.sendWithin))
	exists, ok := s.o.Collected(w, r)
	if exists && !ok {
		if s.failures.take(host(from)) > 0 {
			return refuse(http.StatusTooManyRequests)
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		return refuse(http.StatusUnauthorized)
	}
	return exists
}

// run answers a request, or returns why it was not.
func (c *call) run() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = &panicError{p, debug.Stack()}
		}
	}()
	cfg := c.s.o.Config()
	from, plain := client(c.r, cfg.TrustedProxies)
	c.from = from
	if plain != nil {
		return plain
	}
	ep, vars, allow := c.s.routes.find(c.r.Method, c.r.URL.EscapedPath())
	if c.ep, c.vars = ep, vars; ep != nil {
		c.place, c.records = ep.path, ep.records
	}
	if ep == nil || !ep.rule.Public {
		if err := c.authenticate(); err != nil {
			return err
		}
	}
	if err := c.s.take(c.s.perAddress, host(from)); err != nil {
		return err
	}
	if ep == nil {
		if len(allow) == 0 {
			return errcode.New(errcode.APINotFound)
		}
		slices.Sort(allow)
		c.w.Header().Set("Allow", strings.Join(allow, ", "))
		return statusError{invalid("the method " + clip(c.r.Method) + " is not accepted here"), http.StatusMethodNotAllowed}
	}
	if c.scope, err = access.Decide(c.who, ep.rule); err != nil {
		return err
	}
	c.who, c.scope = c.s.within(c.who, c.scope)
	if c.params, err = ep.query(c.r.URL.RawQuery); err != nil {
		return err
	}
	if c.r.ContentLength > c.ep.largest() {
		return tooLarge(c.ep.largest())
	}
	if ep.body == nil && c.r.ContentLength != 0 {
		return invalid("no body is accepted here")
	}
	return ep.serve(c)
}

// authenticate finds the identity of the request and applies its rate. The
// token or session is looked at before the limit of failures, so that the
// failures of others behind the same address do not lock it out. A request
// with a token in its header has no session.
func (c *call) authenticate() error {
	token := ""
	h := c.r.Header.Values("Authorization")
	if len(h) == 0 {
		site := SameSite(c.r)
		by := c.r.Header.Get(HeaderPassive) != "" || c.ep != nil && len(c.ep.events) > 0
		// Who is still signing in has nobody's rights yet.
		if x, who := c.s.identify(c.r, !by && site == nil); who != nil && x.Kind != session.Setup {
			c.who, c.session = who, x.ID
			if site != nil {
				return site
			}
			if x.Kind == session.Monitoring {
				return errcode.New(errcode.NotForMonitoring)
			}
			return c.s.take(c.s.perIdentity, rateKey(who))
		}
	}
	if len(h) == 1 {
		if scheme, rest, ok := strings.Cut(h[0], " "); ok && strings.EqualFold(scheme, "Bearer") {
			token = strings.TrimSpace(rest)
		}
	}
	who, ok := c.s.o.Authenticate(token)
	if !ok {
		if err := c.s.take(c.s.failures, host(c.from)); err != nil {
			return err
		}
		return errcode.New(errcode.APIUnauthenticated)
	}
	c.who = who
	return c.s.take(c.s.perIdentity, rateKey(who))
}

func (s *Server) take(r *rate, key string) error {
	if wait := r.take(key); wait > 0 {
		return waitError{errcode.New(errcode.APIRateLimit), wait}
	}
	return nil
}

// largest is the largest body that is read.
func (e *endpoint) largest() int64 { return cmp.Or(e.most, maxBody) }

func tooLarge(most int64) error {
	return statusError{invalid("the body is larger than " + strconv.FormatInt(most>>10, 10) + " KiB"), http.StatusRequestEntityTooLarge}
}

// refuse answers with an error.
func (c *call) refuse(err error) {
	l := i18n.For(i18n.Fallback)
	x := c.s.refused(c.ctx, err, refusedRequest{c.id, c.place, c.from, c.client, c.who, nil}, l)
	h := c.w.Header()
	if x.Status == http.StatusUnauthorized {
		h.Set("WWW-Authenticate", "Bearer")
	}
	if x.Wait > 0 {
		h.Set("Retry-After", strconv.Itoa(x.Wait))
	}
	c.status = 0
	c.timer.Stop()
	_ = c.write(x.Status, &Error{ErrorBody{Code: x.Error.Code.ID(), Message: strings.TrimPrefix(x.Error.Localized(l), x.Error.Code.ID()+": "), RequestID: c.id, Details: x.Details, Values: valueErrors(err, l)}})
}

func (c *call) isJSON() error {
	if t, _, err := mime.ParseMediaType(c.r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		return invalid("the body must be application/json")
	}
	return nil
}

// bytes reads the body as it is.
func (c *call) bytes() ([]byte, error) {
	if err := c.isJSON(); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, c.ep.largest()))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, tooLarge(c.ep.largest())
	}
	if err != nil {
		return nil, invalid("the body did not arrive whole")
	}
	_ = http.NewResponseController(c.w).SetReadDeadline(time.Time{})
	return b, nil
}

// body reads the JSON object of the request into v.
func (c *call) body(v any) error {
	if err := c.isJSON(); err != nil {
		return err
	}
	d := json.NewDecoder(http.MaxBytesReader(c.w, c.r.Body, c.ep.largest()))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		if _, err = d.Token(); errors.Is(err, io.EOF) {
			// The deadline of the body would end a long answer too.
			_ = http.NewResponseController(c.w).SetReadDeadline(time.Time{})
			return nil
		} else if err == nil {
			return invalid("the body has more than one JSON value")
		}
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return tooLarge(c.ep.largest())
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return invalid("unknown field " + clip(name))
	}
	if t, ok := errors.AsType[*time.ParseError](err); ok {
		return invalid(clip(t.Value) + " is not a time such as 2006-01-02T15:04:05Z")
	}
	if t, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return invalid("the field " + clip(t.Field) + " has a value of another type")
	}
	return invalid("the body is not valid JSON")
}

// answer sends v.
func (c *call) answer(status int, v any) error {
	if err := context.Cause(c.ctx); err != nil {
		return err
	}
	return c.write(status, v)
}

// reply sends what a function returned, or its error.
func reply(c *call, status int) func(any, error) error {
	return func(v any, err error) error {
		if err != nil {
			return err
		}
		return c.answer(status, v)
	}
}

func (c *call) write(status int, v any) error {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return err
	}
	if b.Len() < gzipFrom {
		c.w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	}
	w := c.open(status, b.Len() >= gzipFrom)
	_, err := w.Write(b.Bytes())
	return err
}

// begin starts an answer in JSON that is written in parts. From here on an
// error can only cut it.
func (c *call) begin(status int) (io.Writer, error) {
	if err := context.Cause(c.ctx); err != nil {
		return nil, err
	}
	return c.open(status, true), nil
}

// fast are writers for reuse: a new one takes more than 1 MB.
var fast = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return w
}}

func (c *call) open(status int, long bool) io.Writer {
	c.timer.Stop()
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Now().Add(c.s.sendWithin))
	h := c.w.Header()
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json; charset=utf-8")
	}
	h.Set("Vary", "Accept-Encoding")
	c.status = status
	if !long || !AcceptsGzip(c.r) {
		c.w.WriteHeader(status)
		return c.w
	}
	h.Set("Content-Encoding", "gzip")
	c.w.WriteHeader(status)
	c.compress = fast.Get().(*gzip.Writer)
	c.compress.Reset(c.w)
	return c.compress
}

// end finishes the answer. One that was cut must not look complete.
func (c *call) end(cut bool) (err error) {
	if c.compress == nil {
		return nil
	}
	if !cut {
		err = c.compress.Close()
	}
	c.compress.Reset(io.Discard)
	fast.Put(c.compress)
	c.compress = nil
	return err
}

// AcceptsGzip tells whether the requester reads compressed answers.
func AcceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		name, weight, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q, ok := strings.CutPrefix(strings.ReplaceAll(weight, " ", ""), "q=")
		if v, err := strconv.ParseFloat(q, 64); !ok || err == nil && v > 0 {
			return true
		}
	}
	return false
}

type panicError struct {
	value any
	stack []byte
}

func (p *panicError) Error() string {
	if err, ok := p.value.(error); ok {
		return "panic: " + err.Error()
	}
	return "panic"
}

var idText = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// requestID returns a unique text that sorts by time.
func requestID(at time.Time) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:], uint64(at.UnixMilli())<<16)
	_, _ = rand.Read(b[6:])
	return idText.EncodeToString(b[:])
}
