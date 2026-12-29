// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alertmanager

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

const (
	path = "/api/v2/alerts"
	// expires is how long an alert that is not refreshed fires there.
	expires = 4 * notify.Every
	// repeats is how long the end of an alert is told again.
	repeats = 5 * time.Minute
	// testLasts is how long a test fires there.
	testLasts = time.Minute
)

// Options of a destination.
type Options struct {
	URLs           []string // of every member of the cluster
	Labels         map[string]string
	User, Password string
	Token          string
	Roots          *x509.CertPool // nil: those of the system
	Texts          *notify.Texts
	Public         string // address of the installation; empty: no links
	Now            func() time.Time
	// Known lists the alerts that this destination knows and that fire.
	Known func() []alerts.Alert
}

// alert is an element of the list of the API.
type alert struct {
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL,omitempty"`

	notice int // of the message
}

// end is an alert that ended, to say it again.
type end struct {
	alert
	at time.Time
}

// member is an address of the cluster. One that does not answer delays
// nothing.
type member struct {
	url    string
	client *http.Client

	mu    sync.Mutex
	busy  bool
	again bool // something came while it was busy
}

// Sender implements notify.Sender and notify.Periodic.
type Sender struct {
	o       Options
	header  http.Header
	members []*member
	ctx     context.Context
	stop    context.CancelFunc
	sending sync.WaitGroup

	mu   sync.Mutex
	ends []end
}

// New returns a destination.
func New(o Options) *Sender {
	s := &Sender{o: o, header: http.Header{}}
	s.ctx, s.stop = context.WithCancel(context.Background())
	switch {
	case o.Token != "":
		s.header.Set("Authorization", "Bearer "+o.Token)
	case o.User != "":
		s.header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(o.User+":"+o.Password)))
	}
	for _, u := range o.URLs {
		s.members = append(s.members, &member{url: strings.TrimRight(u, "/") + path, client: notify.Client(o.Roots)})
	}
	return s
}

// Close implements notify.Sender.
func (s *Sender) Close() {
	s.stop()
	s.sending.Wait()
	for _, m := range s.members {
		m.client.CloseIdleConnections()
	}
}

