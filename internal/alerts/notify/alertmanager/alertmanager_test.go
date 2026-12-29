// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alertmanager

import (
	"crypto/x509"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
)

var noon = time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)

type rig struct {
	*Sender
	t     *testing.T
	peers []*receivers.Alertmanager

	mu    sync.Mutex
	now   time.Time
	known []alerts.Alert
}

func (r *rig) time() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

func (r *rig) pass(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = r.now.Add(d)
}

func (r *rig) knows(list ...alerts.Alert) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.known = list
}

func start(t *testing.T, peers int, change func(*Options)) *rig {
	r := &rig{t: t, now: noon}
	o := Options{Labels: map[string]string{"team": "voice"}, Texts: notify.NewTexts("en"), Public: "https://aztarn.example.com", Now: r.time, Known: func() []alerts.Alert {
		r.mu.Lock()
		defer r.mu.Unlock()
		return slices.Clone(r.known)
	}}
	for range peers {
		p := receivers.NewAlertmanager(r.time, false)
		t.Cleanup(p.Close)
		r.peers = append(r.peers, p)
		o.URLs = append(o.URLs, p.URL)
	}
	if change != nil {
		change(&o)
	}
	r.Sender = New(o)
	t.Cleanup(r.Close)
	return r
}

func oneWay(trunk, severity string) alerts.Alert {
	return alerts.Alert{
		ID: trunk, Rule: "a1b2c3d4e5f60718", RuleName: "One-way media", Type: "metric", Metric: "one_way", Note: "Call the carrier", Object: alerts.Object{Kind: "trunk", Name: trunk, Tenant: "acme"},
		Threshold: new(3.0), Unit: "%", Direction: "above", Window: 300, Basis: "ended", State: alerts.StateFiring, Severity: severity, StartedAt: noon.Add(-time.Minute),
		Last: &alerts.Value{Value: 4.8, Unit: "%", Calls: 125, Matching: 6}, Link: alerts.Link{Kind: alerts.LinkSearch, Query: "trunk:" + trunk, From: noon.Add(-time.Hour), To: noon},
	}
}

func notice(event, previous string, a alerts.Alert) alerts.Notice {
	return alerts.Notice{Alert: a, Change: 1, Event: event, Previous: previous}
}

func (r *rig) send(list ...alerts.Notice) error {
	return r.Send(r.t.Context(), &notify.Message{ID: "1", Kind: notify.KindAlerts, At: r.time(), Notices: list})
}

func (r *rig) fires(peer int, want ...string) {
	r.t.Helper()
	if got := r.peers[peer].Firing(); !slices.Equal(got, want) {
		r.t.Errorf("fires: %q, want %q", got, want)
	}
}

// eventually waits for what a member gets by itself.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond) //aztarn:allow-sleep the member answers over a real connection
	}
	t.Fatal("never: " + what)
}

