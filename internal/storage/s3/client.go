// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package s3 is the small S3 client of the archive (spec 003 R-17): it
// stores objects, in parts when they are large, and reads them. It never
// lists or deletes any.
package s3

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/peker-cloud/aztarn/internal/clock"
)

const (
	// Tries is how often a request is sent before its error is final.
	Tries = 5
	// tryTimeout ends a request without an answer: it is enough for a part
	// at 0.5 Mbit/s. While an object is read it starts again with each piece.
	tryTimeout = 5 * time.Minute
	maxBackoff = 30 * time.Second
	maxAnswer  = 1 << 20
	maxMessage = 300
)

// Config describes a bucket.
type Config struct {
	Endpoint  string // scheme, host and port
	Region    string // us-east-1 when empty
	Bucket    string
	PathStyle bool // the bucket is in the path and not in the host name
	Credentials
	Tags  map[string]string // of every object
	Clock clock.Clock
	// Backoff is the pause before the second try, which doubles with each
	// one; a second when 0.
	Backoff time.Duration
	// Transport replaces the default one in tests.
	Transport http.RoundTripper
}

// Client sends requests to one bucket. It is safe for concurrent use.
type Client struct {
	c    Config
	base *url.URL
	http *http.Client
}

// New returns a client. It sends nothing.
func New(c Config) (*Client, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" || c.Bucket == "" {
		return nil, errors.New("s3: the endpoint or the bucket is missing") // not the value: it could hold credentials
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Clock == nil {
		c.Clock = clock.Real()
	}
	if c.Backoff <= 0 {
		c.Backoff = time.Second
	}
	base := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}
	if c.PathStyle {
		base.Path = "/" + c.Bucket + "/"
	} else {
		base.Host = c.Bucket + "." + base.Host
	}
	return &Client{c: c, base: base, http: &http.Client{
		Transport: c.Transport,
		// A signature is for one host. The answer tells what is wrong.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Error is a request that did not succeed. It never holds a credential.
type Error struct {
	Op, Key string
	Status  int    // 0 without an answer
	Code    string // of the service, such as AccessDenied
	Message string
	Err     error
}

func (e *Error) Error() string {
	s := "s3: " + e.Op + " " + e.Key + ": "
	if e.Err != nil {
		return s + e.Err.Error()
	}
	s += fmt.Sprintf("status %d", e.Status)
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// Refused tells that the service answered and will not accept the same
// request later.
func (e *Error) Refused() bool { return e.Status != 0 && !e.temporary() }

func (e *Error) temporary() bool {
	switch e.Code {
	case "SlowDown", "RequestTimeout", "InternalError", "ServiceUnavailable", "Throttling", "XAmzContentSHA256Mismatch", "BadDigest":
		return true
	}
	return e.Status == 0 || e.Status >= 500 || e.Status == http.StatusRequestTimeout || e.Status == http.StatusTooManyRequests
}

// errChecksum tells that the service stored something else.
var (
	errChecksum = errors.New("the checksum in the answer is not that of the data")
	errTimeout  = errors.New("no answer within " + tryTimeout.String())
)

// request is one operation. body is sent again with every try.
type request struct {
	op, method, key string
	query           url.Values
	header          http.Header
	body            []byte
}

func (c *Client) url(key string, q url.Values) *url.URL {
	u := *c.base
	u.Path += key
	u.RawPath = escape(u.Path, false)
	u.RawQuery = query(q)
	return &u
}

// do sends a request until it succeeds, and returns the answer with its body
// unread. cancel ends the request; the caller calls it after the body.
func (c *Client) do(ctx context.Context, r request) (resp *http.Response, cancel context.CancelFunc, err error) {
	pause := c.c.Backoff
	for try := 1; ; try++ {
		resp, cancel, err = c.send(ctx, r)
		if err == nil {
			return resp, cancel, nil
		}
		if e, ok := errors.AsType[*Error](err); try == Tries || ok && !e.temporary() || ctx.Err() != nil {
			return nil, nil, err
		}
		t := c.c.Clock.NewTimer(pause/2 + rand.N(pause))
		select {
		case <-t.C():
		case <-ctx.Done():
			t.Stop()
			return nil, nil, err
		}
		pause = min(2*pause, maxBackoff)
	}
}

func (c *Client) send(ctx context.Context, r request) (_ *http.Response, _ context.CancelFunc, err error) {
	ctx, stop := context.WithCancelCause(ctx)
	limit := c.c.Clock.AfterFunc(tryTimeout, func() { stop(errTimeout) })
	cancel := func() { limit.Stop(); stop(nil) }
	defer func() {
		if err != nil {
			cancel()
		}
	}()
	fail := func(err error) error {
		if u, ok := errors.AsType[*url.Error](err); ok {
			err = u.Err
		}
		if context.Cause(ctx) == errTimeout {
			err = errTimeout
		}
		return &Error{Op: r.op, Key: r.key, Err: err}
	}
	u := c.url(r.key, r.query)
	req, err := http.NewRequestWithContext(ctx, r.method, u.String(), bytes.NewReader(r.body))
	if err != nil {
		return nil, nil, fail(err)
	}
	req.URL = u
	for k, v := range r.header {
		req.Header[k] = v
	}
	hash := hexSum(r.body)
	sign(req, c.c.Credentials, c.c.Region, hash, c.c.Clock.Now())
	req.Header.Set("User-Agent", "aztarn")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fail(err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer)) // the status is the error
		return nil, nil, c.answered(r, resp.StatusCode, b)
	}
	if got := resp.Header.Get("X-Amz-Checksum-Sha256"); got != "" && r.method == http.MethodPut {
		want, _ := hex.DecodeString(hash)
		if got != base64.StdEncoding.EncodeToString(want) {
			_ = resp.Body.Close()
			return nil, nil, fail(errChecksum)
		}
	}
	if r.method == http.MethodGet {
		resp.Body = &object{ReadCloser: resp.Body, limit: limit, ctx: ctx}
	}
	return resp, cancel, nil
}

// answered makes the error of an answer. Only the code and the message are
// taken: others repeat parts of the request.
func (c *Client) answered(r request, status int, body []byte) *Error {
	var x struct {
		Code    string
		Message string
	}
	_ = xml.Unmarshal(body, &x) // a proxy may answer something else
	return &Error{Op: r.op, Key: r.key, Status: status, Code: c.clean(x.Code), Message: c.clean(x.Message)}
}

func (c *Client) clean(s string) string {
	for _, secret := range []string{c.c.SecretKey, c.c.AccessKey} {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "…")
		}
	}
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxMessage {
		s = string(r[:maxMessage])
	}
	return s
}

