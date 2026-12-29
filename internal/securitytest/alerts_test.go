// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

package securitytest

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
	"github.com/peker-cloud/aztarn/internal/testkit/tenants"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// A name of a rule is text of somebody: no answer has it as HTML.
const (
	hostile   = `"><img src=x onerror=alert(1)>{{.}}`
	asHTML    = "<img src=x"
	clocksOfA = "Clocks " + hostile
	clocksOfB = "Clocks of " + tenants.Mark + " " + hostile
)

// alerts are those of each customer: one that fires and one that ended, and
// silences of A, of B and of both.
type alerts struct {
	firingA, firingB, endedA, endedB string
	ruleA, ruleB                     string
	silenceA, silenceB, silenceBoth  string
}

func alert(t *testing.T, r *webrig.Rig, d *tenants.Data) (x alerts) {
	t.Helper()
	one := new(60)
	clock := definitions.AlertRule{Type: definitions.AlertClockOffset, Enabled: true, For: one, RecoverAfter: one}
	a, b := clock, clock
	a.Name, a.Severity, a.Limits.Nodes, a.Note = clocksOfA, "warning", []string{tenants.NodeA}, hostile
	b.Name, b.Severity, b.Limits.Nodes, b.Note = clocksOfB, "critical", []string{tenants.NodeB}, tenants.Mark
	both := definitions.AlertRule{Name: "In progress", Type: definitions.AlertConcurrency, Parameters: definitions.AlertParameters{Direction: definitions.AlertAbove}, By: definitions.ByTrunk, Enabled: true, For: one, Warning: new(1.0)}
	ids := r.AlertRules(a, b, both)
	x.ruleA, x.ruleB = ids[0], ids[1]
	find := func(list, name string) string {
		var out struct {
			Alerts []struct {
				ID     string
				Object struct{ Name *string }
			}
		}
		d.Ask(t, http.MethodGet, list, nil, &out)
		for _, y := range out.Alerts {
			if y.Object.Name != nil && *y.Object.Name == name {
				return y.ID
			}
		}
		return ""
	}
	skew := func(ahead time.Duration) {
		r.Offset(tenants.NodeA, ahead)
		r.Offset(tenants.NodeB, ahead)
		r.Evaluate(90 * time.Second)
	}
	skew(700 * time.Millisecond)
	skew(0)
	x.endedA, x.endedB = find("alerts/history?last=1h", tenants.NodeA), find("alerts/history?last=1h", tenants.NodeB)
	skew(700 * time.Millisecond)
	x.firingA, x.firingB = find("alerts/active", tenants.NodeA), find("alerts/active", tenants.NodeB)
	if x.endedA == "" || x.endedB == "" || x.firingA == "" || x.firingB == "" || find("alerts/active", tenants.TrunkA) == "" || find("alerts/active", tenants.TrunkB) == "" {
		t.Fatalf("not all the alerts: %+v", x)
	}
	silence := func(reason string, trunks ...string) string {
		var s struct{ ID string }
		d.Ask(t, http.MethodPost, "alerts/silences", map[string]any{"trunks": trunks, "ends_at": r.Clock.Now().Add(time.Hour), "reason": reason}, &s)
		return s.ID
	}
	x.silenceA, x.silenceB = silence("here", tenants.TrunkA), silence(tenants.Mark, tenants.TrunkB)
	x.silenceBoth = silence("of "+tenants.Mark, tenants.TrunkA, tenants.TrunkB)
	return x
}