// Requirements: 009/FR-005, 009/FR-020
func TestAlertFromStartToEnd(t *testing.T) {
	r := start(t, 1, func(o *Options) { o.Token = "a-token" })
	a := oneWay("carrier-a", "warning")
	if err := r.send(notice(alerts.EventStarted, "", a)); err != nil {
		t.Fatal(err)
	}
	posts := r.peers[0].Posts()
	if len(posts) != 1 || len(posts[0]) != 1 {
		t.Fatalf("%+v", posts)
	}
	x := posts[0][0]
	want := map[string]string{"alertname": "One-way media", "job": "aztarn", "rule": a.Rule, "severity": "warning", "trunk": "carrier-a", "tenant": "acme", "team": "voice"}
	if len(x.Labels) != len(want) {
		t.Errorf("labels %v", x.Labels)
	}
	for k, v := range want {
		if x.Labels[k] != v {
			t.Errorf("%s: %q", k, x.Labels[k])
		}
	}
	if !x.StartsAt.Equal(a.StartedAt) || !x.EndsAt.Equal(noon.Add(4*time.Minute)) || !strings.HasPrefix(x.GeneratorURL, "https://aztarn.example.com/search?") {
		t.Errorf("%+v", x)
	}
	if n := x.Annotations; !strings.HasPrefix(n["summary"], "One-way media 4.8%") || !strings.Contains(n["description"], "Call the carrier") || n["value"] != "4.8%" || n["threshold"] != "3%" {
		t.Errorf("%v", n)
	}
	if h := r.peers[0].Header(); h.Get("Authorization") != "Bearer a-token" {
		t.Errorf("%v", h)
	}

	// While it fires, it is said each minute, with the same labels.
	r.knows(a)
	for range 10 {
		r.pass(time.Minute)
		if err := r.Period(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.fires(0, "One-way media carrier-a warning")
	}

	// Another severity is another alert there.
	b := oneWay("carrier-a", "critical")
	if err := r.send(notice(alerts.EventSeverityChanged, "warning", b)); err != nil {
		t.Fatal(err)
	}
	r.fires(0, "One-way media carrier-a critical")
	r.knows(b)
	r.peers[0].Posts()

	// The end is said again for 5 minutes.
	b.State, b.EndedAt = alerts.StateEnded, new(r.time())
	if err := r.send(notice(alerts.EventEnded, "critical", b)); err != nil {
		t.Fatal(err)
	}
	r.fires(0)
	r.knows()
	r.peers[0].Posts()
	n := 0
	for range 8 {
		r.pass(time.Minute)
		if err := r.Period(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, l := range r.peers[0].Posts() {
			for _, x := range l {
				if x.Labels["severity"] == "critical" {
					n++
				}
				if x.EndsAt.After(r.time()) {
					t.Errorf("it fires again: %+v", x)
				}
			}
		}
	}
	if n != 4 {
		t.Errorf("the end was repeated %d times", n)
	}
}

// Without Aztarn an alert ends by itself, and it goes on while Aztarn is
// restarted.
//
// Requirements: 009/FR-005
func TestWithoutRefresh(t *testing.T) {
	r := start(t, 1, nil)
	if err := r.send(notice(alerts.EventStarted, "", oneWay("carrier-a", "warning"))); err != nil {
		t.Fatal(err)
	}
	r.pass(3 * time.Minute)
	r.fires(0, "One-way media carrier-a warning")
	r.pass(2 * time.Minute)
	r.fires(0)
}

// SC-004: every member of the cluster gets everything, and one that does not
// answer delays nothing.
//
// Requirements: 009/FR-005, 009/FR-008
func TestCluster(t *testing.T) {
	r := start(t, 3, nil)
	a, b := oneWay("carrier-a", "warning"), oneWay("carrier-b", "critical")
	release := r.peers[1].Hold()
	defer release()
	r.peers[2].Answer(func([]receivers.Posted) int { return 503 })
	began := time.Now()
	for _, x := range []alerts.Alert{a, b} {
		if err := r.send(notice(alerts.EventStarted, "", x)); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("it waited %v for a member", took)
	}
	r.knows(a, b)
	both := []string{"One-way media carrier-a warning", "One-way media carrier-b critical"}
	r.fires(0, both...)
	r.fires(2)
	// The slow one gets what came meanwhile when it answers, and the other one
	// with the next refresh.
	release()
	eventually(t, "the slow member has both", func() bool { return slices.Equal(r.peers[1].Firing(), both) })
	r.peers[2].Answer(nil)
	if err := r.Period(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the other member has both", func() bool { return slices.Equal(r.peers[2].Firing(), both) })

	for _, p := range r.peers {
		p.Answer(func([]receivers.Posted) int { return 503 })
	}
	eventually(t, "nobody takes it", func() bool {
		var no notify.Refusal
		err := r.send(notice(alerts.EventEnded, "warning", a))
		return err != nil && !errors.As(err, &no)
	})
}

// After a 400 the alerts go one by one, so that one does not lose the others.
//
// Requirements: 009/FR-005
func TestOneIsRefused(t *testing.T) {
	r := start(t, 2, nil)
	for _, p := range r.peers {
		p.Answer(func(list []receivers.Posted) int {
			if slices.ContainsFunc(list, func(p receivers.Posted) bool { return p.Labels["trunk"] == "odd" }) {
				return 400
			}
			return 200
		})
	}
	err := r.send(notice(alerts.EventStarted, "", oneWay("a", "warning")), notice(alerts.EventStarted, "", oneWay("odd", "warning")), notice(alerts.EventStarted, "", oneWay("b", "warning")))
	var each notify.Each
	var no notify.Refusal
	if !errors.As(err, &each) || len(each) != 3 || each[0] != nil || !errors.As(each[1], &no) || each[2] != nil {
		t.Fatalf("%#v", err)
	}
	r.fires(0, "One-way media a warning", "One-way media b warning")
	// A 401 is for all of them, and is not tried one by one.
	for _, p := range r.peers {
		p.Posts()
		p.Answer(func([]receivers.Posted) int { return 401 })
	}
	err = r.send(notice(alerts.EventStarted, "", oneWay("a", "info")), notice(alerts.EventStarted, "", oneWay("b", "info")))
	if !errors.As(err, &each) || !errors.As(each[0], &no) || no.Status != 401 || len(r.peers[0].Posts()) != 1 {
		t.Errorf("%v", err)
	}
}

// Requirements: 009/FR-019, 009/FR-022
func TestOwnMessages(t *testing.T) {
	r := start(t, 2, func(o *Options) { o.User, o.Password = "aztarn", "a password" })
	if err := r.Send(t.Context(), &notify.Message{Kind: notify.KindTest}); err != nil {
		t.Fatal(err)
	}
	r.fires(1, "AztarnTest info")
	r.pass(61 * time.Second)
	r.fires(0)
	if h := r.peers[0].Header().Get("Authorization"); h != "Basic YXp0YXJuOmEgcGFzc3dvcmQ=" {
		t.Error(h)
	}
	if err := r.Send(t.Context(), &notify.Message{Kind: notify.KindRunning}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the periodic signal", func() bool {
		return slices.Equal(r.peers[0].Firing(), []string{"AztarnRunning none"}) && slices.Equal(r.peers[1].Firing(), []string{"AztarnRunning none"})
	})
	// Without alerts there still is an answer to ask for.
	if err := r.Period(t.Context()); err != nil {
		t.Error(err)
	}
	// A test says which member did not take it.
	r.peers[1].Answer(func([]receivers.Posted) int { return 500 })
	if err := r.Send(t.Context(), &notify.Message{Kind: notify.KindTest}); err == nil || !strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "http://") {
		t.Error(err)
	}
}

// Requirements: 009/FR-005
func TestOwnAuthority(t *testing.T) {
	p := receivers.NewAlertmanager(time.Now, true)
	defer p.Close()
	o := Options{URLs: []string{p.URL + "/"}, Texts: notify.NewTexts("es"), Now: time.Now}
	m := &notify.Message{Kind: notify.KindTest}
	s := New(o)
	if err := s.Send(t.Context(), m); err == nil {
		t.Error("an authority that nobody trusts")
	}
	s.Close()
	o.Roots = x509.NewCertPool()
	o.Roots.AddCert(p.Certificate())
	s = New(o)
	defer s.Close()
	if err := s.Send(t.Context(), m); err != nil {
		t.Error(err)
	}
}
