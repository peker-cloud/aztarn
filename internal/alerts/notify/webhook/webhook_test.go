// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webhook

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

const secret = "a secret of test with 32 characters or more"

var at = time.Date(2026, 1, 5, 10, 5, 0, 0, time.UTC)

func oneWay() alerts.Notice {
	return alerts.Notice{Change: 1, Event: alerts.EventStarted, Alert: alerts.Alert{
		ID: "0190", Rule: "a1b2c3d4e5f60718", RuleName: "One-way media by trunk", Type: "metric", Metric: "one_way", Object: alerts.Object{Kind: "trunk", Name: "carrier-a"},
		Threshold: new(3.0), Unit: "%", Direction: "above", Window: 300, Basis: "ended", State: alerts.StateFiring, Severity: "warning", StartedAt: at,
		Last: &alerts.Value{Value: 4.8, Unit: "%", Calls: 125, Matching: 6}, Link: alerts.Link{Kind: alerts.LinkSearch, Query: "trunk:carrier-a", From: at.Add(-time.Hour), To: at},
	}}
}

func sender(t *testing.T, r *receivers.Webhook, change ...func(*Options)) *Sender {
	o := Options{URL: r.URL + "/hook/its-token", Secrets: []string{secret}, Texts: notify.NewTexts("en"), Public: "https://aztarn.example.com", Now: time.Now}
	if r.Certificate() != nil {
		o.Roots = x509.NewCertPool()
		o.Roots.AddCert(r.Certificate())
	}
	for _, f := range change {
		f(&o)
	}
	s := New(o)
	t.Cleanup(s.Close)
	return s
}

func message(list ...alerts.Notice) *notify.Message {
	return &notify.Message{ID: "5f0c", Kind: notify.KindAlerts, At: at, Notices: list}
}

// The document is that of the contract, field by field.
//
// Requirements: 009/FR-007, 009/FR-020
func TestDocument(t *testing.T) {
	r := receivers.NewWebhook(secret, true)
	defer r.Close()
	s := sender(t, r)
	ended := oneWay()
	ended.Change, ended.Event = 3, alerts.EventEnded
	ended.Alert.EndedAt, ended.Alert.EndReason, ended.Alert.Note, ended.Alert.Object.Tenant = new(at.Add(time.Hour)), alerts.EndRecovered, "Call the carrier", "customer-a"
	state := alerts.Notice{Change: 1, Event: alerts.EventStarted, Alert: alerts.Alert{
		ID: "x", Rule: "r", RuleName: "Disk", Type: "disk_space", Object: alerts.Object{Kind: "system"}, Threshold: new(15.0), Unit: "%", Direction: "below", Basis: "state", Severity: "warning", StartedAt: at,
		Last: &alerts.Value{Value: 9.5, Unit: "%"}, Link: alerts.Link{Kind: alerts.LinkState},
	}}
	if err := s.Send(t.Context(), message(oneWay(), ended, state)); err != nil {
		t.Fatal(err)
	}
	got := r.Got()
	if len(got) != 1 || !got[0].Signed || got[0].Header.Get("Content-Type") != "application/json" || got[0].Header.Get("User-Agent") != "Aztarn" || got[0].Header.Get(HeaderID) != "5f0c" {
		t.Fatalf("%+v", got)
	}
	const rule = `"rule":{"id":"a1b2c3d4e5f60718","name":"One-way media by trunk","type":"metric","note":`
	const measured = `"metric":"one_way","value":4.8,"unit":"%","threshold":3,"direction":"above","calls":125,"matching":6,"basis":"ended","window_s":300,"started_at":"2026-01-05T10:05:00Z",`
	const last = `"summary":"One-way media 4.8% (threshold 3%) on trunk carrier-a, 6 of 125 calls in 5 min","url":"https://aztarn.example.com/search?from=2026-01-05T09%3A05%3A00Z&q=trunk%3Acarrier-a&to=2026-01-05T10%3A05%3A00Z"}`
	want := `{"format":1,"id":"5f0c","kind":"alerts","installation":"https://aztarn.example.com","alerts":[` +
		`{"id":"0190","change":1,"event":"started","severity":"warning",` + rule + `null},"object":{"kind":"trunk","name":"carrier-a","tenant":null},` + measured + `"ended_at":null,"end_reason":null,` + last + `,` +
		`{"id":"0190","change":3,"event":"ended","severity":"warning",` + rule + `"Call the carrier"},"object":{"kind":"trunk","name":"carrier-a","tenant":"customer-a"},` + measured + `"ended_at":"2026-01-05T11:05:00Z","end_reason":"recovered",` + last + `,` +
		`{"id":"x","change":1,"event":"started","severity":"warning","rule":{"id":"r","name":"Disk","type":"disk_space","note":null},"object":{"kind":"system","name":null,"tenant":null},"metric":null,"value":9.5,"unit":"%","threshold":15,"direction":"below","basis":"state","window_s":null,"started_at":"2026-01-05T10:05:00Z","ended_at":null,"end_reason":null,"summary":"Free disk space is 9.5% (threshold 15%)","url":"https://aztarn.example.com/system"}]}`
	body := strings.NewReplacer(`\u0026`, "&").Replace(string(got[0].Body))
	if body != want {
		t.Errorf("got\n%s\nwant\n%s", body, want)
	}

	// The other kinds, and an installation without an address.
	s = sender(t, r, func(o *Options) { o.Public = "" })
	for _, kind := range []string{notify.KindTest, notify.KindRunning} {
		if err := s.Send(t.Context(), &notify.Message{ID: "1", Kind: kind}); err != nil {
			t.Fatal(err)
		}
		if b := string(r.Got()[0].Body); b != `{"format":1,"id":"1","kind":"`+kind+`","installation":null,"alerts":[]}` {
			t.Error(b)
		}
	}
	if err := s.Send(t.Context(), message(oneWay())); err != nil {
		t.Fatal(err)
	}
	var doc notify.Document
	if err := json.Unmarshal(r.Got()[0].Body, &doc); err != nil || doc.Alerts[0].URL != nil {
		t.Errorf("%v, a link without an address: %v", err, doc.Alerts)
	}
}

