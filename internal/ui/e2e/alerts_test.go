// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	// streaming is while the list of alerts gets its changes.
	streaming = `document.getElementById("current").hidden && document.querySelector("#alerts") !== null`
	// unasked are the elements with the color of a severity that are not one:
	// only an administrator gives a color, with a threshold.
	unasked = `[...document.querySelectorAll("main *")].filter((x) => x.checkVisibility() && !x.closest(".crossed") && /^rgb\((196, 36, 27|224, 54, 44|140, 91, 0|255, 154, 146|242, 192, 92|240, 85, 75)\)$/.test(getComputedStyle(x).color)).map((x) => x.outerHTML.slice(0, 120))`
)

// alerting has a destination that answers, and three nodes.
func alerting(t *testing.T) (*webrig.Rig, *receivers.Webhook) {
	t.Helper()
	const secret = "a secret of the tests, with 32 characters"
	hook := receivers.NewWebhook(secret, false)
	t.Cleanup(hook.Close)
	t.Setenv("ALERTS_SECRET", secret)
	r := webrig.Start(t, "", func(c *config.Config) {
		c.Alerts.Destinations = []config.AlertDestination{{Name: "chat", Kind: config.KindWebhook, URL: hook.URL + "/alerts", AllowUnencrypted: true, SecretEnv: "ALERTS_SECRET"}}
	})
	for _, n := range []string{"edge-a", "edge-b", "edge-c"} {
		r.Offset(n, 0)
	}
	return r, hook
}

func clocks(name string) definitions.AlertRule {
	return definitions.AlertRule{Name: name, Enabled: true, Type: definitions.AlertClockOffset, Severity: "warning", For: new(60), RecoverAfter: new(60), Note: "Look at the clock."}
}

// From a rule of the product to its alert and the test of its destination.
//
// Requirements: 009/FR-003, 009/FR-012, 009/FR-013, 009/FR-017, 009/FR-026
func TestAlerts(t *testing.T) {
	r, hook := alerting(t)
	for _, x := range []struct {
		lang, state string
		dark        bool
	}{{"en", "Nothing sent yet", false}, {"es", "Responde", true}, {"en", "Answers", true}, {"es", "Responde", false}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1000})
			see := func(what string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", what, wide)
				}
				if odd := browser.Eval[[]string](p, unasked); len(odd) != 0 {
					t.Errorf("%s: the color of a severity: %q", what, odd)
				}
				browser.Accessible(t, p)
				shot(p, "alerts-"+what+"-"+name)
				r.Clock.Forward(3 * time.Second)
			}
			p.Do(blur())
			p.Press("ge")
			p.Until(`location.pathname === "/alerts" && document.readyState === "complete"`)
			see("before")
			p.Go(r.URL + "/alerts/rules")
			p.Follow("#add")
			see("templates")
			p.Follow(`a[href*="template=clock_offset"]`)
			p.Do(clear("#name"))
			p.Type("#name", "Clocks "+name)
			p.Do(clear("#hold"))
			p.Type("#hold", "1")
			p.Do(clear("#recover"))
			p.Type("#recover", "1")
			p.Click(`input[name=destination][value=chat]`)
			see("rule")
			p.Follow("#save")
			at(t, p, r.URL+"/alerts/rules?saved=1")
			see("rules")

			// The alert comes by itself, and what had the focus keeps it.
			p.Go(r.URL + "/alerts")
			p.Until(streaming)
			hook.Got() // those until now
			r.Offset("edge-a", 700*time.Millisecond)
			r.Evaluate(90 * time.Second)
			p.Until(`document.querySelectorAll("#active [data-row]").length === 1 && document.getElementById("alert-count").textContent.includes("1")`)
			p.Do(focusOn("#active [data-row] a"))
			kept := browser.Eval[string](p, `document.activeElement.getAttribute("href")`)
			r.Offset("edge-b", -900*time.Millisecond)
			r.Evaluate(90 * time.Second)
			p.Until(`document.querySelectorAll("#active [data-row]").length === 2`)
			if now := browser.Eval[string](p, `document.activeElement.getAttribute("href")`); now != kept || kept == "" {
				t.Errorf("the focus went from %q to %q", kept, now)
			}
			see("active")
			r.Until("the notifications", func() bool { return len(hook.Got()) > 0 })
			p.Press(kb.Enter)
			p.Until(`location.pathname === "` + kept + `" && document.readyState === "complete"`)
			see("one")

			p.Go(r.URL + "/alerts/destinations")
			p.Follow(`[data-destination=chat] button`)
			if got := p.Text("#result"); !strings.Contains(got, "chat") {
				t.Errorf("the test: %q", got)
			}
			see("destinations")

			// It ends by itself too.
			p.Go(r.URL + "/alerts")
			p.Until(streaming)
			r.Offset("edge-a", 0)
			r.Offset("edge-b", 0)
			r.Evaluate(90 * time.Second)
			p.Until(`document.getElementById("no-alerts") !== null && document.getElementById("alert-count").hidden`)
			p.Go(r.URL + "/alerts/history")
			if n := browser.Eval[int](p, `document.querySelectorAll("#past [data-row]").length`); n < 2 {
				t.Errorf("%d in the history", n)
			}
			see("history")
			p.Go(r.URL + "/alerts/rules")
			p.Follow("#alert-rules [data-rule] a")
			p.Follow("#remove button")
		})
	}
}

