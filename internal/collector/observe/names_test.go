// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

const token = "0123456789abcdef0123456789abcdef"

func named(t *testing.T) *Server {
	t.Helper()
	reg := metrics.New()
	reg.Counter("collector_alert_deliveries_total", "noc", "delivered").Inc()
	c := metrics.NewCalls(reg, 25000, nil)
	c.Started(nil, &metrics.CallPlace{Node: "edge-a", TrunkIn: "carrier-a", Tenant: "acme"})
	s := NewServer(reg, nil)
	s.SetPage(&metrics.Page{Registry: reg, Calls: c})
	return s
}

// Requirements: 009/FR-009
func TestWhoSeesNames(t *testing.T) {
	s := named(t)
	var log bytes.Buffer
	s.Log = slog.New(slog.NewTextHandler(&log, nil))
	ask := func(from string, headers ...string) (names bool) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		r.RemoteAddr = from
		for i := 0; i < len(headers); i += 2 {
			r.Header.Add(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		b := w.Body.String()
		if w.Code != 200 || !strings.Contains(b, "aztarn_calls_attempts_total 1\n") {
			t.Errorf("%s %v: %d", from, headers, w.Code)
		}
		n := 0
		for _, x := range []string{"carrier-a", "acme", "noc"} {
			n += min(strings.Count(b, x), 1)
		}
		if n != 0 && n != 3 {
			t.Errorf("%s %v: some of the names", from, headers)
		}
		return n > 0
	}
	const here, there = "127.0.0.1:4000", "192.0.2.7:4000"
	right, wrong := []string{"Authorization", "Bearer " + token}, []string{"Authorization", "Bearer " + token + "0"}
	for _, x := range []struct {
		who, token string
		want       [6]bool // here, there, there right, there wrong, here right, IPv6 here
	}{
		{NamesLocal, "", [6]bool{true, false, false, false, true, true}},
		{NamesLocal, token, [6]bool{true, false, true, false, true, true}},
		{NamesToken, token, [6]bool{false, false, true, false, true, false}},
		{NamesOff, token, [6]bool{}},
	} {
		s.SetNames(Names{x.who, x.token})
		got := [6]bool{ask(here), ask(there), ask(there, right...), ask(there, wrong...), ask(here, right...), ask("[::1]:4000")}
		if got != x.want {
			t.Errorf("%s, token %t: %v", x.who, x.token != "", got)
		}
	}
	if !s.PlainToken() || strings.Count(log.String(), "without encryption") != 1 || strings.Contains(log.String(), token) {
		t.Errorf("notice of a token without encryption: %s", &log)
	}
	s.SetNames(Names{NamesLocal, token})
	for _, h := range proxied {
		if ask(here, h, "192.0.2.7") {
			t.Errorf("%s comes from a proxy", h)
		}
	}
	for _, h := range []string{"", "Bearer", "Bearer ", "Basic " + token, token} {
		if ask(there, "Authorization", h) {
			t.Errorf("%q", h)
		}
	}
	if ask(there, "Authorization", "Bearer "+token, "Authorization", "Bearer "+token) {
		t.Error("two headers")
	}
}

// Requirements: 009/FR-009
func TestEncryptedMetrics(t *testing.T) {
	s := named(t)
	ask := func(auth string) (exists, ok bool, body string) {
		r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		r.RemoteAddr = "127.0.0.1:4000"
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		exists, ok = s.ServeEncrypted(w, r)
		return exists, ok, w.Body.String()
	}
	s.SetNames(Names{NamesLocal, ""})
	if exists, _, _ := ask("Bearer "); exists {
		t.Error("without a token there is nothing")
	}
	s.SetNames(Names{NamesLocal, token})
	if exists, ok, body := ask(""); !exists || ok || body != "" {
		t.Errorf("without presenting it: %t %t %q", exists, ok, body)
	}
	if _, ok, body := ask("Bearer " + token); !ok || !strings.Contains(body, "carrier-a") {
		t.Error("with it")
	}
	s.SetNames(Names{NamesOff, token})
	if _, ok, body := ask("Bearer " + token); !ok || strings.Contains(body, "carrier-a") {
		t.Error("no names for anybody")
	}
	if s.PlainToken() {
		t.Error("it was encrypted")
	}
}