// Requirements: 009/FR-007
func TestSignature(t *testing.T) {
	// Calculated apart, with the hmac module of Python over "1.{}".
	if got := Sign([]string{"key"}, "1", []byte("{}")); got != "v1=1ba6b8171186efc613e8bcc0cbdab2748f24984d7c5a84faa2637afa0e40d224" {
		t.Error(got)
	}
	r := receivers.NewWebhook(secret, false)
	defer r.Close()
	const other = "another secret of test, also with 32 characters"
	for _, c := range []struct {
		name    string
		secrets []string
		now     time.Duration
		want    bool
	}{{"one", []string{secret}, 0, true}, {"while it changes", []string{other, secret}, 0, true}, {"another", []string{other}, 0, false}, {"an old time", []string{secret}, -6 * time.Minute, false}} {
		s := sender(t, r, func(o *Options) { o.Secrets, o.Now = c.secrets, func() time.Time { return time.Now().Add(c.now) } })
		if err := s.Send(t.Context(), message(oneWay())); err != nil {
			t.Fatal(err)
		}
		got := r.Got()[0]
		if got.Signed != c.want || strings.Count(got.Header.Get(HeaderSignature), "v1=") != len(c.secrets) {
			t.Errorf("%s: %v, %s", c.name, got.Signed, got.Header.Get(HeaderSignature))
		}
	}
}

// Requirements: 009/FR-007, 009/FR-008
func TestAnswers(t *testing.T) {
	r := receivers.NewWebhook(secret, false)
	defer r.Close()
	s := sender(t, r)
	for code, want := range map[int]string{200: "", 202: "", 299: "", 301: "no", 307: "no", 400: "no", 401: "no", 404: "no", 408: "later", 410: "no", 429: "later", 500: "later", 503: "later"} {
		r.Answer(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(code)
			w.Write([]byte("why\x00 <b>not</b>"))
		})
		err := s.Send(t.Context(), message(oneWay()))
		var no notify.Refusal
		got := ""
		switch {
		case errors.As(err, &no):
			got = "no"
		case err != nil:
			got = "later"
		}
		if got != want {
			t.Errorf("%d: %v", code, err)
		}
		if err != nil && strings.Contains(err.Error(), "its-token") {
			t.Errorf("%d: the error has the address: %v", code, err)
		}
		if n := len(r.Got()); n != 1 {
			t.Errorf("%d: %d requests", code, n)
		}
	}
	// An answer without end, and none.
	r.Answer(func(w http.ResponseWriter, q *http.Request) {
		for q.Context().Err() == nil {
			if _, err := w.Write(make([]byte, 4096)); err != nil {
				return
			}
		}
	})
	if err := s.Send(t.Context(), message(oneWay())); err != nil {
		t.Errorf("a success with a long answer: %v", err)
	}
	r.Answer(func(_ http.ResponseWriter, q *http.Request) { <-q.Context().Done() })
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := s.Send(ctx, message(oneWay())); err == nil || err.Error() != "no answer in time" {
		t.Error(err)
	}
	r.Close()
	if err := s.Send(t.Context(), message(oneWay())); err == nil || strings.Contains(err.Error(), "its-token") {
		t.Error(err)
	}
}

// A certificate of nobody known is not accepted, nor is the proxy of the
// environment used.
//
// Requirements: 009/FR-007
func TestConnection(t *testing.T) {
	r := receivers.NewWebhook(secret, true)
	defer r.Close()
	if err := sender(t, r, func(o *Options) { o.Roots = nil }).Send(t.Context(), message(oneWay())); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Error(err)
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if err := sender(t, r).Send(t.Context(), message(oneWay())); err != nil {
		t.Error(err)
	}
}

// The same message has the same identifier in each attempt.
//
// Requirements: 009/FR-007, 009/FR-008
func TestSameIdentifier(t *testing.T) {
	r := receivers.NewWebhook(secret, false)
	defer r.Close()
	s := sender(t, r)
	r.Answer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) })
	for range 3 {
		if err := s.Send(t.Context(), message(oneWay())); err == nil {
			t.Error("503 is a success")
		}
	}
	got := r.Got()
	for _, x := range got {
		if x.Header.Get(HeaderID) != "5f0c" || string(x.Body) != string(got[0].Body) {
			t.Errorf("%+v", x)
		}
	}
}
