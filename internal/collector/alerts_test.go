// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const alertSecret = "a-secret-of-a-test-with-enough-characters"

// alertRig is a collector with four trunks and a receiver of its alerts.
type alertRig struct {
	*webrig.Rig
	t   *testing.T
	to  *receivers.Webhook
	key string
	n   int // calls until now
}

func newAlertRig(t *testing.T, change ...func(*config.Config)) *alertRig {
	t.Helper()
	to := receivers.NewWebhook(alertSecret, false)
	t.Cleanup(to.Close)
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(alertSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &alertRig{t: t, to: to}
	r.Rig = webrig.Start(t, "", append([]func(*config.Config){func(c *config.Config) {
		c.Timeouts.CloseGrace = config.Duration(time.Second)
		c.Alerts.PublicURL = "https://aztarn.example.com"
		c.Alerts.Destinations = []config.AlertDestination{{Name: "noc", Kind: config.KindWebhook, URL: to.URL, SecretFile: file, AllowUnencrypted: true}}
	}}, change...)...)
	to.Now = r.Clock.Now
	_, r.key = r.Token("test", nil)
	return r
}

// define changes the definitions: the four trunks, and these rules.
func (r *alertRig) define(rules ...definitions.AlertRule) {
	r.t.Helper()
	now := r.Definitions.Current().Document()
	next := *now
	next.Trunks = nil
	for i := range 4 {
		next.Trunks = append(next.Trunks, definitions.Trunk{Name: fmt.Sprintf("carrier-%d", i), Matches: []definitions.Match{{Network: fmt.Sprintf("192.0.2.1%d", i)}}})
	}
	next.Alerts.Rules = rules
	for i := range rules {
		rules[i].Enabled, rules[i].Destinations = true, []string{"noc"}
		if rules[i].Name == "" {
			rules[i].Name = fmt.Sprintf("rule %d", i)
		}
	}
	if _, err := r.Definitions.Change(now.Version, "test", &next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		r.t.Fatal(err)
	}
}

// played is a call of a trunk.
type played struct {
	trunk       int
	status      string // 200 OK when empty
	ring        time.Duration
	forth, back bool // media
	lost        uint64
	jitter      float64
	open        bool // without its end
	streamed    time.Duration
}

// play plays calls that end now. That one direction of a call has no media is
// known once the node saw both between the same addresses, so the first call
// of a trunk has them.
func (r *alertRig) play(list ...played) {
	r.t.Helper()
	now := r.Clock.Now()
	for _, c := range list {
		r.n++
		id, a := fmt.Sprintf("alert-%d@example.com", r.n), fmt.Sprintf("192.0.2.1%d:5060", c.trunk)
		if c.streamed == 0 {
			c.streamed = 20 * time.Second
		}
		start := now.Add(-c.streamed - c.ring - 2*time.Second)
		x, y := fmt.Sprintf("192.0.2.1%d:%d", c.trunk, 20000+2*r.n), fmt.Sprintf("198.51.100.20:%d", 30000+2*r.n)
		say := func(at time.Time, back bool, first, cseq string) {
			m, media := webrig.Message{At: at, Src: a, Dst: webrig.Bob, First: first, CallID: id, CSeq: cseq}, x
			if back {
				m.Src, m.Dst, media = m.Dst, m.Src, y
			}
			if strings.HasPrefix(first, "INVITE") || strings.HasSuffix(first, "200 OK") && cseq == "1 INVITE" {
				host, port, _ := strings.Cut(media, ":")
				m.More = []string{"Content-Type: application/sdp"}
				m.Body = "v=0\r\no=- 1 1 IN IP4 " + host + "\r\ns=-\r\nc=IN IP4 " + host + "\r\nt=0 0\r\nm=audio " + port + " RTP/AVP 0\r\na=sendrecv\r\n"
			}
			r.Play(m)
		}
		say(start, false, "INVITE sip:5550002@example.com SIP/2.0", "1 INVITE")
		ringing := start.Add(100*time.Millisecond + c.ring)
		say(ringing, true, "SIP/2.0 180 Ringing", "1 INVITE")
		answer := ringing.Add(500 * time.Millisecond)
		if c.status != "" {
			say(answer, true, "SIP/2.0 "+c.status, "1 INVITE")
			say(answer.Add(10*time.Millisecond), false, "ACK sip:5550002@example.com SIP/2.0", "1 ACK")
			continue
		}
		say(answer, true, "SIP/2.0 200 OK", "1 INVITE")
		say(answer.Add(10*time.Millisecond), false, "ACK sip:5550002@example.com SIP/2.0", "1 ACK")
		for sent := time.Second; sent <= c.streamed; sent += time.Second { // an agent tells it while it goes on
			m := webrig.Media{Node: "node-a", CallID: id, At: answer, For: sent, Packets: uint64(sent / (20 * time.Millisecond)), Lost: c.lost * uint64(sent) / uint64(c.streamed), Jitter: c.jitter}
			if c.forth {
				m.Src, m.Dst, m.SSRC, m.Back = x, y, uint32(2*r.n), false
				r.PlayMedia(m)
			}
			if c.back {
				m.Src, m.Dst, m.SSRC, m.Back = y, x, uint32(2*r.n+1), true
				r.PlayMedia(m)
			}
		}
		if !c.open {
			end := answer.Add(c.streamed)
			say(end, false, "BYE sip:5550002@example.com SIP/2.0", "2 BYE")
			say(end.Add(10*time.Millisecond), true, "SIP/2.0 200 OK", "2 BYE")
		}
	}
}

// ended waits until so many calls are stored.
func (r *alertRig) ended(n int) {
	r.t.Helper()
	r.Until("the calls to end", func() bool {
		rows, _ := r.Hub.Query(nil, access.Everything(), 1000)
		closed := 0
		for _, reason := range []string{assembly.CloseBye, assembly.CloseFailureResponse} {
			closed += int(r.Metrics.Counter("collector_calls_closed_total", reason).Value())
		}
		return closed == n && len(rows) == 0 && r.Queue.Len() == 0
	})
	if got := len(r.calls("from:5550001", r.Clock.Now().Add(-time.Hour), r.Clock.Now().Add(time.Minute))); got != n {
		r.t.Fatalf("%d calls stored, want %d", got, n)
	}
}

// pass lets a time pass, with its evaluations. A rule needs its window before
// it says anything.
func (r *alertRig) pass(d time.Duration) {
	r.Alerts.Evaluate()
	for ; d > 0; d -= 15 * time.Second {
		r.Clock.Forward(15 * time.Second)
		r.Alerts.Evaluate()
	}
}

func (r *alertRig) ask(path string, into any) {
	r.t.Helper()
	req, err := http.NewRequestWithContext(r.t.Context(), http.MethodGet, r.URL+api.Base+path, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(b, into) != nil {
		r.t.Fatalf("%s: %v %d %s", path, err, resp.StatusCode, b)
	}
}

// calls searches as the page of a link does.
func (r *alertRig) calls(q string, from, to time.Time) (ids []string) {
	r.t.Helper()
	var page api.Calls
	v := url.Values{"q": {q}, "from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}, "limit": {"500"}}
	r.ask("/calls?"+v.Encode(), &page)
	for _, c := range page.Calls {
		ids = append(ids, c.CallUUID)
	}
	return ids
}

func (r *alertRig) active() string {
	var out []string
	for _, a := range r.Alerts.Alerts() {
		out = append(out, a.RuleName+" "+a.Object.Name+" "+a.Severity)
	}
	return strings.Join(out, ", ")
}

func trunkRule(typ string, p definitions.AlertParameters, warning float64) definitions.AlertRule {
	return definitions.AlertRule{Name: strings.TrimSpace(typ + " " + p.Metric), Type: typ, Parameters: p, By: definitions.ByTrunk, Window: 300, For: new(0), RecoverAfter: new(0), Warning: &warning}
}

// media of a trunk with one-way calls among those of four: one alert, which
// is sent, and its end. The other trunks give none.
//
// Requirements: 009/FR-002, 009/FR-007, 009/FR-016
func TestAlertOfOneTrunk(t *testing.T) {
	r := newAlertRig(t)
	rule := trunkRule(definitions.AlertMetric, definitions.AlertParameters{Metric: "one_way"}, 5)
	rule.MinimumCalls, rule.Critical, rule.Window = 5, new(60.0), 60
	r.define(rule)
	r.pass(75 * time.Second)
	var list []played
	for trunk := range 4 {
		for i := range 8 {
			list = append(list, played{trunk: trunk, forth: true, back: trunk != 2 || i < 5})
		}
	}
	r.play(list...)
	r.ended(32)
	r.Alerts.Evaluate()
	if got := r.active(); got != "metric one_way carrier-2 warning" {
		t.Fatalf("alerts: %s", got)
	}
	var got []receivers.Request
	r.Until("a notification", func() bool { got = append(got, r.to.Got()...); return len(got) > 0 })
	var doc notify.Document
	if err := json.Unmarshal(got[0].Body, &doc); err != nil || !got[0].Signed || len(doc.Alerts) != 1 {
		t.Fatalf("signed %t, %v: %s", got[0].Signed, err, got[0].Body)
	}
	if s := string(got[0].Body); strings.Contains(s, "555") || !strings.Contains(s, "https://aztarn.example.com/search?") {
		t.Errorf("body: %s", s)
	}
	a := r.Alerts.Alerts()[0]
	if a.Last.Value != 37.5 || a.Last.Calls != 8 || a.Last.Matching != 3 || doc.Alerts[0].ID != a.ID {
		t.Errorf("%+v, sent %+v", a.Last, doc.Alerts[0])
	}
	r.Until("the delivery in the alert", func() bool { a, _ := r.Alerts.Alert(a.ID); return len(a.Deliveries) == 1 })

	// The window passes with other calls.
	r.pass(75 * time.Second)
	list = nil
	for range 6 {
		list = append(list, played{trunk: 2, forth: true, back: true})
	}
	r.play(list...)
	r.ended(38)
	r.Alerts.Evaluate()
	r.Clock.Forward(15 * time.Second)
	r.Alerts.Evaluate()
	if got := r.active(); got != "" {
		t.Errorf("still: %s", got)
	}
	got = nil
	r.Until("the end", func() bool { got = append(got, r.to.Got()...); return len(got) > 0 })
	doc = notify.Document{}
	if err := json.Unmarshal(got[0].Body, &doc); err != nil || len(doc.Alerts) != 1 || doc.Alerts[0].ID != a.ID || doc.Alerts[0].Reason == nil || *doc.Alerts[0].Reason != alerts.EndRecovered {
		t.Errorf("%v: %s", err, got[0].Body)
	}
}

// What an alert says and what its link shows come from the same calls: the
// number of the alert is that of the search in the storage, for each value.
//
// SC-007. Requirements: 009/FR-013
func TestLinkOfAnAlertShowsItsCalls(t *testing.T) {
	r := newAlertRig(t)
	p := func(metric string) definitions.AlertParameters { return definitions.AlertParameters{Metric: metric} }
	var rules []definitions.AlertRule
	for metric, warning := range map[string]float64{"asr": 95, "ner": 95, "ser": 95, "seer": 95, "ineffective": 1, "one_way": 1, "no_media": 1, "loss": 1, "jitter": 50, "srd": 4, "mos_p50": 4.45, "acd": 600} {
		rule := trunkRule(definitions.AlertMetric, p(metric), warning)
		rule.MinimumCalls = 1
		if metric == "jitter" || metric == "srd" {
			rule.Parameters.Percentile = 95
		}
		rules = append(rules, rule)
	}
	rules = append(rules,
		trunkRule(definitions.AlertCodes, definitions.AlertParameters{Codes: []string{"5xx", "486"}}, 1),
		trunkRule(definitions.AlertFindings, definitions.AlertParameters{AtLeast: "info"}, 1),
		trunkRule(definitions.AlertAttempts, definitions.AlertParameters{Direction: "above"}, 1),
	)
	limited := trunkRule(definitions.AlertCodes, definitions.AlertParameters{Codes: []string{"4xx", "5xx"}}, 0)
	limited.Name, limited.By, limited.Limits.Query = "limited by a search", definitions.ByAll, "trunk:carrier-2 (code:503 OR code:200)"
	rules = append(rules, limited)
	r.define(rules...)
	r.pass(315 * time.Second)
	calls := []played{
		{trunk: 1, forth: true, back: true},
		{trunk: 1, status: "404 Not Found"},
		{trunk: 2, forth: true, back: true},
		{trunk: 2, forth: true},
		{trunk: 2, back: true},
		{trunk: 2},
		{trunk: 2, forth: true, back: true},
		{trunk: 2, forth: true, back: true, lost: 200, jitter: 90},
		{trunk: 2, forth: true, back: true, ring: 8 * time.Second},
		{trunk: 2, status: "503 Service Unavailable"},
		{trunk: 2, status: "408 Request Timeout"},
		{trunk: 2, status: "486 Busy Here"},
		{trunk: 2, status: "302 Moved Temporarily"},
	}
	r.play(calls...)
	r.ended(len(calls))
	r.Alerts.Evaluate()
	seen := map[string]bool{}
	for _, a := range r.Alerts.Alerts() {
		if a.Object.Name != "carrier-2" && a.Object.Kind != definitions.ByAll {
			continue
		}
		seen[a.RuleName] = true
		if a.Link.Kind != alerts.LinkSearch {
			t.Errorf("%s: %+v", a.RuleName, a.Link)
			continue
		}
		got := r.calls(a.Link.Query, a.Link.From, a.Link.To)
		if int64(len(got)) != a.Last.Matching || len(got) == 0 {
			t.Errorf("%s: %d of %d calls, and the search has %d: %s", a.RuleName, a.Last.Matching, a.Last.Calls, len(got), a.Link.Query)
		}
	}
	for _, x := range rules {
		if !seen[x.Name] {
			t.Errorf("no alert of %s; there are %s", x.Name, r.active())
		}
	}
}

// Calls in progress with media in one direction, before any of them ends.
//
// Requirements: 009/FR-002, 009/FR-013
func TestAlertOfMediaInProgress(t *testing.T) {
	r := newAlertRig(t)
	rule := definitions.AlertRule{Name: "now", Type: definitions.AlertMediaInProgress, By: definitions.ByTrunk, For: new(0), RecoverAfter: new(0), Warning: new(1.0)}
	r.define(rule)
	r.play(played{trunk: 3, forth: true, back: true}, played{trunk: 3, forth: true, open: true}, played{trunk: 3, forth: true, open: true}, played{trunk: 1, forth: true, back: true})
	r.Clock.Forward(10 * time.Second)
	r.Until("the alert", func() bool { r.Alerts.Evaluate(); return r.active() == "now carrier-3 warning" })
	a := r.Alerts.Alerts()[0]
	var now api.LiveCalls
	r.ask("/live/calls?q="+url.QueryEscape(a.Link.Query), &now)
	if a.Last.Matching != 2 || len(now.Calls) != 2 || a.Link.Kind != alerts.LinkLive {
		t.Errorf("%+v and %d calls of %s", a.Last, len(now.Calls), a.Link.Query)
	}
}