// The number, the highest severity, the stream, what is sent to the
// destination of a customer and the metrics have nothing of the other one.
//
// Requirements: 009/FR-009, 009/FR-023, 009/FR-024
func TestIsolationOfAlerts(t *testing.T) {
	const secret = "a secret of the tests, with 32 characters"
	hook := receivers.NewWebhook(secret, false)
	defer hook.Close()
	t.Setenv("ALERTS_SECRET", secret)
	t.Setenv("METRICS_TOKEN", secret)
	r, d := start(t, func(c *config.Config) {
		c.Observe.TokenEnv = "METRICS_TOKEN"
		c.Alerts.Destinations = []config.AlertDestination{{Name: "theirs", Kind: config.KindWebhook, URL: hook.URL, AllowUnencrypted: true, SecretEnv: "ALERTS_SECRET", Tenants: []string{tenants.TenantA}}}
	})
	x := alert(t, r, d)
	r.AlertRules(definitions.AlertRule{Name: "Sent", Type: definitions.AlertClockOffset, Severity: "notice", Enabled: true, For: new(0), Limits: definitions.AlertLimits{Nodes: []string{tenants.NodeA}}, Destinations: []string{"theirs"}})
	r.Evaluate(30 * time.Second)

	v := newVisitor(t, r)
	_, v.bearer = r.Limited("ann", limited(), tenants.Limits)
	var active struct {
		HighestSeverity *string `json:"highest_severity"`
		Alerts          []struct{ ID string }
	}
	text := v.own("", http.MethodGet, "/api/v1/alerts/active", "", "")
	if _, text, _ = strings.Cut(text, "\n{"); json.Unmarshal([]byte("{"+text), &active) != nil || len(active.Alerts) != 3 || active.HighestSeverity == nil || *active.HighestSeverity != "warning" {
		t.Errorf("not the three alerts of A, with their severity: %s", text)
	}
	if text := v.own("", http.MethodGet, "/api/v1/alerts/silences", "", ""); !strings.Contains(text, x.silenceA) || !strings.Contains(text, x.silenceBoth) || strings.Contains(text, x.silenceB) || !strings.Contains(text, `"complete":false`) {
		t.Errorf("the silences: %s", text)
	}

	var got string
	r.Until("what the destination gets", func() bool {
		for _, m := range hook.Got() {
			got += string(m.Body)
		}
		return strings.Contains(got, tenants.NodeA)
	})
	if y := leak(got); y != "" {
		t.Errorf("the destination of A got what is of B: %q", y)
	}

	if status, text := v.ask(http.MethodGet, "/metrics", "", ""); status != http.StatusUnauthorized || strings.Contains(text, "aztarn_") {
		t.Errorf("the metrics with the token of somebody: %d %s", status, text)
	}
	v.bearer = ""
	if status, text := v.ask(http.MethodGet, "/metrics", "", ""); status != http.StatusUnauthorized || strings.Contains(text, "aztarn_") {
		t.Errorf("the metrics without a token: %d %s", status, text)
	}
	v.bearer = secret
	if status, text := v.ask(http.MethodGet, "/metrics", "", ""); status != http.StatusOK || !strings.Contains(text, tenants.TrunkB) {
		t.Errorf("the metrics with their token: %d %s", status, text)
	}

	r.Person("ann", accounts.Limits(tenants.Limits), "operator")
	person := newVisitor(t, r)
	person.signIn("ann")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	res := person.request(ctx, http.MethodGet, "/alerts/live", "", "")
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.StatusCode)
	}
	lines := make(chan string, 1000)
	go func() {
		defer close(lines)
		in := bufio.NewScanner(res.Body)
		in.Buffer(nil, 1<<20)
		for in.Scan() {
			select {
			case lines <- in.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	all := ""
	until := func(what string, done func() bool) {
		t.Helper()
		for !done() {
			select {
			case s, ok := <-lines:
				if !ok {
					t.Fatalf("%s: the stream ended: %s", what, all)
				}
				all += s + "\n"
			case <-ctx.Done():
				t.Fatalf("%s: %s", what, all)
			}
		}
	}
	until("the first list", func() bool { return strings.Contains(all, x.firingA) })
	// The one of B ends first, and later that of A.
	r.Offset(tenants.NodeB, 0)
	r.Evaluate(90 * time.Second)
	r.Offset(tenants.NodeA, 0)
	r.Evaluate(90 * time.Second)
	until("the end of an alert", func() bool {
		last := all[strings.LastIndex(all, "event: alerts")+1:]
		return strings.Contains(last, tenants.TrunkA) && !strings.Contains(last, x.firingA)
	})
	if y := leak(all); y != "" || strings.Contains(all, x.firingB) || strings.Contains(all, asHTML) {
		t.Errorf("the stream has what is of B, or HTML of a name: %q", all)
	}
}