// call sends a request and reads its whole answer.
func (c *Client) call(ctx context.Context, r request) (http.Header, []byte, error) {
	resp, cancel, err := c.do(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	defer cancel()
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, nil, &Error{Op: r.op, Key: r.key, Err: err}
	}
	return resp.Header, b, nil
}

// object returns the headers that describe a new object.
func (c *Client) object(contentType string) http.Header {
	h := http.Header{"Content-Type": {contentType}}
	if len(c.c.Tags) > 0 {
		tags := url.Values{}
		for k, v := range c.c.Tags {
			tags.Set(k, v)
		}
		h.Set("X-Amz-Tagging", query(tags))
	}
	return h
}

// Put stores an object.
func (c *Client) Put(ctx context.Context, key string, body []byte, contentType string) error {
	_, _, err := c.call(ctx, request{op: "PutObject", method: http.MethodPut, key: key, header: c.object(contentType), body: body})
	return err
}

// Get opens an object. size is -1 when the service does not tell it. A read
// that fails is not tried again.
func (c *Client) Get(ctx context.Context, key string) (body io.ReadCloser, size int64, err error) {
	resp, cancel, err := c.do(ctx, request{op: "GetObject", method: http.MethodGet, key: key})
	if err != nil {
		return nil, 0, err
	}
	return &opened{ReadCloser: resp.Body, cancel: cancel}, resp.ContentLength, nil
}

// object starts the time limit again with each read.
type object struct {
	io.ReadCloser
	limit clock.Timer
	ctx   context.Context
}

func (o *object) Read(b []byte) (int, error) {
	n, err := o.ReadCloser.Read(b)
	if n > 0 {
		o.limit.Reset(tryTimeout)
	}
	if err != nil && !errors.Is(err, io.EOF) && context.Cause(o.ctx) == errTimeout {
		err = errTimeout
	}
	return n, err
}

type opened struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (o *opened) Close() error {
	defer o.cancel()
	return o.ReadCloser.Close()
}
