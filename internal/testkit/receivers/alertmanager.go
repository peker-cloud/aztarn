// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package receivers

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

// Posted is an alert as Alertmanager gets it.
type Posted struct {
	Labels, Annotations map[string]string
	StartsAt, EndsAt    time.Time
	GeneratorURL        string
}

// Alertmanager keeps the alerts that were posted by their labels, as the
// documentation of its API says.
type Alertmanager struct {
	*httptest.Server
	Now func() time.Time

	mu     sync.Mutex
	alerts map[string]Posted
	posts  [][]Posted
	header http.Header
	answer func(list []Posted) int
	hold   chan struct{}
}

// NewAlertmanager starts one. secure gives it a certificate.
func NewAlertmanager(now func() time.Time, secure bool) *Alertmanager {
	a := &Alertmanager{Now: now, alerts: map[string]Posted{}}
	if secure {
		a.Server = httptest.NewTLSServer(a)
	} else {
		a.Server = httptest.NewServer(a)
	}
	return a
}

// Answer changes the code that it answers with; nil: 200.
func (a *Alertmanager) Answer(fn func(list []Posted) int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answer = fn
}

// Hold keeps every request without an answer until the function that it
// returns is called.
func (a *Alertmanager) Hold() (release func()) {
	c := make(chan struct{})
	a.mu.Lock()
	a.hold = c
	a.mu.Unlock()
	return sync.OnceFunc(func() {
		a.mu.Lock()
		a.hold = nil
		a.mu.Unlock()
		close(c)
	})
}

// Posts returns the lists that came since the last time.
func (a *Alertmanager) Posts() [][]Posted {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.posts
	a.posts = nil
	return out
}

// Header is that of the last request.
func (a *Alertmanager) Header() http.Header {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.header
}

// Firing lists `alertname object severity` of those that did not end.
func (a *Alertmanager) Firing() (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, x := range a.alerts {
		if x.EndsAt.After(a.Now()) {
			l := x.Labels
			out = append(out, strings.Join(strings.Fields(l["alertname"]+" "+l["trunk"]+" "+l["node"]+" "+l["severity"]), " "))
		}
	}
	slices.Sort(out)
	return out
}

func (a *Alertmanager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var list []Posted
	if r.Method != http.MethodPost || r.URL.Path != "/api/v2/alerts" || r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(b, &list) != nil || list == nil {
		http.Error(w, "not a list of alerts", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	hold := a.hold
	a.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.header = r.Header.Clone()
	a.posts = append(a.posts, list)
	if a.answer != nil {
		if code := a.answer(list); code != http.StatusOK {
			http.Error(w, "no", code)
			return
		}
	}
	for _, x := range list {
		var key strings.Builder
		for _, k := range slices.Sorted(maps.Keys(x.Labels)) {
			key.WriteString(k + "\x00" + x.Labels[k] + "\x00")
		}
		a.alerts[key.String()] = x
	}
}