// of writes an alert. What identifies it there are its labels, so they have
// only what does not change.
func (s *Sender) of(a *alerts.Alert, severity string, ends time.Time) alert {
	labels := maps.Clone(s.o.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels["alertname"], labels["job"], labels["rule"], labels["severity"] = a.RuleName, "aztarn", a.Rule, severity
	if a.More() {
		labels["alertname"] += " (…)"
	} else if name := a.Object.Name; name != "" {
		switch a.Object.Kind {
		case definitions.ByTrunk:
			labels["trunk"] = name
		case definitions.ByNode:
			labels["node"] = name
		case definitions.ByTenant:
			labels["tenant"] = name
		case definitions.ByDestination:
			labels["destination_group"] = name
		default: // such as a platform
			labels["object"] = name
		}
	}
	if a.Object.Tenant != "" {
		labels["tenant"] = a.Object.Tenant
	}
	notes := map[string]string{"summary": s.o.Texts.Summary(a), "description": s.o.Texts.Description(a)}
	if a.Last != nil {
		notes["value"] = s.o.Texts.Value(a, a.Last)
	}
	if t := s.o.Texts.Threshold(a); t != "" {
		notes["threshold"] = t
	}
	return alert{Labels: labels, Annotations: notes, StartsAt: a.StartedAt.UTC(), EndsAt: ends.UTC(), GeneratorURL: notify.URLOf(a, s.o.Public)}
}

func (s *Sender) own(name, severity, text string, now time.Time, lasts time.Duration) []alert {
	labels := maps.Clone(s.o.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels["alertname"], labels["job"], labels["severity"] = name, "aztarn", severity
	return []alert{{Labels: labels, Annotations: map[string]string{"summary": text}, StartsAt: now.UTC(), EndsAt: now.Add(lasts).UTC(), GeneratorURL: s.o.Public}}
}

// Send implements notify.Sender.
func (s *Sender) Send(ctx context.Context, m *notify.Message) error {
	now := s.o.Now()
	switch m.Kind {
	case notify.KindTest:
		return s.test(ctx, s.own("AztarnTest", alerts.Severities[0], s.o.Texts.Test(), now, testLasts))
	case notify.KindRunning:
		return s.deliver(ctx, s.own("AztarnRunning", "none", s.o.Texts.Running(), now, expires), 1)
	}
	var list []alert
	var over []end
	for i := range m.Notices {
		n := &m.Notices[i]
		add := func(severity string, ends time.Time) {
			x := s.of(&n.Alert, severity, ends)
			x.notice = i
			if list = append(list, x); !ends.After(now) {
				over = append(over, end{x, now})
			}
		}
		ended := now
		if at := n.Alert.EndedAt; at != nil && at.Before(now) {
			ended = *at
		}
		switch {
		case n.Event != alerts.EventEnded:
			if n.Previous != "" && n.Previous != n.Alert.Severity {
				add(n.Previous, now)
			}
			add(n.Alert.Severity, now.Add(expires))
		case n.Previous != "":
			add(n.Previous, ended)
		default:
			add(n.Alert.Severity, ended)
		}
	}
	// Before it is sent: a member that is busy hears of them later.
	s.mu.Lock()
	s.ends = append(s.ends, over...)
	s.mu.Unlock()
	return s.deliver(ctx, list, len(m.Notices))
}

// present are the alerts that fire, and the ends of the last minutes.
func (s *Sender) present() []alert {
	now := s.o.Now()
	known := s.o.Known()
	out := make([]alert, 0, len(known))
	fires := map[string]bool{}
	key := func(a *alert) string {
		return strings.Join([]string{a.Labels["rule"], a.Labels["severity"], a.Labels["alertname"], a.Labels["trunk"], a.Labels["node"], a.Labels["tenant"], a.Labels["destination_group"], a.Labels["object"]}, "\x00")
	}
	for i := range known {
		x := s.of(&known[i], known[i].Severity, now.Add(expires))
		fires[key(&x)] = true
		out = append(out, x)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.ends[:0]
	for _, e := range s.ends {
		if now.Sub(e.at) >= repeats || fires[key(&e.alert)] { // it started again
			continue
		}
		kept = append(kept, e)
		out = append(out, e.alert)
	}
	clear(s.ends[len(kept):])
	s.ends = kept
	return out
}

// Period implements notify.Periodic. Without any alert, an empty list says
// whether there is somebody there.
func (s *Sender) Period(ctx context.Context) error {
	list := s.present()
	var err error
	for first := true; first || len(list) > 0; first = false {
		n := min(len(list), notify.MaxBatch)
		if e := s.deliver(ctx, list[:n], 0); e != nil {
			err = e
		}
		list = list[n:]
	}
	return err
}

type answer struct {
	from string
	errs []error // by alert; one for the whole list when it is empty
}

// deliver sends to every member at once, and returns when one took
// everything. The others go on by themselves.
func (s *Sender) deliver(ctx context.Context, list []alert, notices int) error {
	answers := make(chan answer, len(s.members))
	asked := 0
	for _, m := range s.members {
		if m.begin() {
			asked++
			s.sending.Go(func() { s.serve(m, list, answers) })
		}
	}
	if asked == 0 {
		return errors.New("no answer yet of the last message")
	}
	var got []answer
	for range asked {
		select {
		case a := <-answers:
			if got = append(got, a); !failedAny(a.errs) {
				return nil
			}
		case <-ctx.Done():
			return errors.New("no answer in time")
		}
	}
	if notices == 0 {
		return joined(got)
	}
	// Of each notice, the answer of the member that did most with it.
	each := make(notify.Each, notices)
	for i := range each {
		each[i] = best(got, func(at int) bool { return at < len(list) && list[at].notice == i })
	}
	return each
}

func failedAny(errs []error) bool {
	for _, err := range errs {
		if err != nil {
			return true
		}
	}
	return false
}

func best(got []answer, of func(int) bool) (out error) {
	for i, a := range got {
		var err error
		for at, e := range a.errs {
			if e != nil && of(at) {
				err = e
				break
			}
		}
		var no notify.Refusal
		if err == nil {
			return nil
		}
		if i == 0 || errors.As(err, &no) {
			out = err
		}
	}
	return out
}

func joined(got []answer) error {
	return best(got, func(int) bool { return true })
}

func (m *member) begin() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy {
		m.again = true
		return false
	}
	m.busy = true
	return true
}

// serve sends to a member, and then what came meanwhile.
func (s *Sender) serve(m *member, list []alert, to chan<- answer) {
	to <- answer{m.url, s.post(m, list)}
	for {
		m.mu.Lock()
		if !m.again || s.ctx.Err() != nil {
			m.busy, m.again = false, false
			m.mu.Unlock()
			return
		}
		m.again = false
		m.mu.Unlock()
		for list = s.present(); len(list) > 0; list = list[min(len(list), notify.MaxBatch):] {
			if failedAny(s.post(m, list[:min(len(list), notify.MaxBatch)])) {
				break // with the next refresh
			}
		}
	}
}

// post sends a list to a member. After a 400, which does not say which one is
// not accepted, they go one by one.
func (s *Sender) post(m *member, list []alert) []error {
	one := func(list []alert) error {
		body, err := json.Marshal(list)
		if err != nil {
			return notify.Refusal{Text: err.Error()}
		}
		ctx, cancel := context.WithTimeout(s.ctx, notify.Timeout)
		defer cancel()
		return notify.Post(ctx, m.client, m.url, s.header, body)
	}
	if list == nil {
		list = []alert{}
	}
	err := one(list)
	if err == nil {
		return nil
	}
	errs := make([]error, max(len(list), 1))
	var no notify.Refusal
	if len(list) < 2 || !errors.As(err, &no) || no.Status != http.StatusBadRequest {
		for i := range errs {
			errs[i] = err
		}
		return errs
	}
	for i := range list {
		if errs[i] = one(list[i : i+1]); errs[i] != nil && !errors.As(errs[i], &no) {
			for j := i; j < len(list); j++ { // it does not answer any more
				errs[j] = errs[i]
			}
			break
		}
	}
	return errs
}

// test asks every member, and says which ones did not take it.
func (s *Sender) test(ctx context.Context, list []alert) error {
	answers := make(chan answer, len(s.members))
	for _, m := range s.members {
		s.sending.Go(func() { answers <- answer{m.url, s.post(m, list)} })
	}
	found := map[string]error{}
	for range s.members {
		select {
		case a := <-answers:
			if len(a.errs) > 0 {
				found[a.from] = a.errs[0]
			}
		case <-ctx.Done():
			return errors.New("no answer in time")
		}
	}
	var out []string
	var last error
	for _, m := range s.members {
		if err := found[m.url]; err != nil {
			u, _ := url.Parse(m.url)
			out, last = append(out, fmt.Sprintf("%s: %v", u.Host, err)), err
		}
	}
	if len(out) == 0 || len(s.members) == 1 {
		return last
	}
	return errors.New(strings.Join(out, "; "))
}
