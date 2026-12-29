// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package receivers

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Request is what a webhook got.
type Request struct {
	Header http.Header
	Body   []byte
	// Signed: one of its signatures is that of the secret, and the time is
	// near.
	Signed bool
}

// Webhook is a receiver as its documentation asks for one: it verifies the
// signature by itself, and not with the code that signs.
type Webhook struct {
	*httptest.Server
	Now    func() time.Time // of the collector
	secret string

	mu     sync.Mutex
	got    []Request
	answer http.HandlerFunc
}

// NewWebhook starts one. secure gives it a certificate.
func NewWebhook(secret string, secure bool) *Webhook {
	w := &Webhook{secret: secret, Now: time.Now}
	if secure {
		w.Server = httptest.NewTLSServer(w)
	} else {
		w.Server = httptest.NewServer(w)
	}
	return w
}

// Answer changes what it answers; nil: 204.
func (w *Webhook) Answer(fn http.HandlerFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answer = fn
}

// Got returns the requests since the last time.
func (w *Webhook) Got() []Request {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.got
	w.got = nil
	return out
}

func (w *Webhook) signed(r *http.Request, body []byte) bool {
	stamp := r.Header.Get("Aztarn-Timestamp")
	at, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || w.Now().Sub(time.Unix(at, 0)).Abs() > 5*time.Minute {
		return false
	}
	h := hmac.New(sha256.New, []byte(w.secret))
	io.WriteString(h, stamp+".")
	h.Write(body)
	want := []byte("v1=" + hex.EncodeToString(h.Sum(nil)))
	for s := range strings.SplitSeq(r.Header.Get("Aztarn-Signature"), ",") {
		if hmac.Equal([]byte(s), want) {
			return true
		}
	}
	return false
}

func (w *Webhook) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	w.mu.Lock()
	w.got = append(w.got, Request{r.Header.Clone(), body, w.signed(r, body)})
	answer := w.answer
	w.mu.Unlock()
	if answer != nil {
		answer(rw, r)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}