// A narrow window, and a browser without scripts.
//
// Requirements: 009/FR-026
func TestAlertsNarrowAndWithoutScripts(t *testing.T) {
	r, _ := alerting(t)
	rule := r.AlertRules(clocks("A name of a rule that is as long as somebody could need it"), definitions.AlertRule{Name: "One way", Enabled: true, Type: definitions.AlertMetric, Parameters: definitions.AlertParameters{Metric: "one_way"}, Warning: new(3.0), Critical: new(10.0), Destinations: []string{"chat"}})
	r.Offset("edge-a", 700*time.Millisecond)
	r.Evaluate(90 * time.Second)
	alert := r.Alerts.Alerts()[0].ID
	pages := []string{"/alerts", "/alerts/" + alert, "/alerts/history", "/alerts/silences?node=edge-a", "/alerts/rules", "/alerts/rules?rule=" + rule[0], "/alerts/rules/edit", "/alerts/rules/edit?rule=" + rule[1], "/alerts/setup", "/alerts/destinations"}
	for _, x := range []struct {
		name string
		o    browser.Options
	}{{"narrow", browser.Options{Width: 360, Height: 900}}, {"dark", browser.Options{Width: 360, Height: 900, Dark: true, Lang: "es"}}, {"without-scripts", browser.Options{NoScript: true}}} {
		t.Run(x.name, func(t *testing.T) {
			p := searching(t, r, x.o)
			for i, path := range pages {
				p.Go(r.URL + path)
				if x.o.NoScript {
					shot(p, fmt.Sprintf("alerts-%s-%d", x.name, i))
					continue
				}
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", path, wide)
				}
				browser.Accessible(t, p)
				shot(p, fmt.Sprintf("alerts-%s-%d", x.name, i))
				r.Clock.Forward(3 * time.Second)
			}
			if !x.o.NoScript {
				return
			}
			p.Go(r.URL + "/alerts")
			if got := p.Text("main"); !strings.Contains(got, "load the page again") || !strings.Contains(got, "edge-a") {
				t.Errorf("without scripts: %q", got)
			}
			p.Go(r.URL + "/alerts/rules/edit?rule=" + rule[1])
			p.Do(clear("#warning"))
			p.Type("#warning", "4")
			p.Follow("#save")
			at(t, p, r.URL+"/alerts/rules?saved=1")
			if w := r.Definitions.Current().Document().AlertRule(rule[1]).Warning; *w != 4 {
				t.Errorf("the threshold is %v", *w)
			}
		})
	}
}

// Whoever has limits sees no trace of the rest, also when it changes.
//
// Requirements: 009/FR-023
func TestAlertsOfSomebodyWithLimits(t *testing.T) {
	r, _ := alerting(t)
	r.AlertRules(clocks("Clocks"))
	ann := r.Person("ann", accounts.Limits{Nodes: []string{"edge-a"}}, accounts.RoleOperator)
	p := browser.Open(t, browser.Options{Lang: "en"})
	enter(p, r, ann)
	p.Go(r.URL + "/alerts")
	p.Until(streaming)
	r.Offset("edge-b", 700*time.Millisecond)
	r.Evaluate(90 * time.Second)
	r.Offset("edge-a", 700*time.Millisecond)
	r.Evaluate(90 * time.Second)
	p.Until(`document.querySelectorAll("#active [data-row]").length === 1`)
	if got := p.Text("body"); strings.Contains(got, "edge-b") || strings.Contains(p.Text("#alert-count"), "2") {
		t.Errorf("%q", got)
	}
}
