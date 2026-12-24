// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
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
	"math"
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
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/search/saved"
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
	// Token returns who a token is now: false once it is not valid.
	Token func(id string) (*access.Identity, bool)
}

// Server serves the API on its own listener.
type Server struct {
	o      Options
	routes *routes
	srv    *http.Server
	ln     *listener
	cert   *certificate // nil when the API does not encrypt by itself

	perIdentity, perAddress, failures *rate
	streams                           streams

	answerWithin, sendWithin time.Duration
}

// New returns a server; Listen opens it.
func New(o Options) (*Server, error) { return newServer(o, table(&o)) }

func newServer(o Options, table []endpoint) (*Server, error) {
	r, err := newRoutes(table)
	if err != nil {
		return nil, err
	}
	s := &Server{o: o, routes: r, answerWithin: 30 * time.Second, sendWithin: 2 * time.Minute, streams: streams{open: map[*liveStream]struct{}{}}}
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

// Close closes the listener and every connection at once.
func (s *Server) Close() {
	_ = s.srv.Close()
	_ = s.ln.Close()
}

// Serve answers until Shutdown.
func (s *Server) Serve() error {
	var err error
	if s.cert != nil {
		err = s.srv.ServeTLS(s.ln, "", "")
	} else {
		err = s.srv.Serve(s.ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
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
	s.stopStreams()
	err := s.srv.Shutdown(ctx)
	if err != nil {
		_ = s.srv.Close()
	}
	return err
}

// call is a request in progress.
type call struct {
	s      *Server
	w      http.ResponseWriter
	r      *http.Request
	ctx    context.Context
	id     string
	from   netip.Addr
	ep     *endpoint
	vars   map[string]string // of the path
	params url.Values
	who    *access.Identity // nil for a public endpoint
	scope  access.Scope

	status   int       // 0 until the answer begins
	answered time.Time // when a stream began; an answer takes until its end
	timer    *time.Timer
	compress *gzip.Writer
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	began := s.o.Clock.Now()
	control := http.NewResponseController(w)
	if r.ContentLength != 0 {
		_ = control.SetReadDeadline(time.Now().Add(s.answerWithin))
	}
	_ = control.SetWriteDeadline(time.Now().Add(s.answerWithin + s.sendWithin))
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	c := &call{s: s, w: w, r: r, ctx: ctx, id: requestID(began)}
	c.timer = time.AfterFunc(s.answerWithin, func() { cancel(context.DeadlineExceeded) })
	defer c.timer.Stop()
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
		s.o.Log.Error("an answer of the API was cut", "request_id", c.id, "endpoint", c.name(), "error", err)
	default:
		c.refuse(err)
	}
	if err := c.end(cut); err != nil && !cut {
		cut = true
	}
	if c.answered.IsZero() {
		c.answered = s.o.Clock.Now()
	}
	s.o.Metrics.Counter("collector_api_requests_total", c.name(), strconv.Itoa(c.status)).Inc()
	s.o.Metrics.Histogram("collector_api_request_seconds", c.name()).Observe(c.answered.Sub(began).Seconds())
	if cut {
		panic(http.ErrAbortHandler) // so that the client does not take it for a whole answer
	}
}

// name is the endpoint in metrics and logs, never the address of a request.
func (c *call) name() string {
	if c.ep == nil {
		return "other"
	}
	return c.ep.path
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
	c.ep, c.vars = ep, vars
	if ep == nil || !ep.rule.Public {
		if err := c.authenticate(); err != nil {
			return err
		}
	}
	if err := c.limit(c.s.perAddress, host(from)); err != nil {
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
	if c.params, err = ep.query(c.r.URL.RawQuery); err != nil {
		return err
	}
	if c.r.ContentLength > maxBody {
		return tooLarge()
	}
	if ep.body == nil && c.r.ContentLength != 0 {
		return invalid("no body is accepted here")
	}
	return ep.serve(c)
}

// authenticate finds the identity of the request and applies its rate. The
// token is looked at before the limit of failures, so that the failures of
// others behind the same address do not lock it out.
func (c *call) authenticate() error {
	token := ""
	if h := c.r.Header.Values("Authorization"); len(h) == 1 {
		if scheme, rest, ok := strings.Cut(h[0], " "); ok && strings.EqualFold(scheme, "Bearer") {
			token = strings.TrimSpace(rest)
		}
	}
	who, ok := c.s.o.Authenticate(token)
	if !ok {
		if err := c.limit(c.s.failures, host(c.from)); err != nil {
			return err
		}
		return errcode.New(errcode.APIUnauthenticated)
	}
	c.who = who
	return c.limit(c.s.perIdentity, string(who.Kind)+"/"+who.ID)
}

func (c *call) limit(r *rate, key string) error {
	wait := r.take(key)
	if wait <= 0 {
		return nil
	}
	c.w.Header().Set("Retry-After", strconv.Itoa(max(int(math.Ceil(wait.Seconds())), 1)))
	return errcode.New(errcode.APIRateLimit)
}

func tooLarge() error {
	return statusError{invalid("the body is larger than 64 KiB"), http.StatusRequestEntityTooLarge}
}

// refuse answers with an error.
func (c *call) refuse(err error) {
	if cause := context.Cause(c.ctx); cause != nil && errors.Is(err, context.Canceled) {
		err = cause // 30 s passed
	}
	status, body, internal := describe(err, c.id)
	if internal {
		attrs := []any{"request_id", c.id, "endpoint", c.name(), "error", err}
		if p, ok := errors.AsType[*panicError](err); ok {
			attrs = append(attrs, "stack", string(p.stack))
		}
		c.s.o.Log.Error("a request to the API failed", attrs...)
	}
	h := c.w.Header()
	code := codeOf(err)
	if reason := refusal(status, code); reason != "" {
		c.s.o.Metrics.Counter("collector_api_refused_total", reason).Inc()
	}
	switch status {
	case http.StatusUnauthorized:
		h.Set("WWW-Authenticate", "Bearer")
		fallthrough
	case http.StatusForbidden:
		// It is refused whether or not it can be recorded.
		_ = c.s.o.AccessLog.Failure(c.from, accesslog.Record{ID: c.id, Who: accesslog.WhoIs(c.who), Code: code.ID()})
	case http.StatusServiceUnavailable, http.StatusTooManyRequests:
		if h.Get("Retry-After") == "" {
			h.Set("Retry-After", "2")
		}
	}
	c.status = 0
	c.timer.Stop()
	_ = c.write(status, &body)
}

// record writes what the request did, before its answer. Without the
// record there is no answer.
func (c *call) record(r accesslog.Record) error {
	if !slices.Contains(c.ep.records, r.Action) {
		return errors.New("api: " + c.name() + " does not declare the record " + string(r.Action))
	}
	r.ID, r.Who = c.id, accesslog.WhoIs(c.who)
	if c.from.IsValid() {
		r.From = c.from.String()
	}
	if r.Result == "" {
		r.Result = accesslog.OK
	}
	return c.s.o.AccessLog.Write(r)
}

// body reads the JSON object of the request into v.
func (c *call) body(v any) error {
	if t, _, err := mime.ParseMediaType(c.r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		return invalid("the body must be application/json")
	}
	d := json.NewDecoder(http.MaxBytesReader(c.w, c.r.Body, maxBody))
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
		return tooLarge()
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return invalid("unknown field " + clip(name))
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
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Vary", "Accept-Encoding")
	c.status = status
	if !long || !acceptsGzip(c.r.Header.Values("Accept-Encoding")) {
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

func acceptsGzip(headers []string) bool {
	for _, part := range strings.Split(strings.Join(headers, ","), ",") {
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
