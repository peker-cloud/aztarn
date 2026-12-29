// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command screenshots writes the images of the user guide (`make
// screenshots`, spec 012 FR-012): each page of a list, from a collector with
// the golden calls, in both languages and both themes, as
// docs/{en,es}/images/<page>.png and <page>-dark.png. The golden calls have
// only documentation addresses and fictitious numbers, and the clock of the
// collector stands just after them, so the same code gives the same images on
// the same computer, except the key of a new second factor. Exit 0 written, 1 something failed.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/ldap"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
	"github.com/peker-cloud/aztarn/internal/testkit/stage"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// image is one entry of the list.
type image struct {
	name string
	show func(*browser.Page, *webrig.Rig)
}

const (
	drawnSearch = `document.querySelectorAll("tbody tr").length > 0`
	drawnCall   = `document.querySelector(".hop")`
)

// images are all the images, in the order in which a visit reaches them: the
// first one is before signing in.
var images = []image{
	{"sign-in", nil},
	{"search", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/search?" + url.Values{"q": {"node:node-a"}, "from": {"2026-01-15T09:30:00Z"}, "to": {"2026-01-15T10:10:00Z"}}.Encode())
		p.Until(drawnSearch)
	}},
	{"deep-search", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/deep-searches?" + url.Values{"text": {"tag="}, "header": {"To"}, "code": {"200"}, "from": {"2026-01-15T09:30:00Z"}, "to": {"2026-01-15T10:10:00Z"}}.Encode())
		p.Follow("#deep-form button.primary")
		p.Until(`document.getElementById("progress").value === 1 && document.querySelector("#matches tr")`)
	}},
	{"nodes", func(p *browser.Page, r *webrig.Rig) {
		connected(r)
		p.Go(r.URL + "/nodes")
	}},
	{"hep-source", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/nodes/hep-source?" + url.Values{"name": {"edge-proxy"}, "addresses": {"192.0.2.10"}, "interface": {"eth0"}, "server": {"192.0.2.5:9064"}}.Encode())
		p.Until(`!document.getElementById("key-made").hidden`)
	}},
	{"system", func(p *browser.Page, r *webrig.Rig) {
		r.Events.Add(observe.Event{Type: observe.EventClockOffset, Subject: "edge-b", Value: 812, Threshold: 500, Unit: "ms", At: r.Clock.Now()})
		p.Go(r.URL + "/system")
	}},
	{"preferences", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/preferences") }},
	{"compare", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/compare?" + url.Values{"a": {r.Calls["busy"][0].String()}, "b": {r.Calls["codec-change"][0].String()}}.Encode())
	}},
	{"call-detail", func(p *browser.Page, r *webrig.Rig) { openCall(p, r, "three-node-skew-50ms") }},
	{"call-detail-raw", func(p *browser.Page, r *webrig.Rig) {
		openCall(p, r, "three-node-skew-50ms")
		p.Click(".hop .when")
		p.Until(`document.querySelector("#raw pre")?.textContent.startsWith("INVITE ")`)
	}},
	{"call-detail-media", func(p *browser.Page, r *webrig.Rig) {
		openCall(p, r, "two-points-loss-between")
		scrollTo(p, "#streams")
	}},
	{"call-detail-series", func(p *browser.Page, r *webrig.Rig) {
		openCall(p, r, "two-points-loss-between")
		p.Until(`document.querySelector("#series > svg")`)
		scrollTo(p, "#series")
	}},
	{"diagnostics", func(p *browser.Page, r *webrig.Rig) {
		openCall(p, r, "two-points-loss-between")
		scrollTo(p, "#diagnostics")
	}},
	{"diagnostics-suggestions", func(p *browser.Page, r *webrig.Rig) {
		assistance(p, r, "suggestions")
		openCall(p, r, "two-points-loss-between")
		browser.Eval[bool](p, `(document.querySelector("#diagnostics details.suggested, #diagnostics .suggested details").open = true)`)
		scrollTo(p, "#diagnostics")
	}},
	{"findings", func(p *browser.Page, r *webrig.Rig) {
		assistance(p, r, "")
		p.Go(r.URL + "/findings?last=7d")
	}},
	{"rules", func(p *browser.Page, r *webrig.Rig) {
		assistance(p, r, "")
		p.Go(r.URL + "/rules")
	}},
	{"rule", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/rules/media.loss") }},
	{"call-legs", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/calls/" + legs(r)[0])
		p.Until(drawnCall)
		browser.Eval[bool](p, `(document.getElementById("evidence").open = true)`)
		scrollTo(p, "#legs")
	}},
	{"whole-call", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/calls/" + legs(r)[0] + "/whole")
		p.Until(drawnCall)
	}},
	{"linked-legs", func(p *browser.Page, r *webrig.Rig) {
		legs(r)
		p.Go(r.URL + "/correlation")
	}},
	{"correlation-settings", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/correlation/settings") }},
}

// people are the images of the accounts, for an administrator.
var people = []image{
	{"account-factor", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/account/second-factor") }},
	{"account", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/account") }},
	{"users", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/users") }},
	{"user", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/users")
		p.Follow("#users tbody tr:nth-child(3) a")
	}},
	{"tokens", func(p *browser.Page, r *webrig.Rig) {
		programs(r)
		p.Go(r.URL + "/tokens")
	}},
	{"token-owner", func(p *browser.Page, r *webrig.Rig) {
		programs(r)
		p.Go(r.URL + "/tokens")
		p.Follow("#tokens tbody tr:nth-child(1) a")
		browser.Eval[any](p, `(() => { const s = document.querySelector("#owner"); s.value = s.options[s.options.length - 1].value; return null })()`)
		p.Follow("#choose-owner button")
	}},
	{"alerts-setup", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/alerts/setup") }},
	{"roles", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/roles") }},
	{"sso", func(p *browser.Page, r *webrig.Rig) {
		if len(r.Accounts.Mappings()) == 0 {
			r.Map(webrig.OIDC, "voice-support", accounts.Limits{}, accounts.RoleOperator)
			r.Map(webrig.LDAP, ldap.Group("noc"), accounts.Limits{Nodes: []string{"node-a", "node-b"}}, accounts.RoleViewer)
		}
		p.Go(r.URL + "/sso")
		p.Type("#test-"+webrig.LDAP, "elena")
		p.Follow("#providers tr:has(#test-" + webrig.LDAP + ") button")
	}},
}

// busy are the images of a collector with trunks and a day of traffic.
var busy = []image{
	{"live", func(p *browser.Page, r *webrig.Rig) {
		talk(r)
		p.Go(r.URL + "/live")
		p.Until(`document.getElementById("current").hidden`)
	}},
	{"quality", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/quality?step=1h&last=12h") }},
	{"quality-trend", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/quality/trend?trunk=carrier-b") }},
	{"concurrency", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/concurrency?last=24h&step=15m&compare=0") }},
	{"trunks", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/trunks") }},
	{"tenants", func(p *browser.Page, r *webrig.Rig) {
		customers(r)
		p.Go(r.URL + "/tenants")
	}},
	{"audit", func(p *browser.Page, r *webrig.Rig) {
		customers(r)
		p.Go(r.URL + "/calls/" + r.Calls["busy"][0].String())
		p.Go(r.URL + "/audit")
	}},
}

// watch are the images of the alerts, for an administrator.
var watch = []image{
	{"alerts", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/alerts")
		p.Until(`document.getElementById("current").hidden`)
	}},
	{"alert", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/alerts")
		p.Follow("#active [data-row]:last-child a")
	}},
	{"alert-rules", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/alerts/rules") }},
	{"alert-rule", func(p *browser.Page, r *webrig.Rig) {
		p.Go(r.URL + "/alerts/rules/edit?rule=" + r.Definitions.Current().Document().Alerts.Rules[1].ID)
		p.Follow("#see")
		scrollTo(p, "#preview")
	}},
	{"alerts-silences", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/alerts/silences") }},
	{"alerts-history", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/alerts/history") }},
	{"alerts-destinations", func(p *browser.Page, r *webrig.Rig) { p.Go(r.URL + "/alerts/destinations") }},
}

// watched has alerts about trunks and about a node, one that ended and a
// silence.
func watched(r *webrig.Rig) {
	r.Clock.Forward(5 * time.Hour)
	r.Traffic()
	connected(r)
	minute := new(60)
	ids := r.AlertRules(
		definitions.AlertRule{Name: "One-way media by trunk", Enabled: true, Type: "metric", Parameters: definitions.AlertParameters{Metric: "one_way"}, By: "trunk", Window: 300, For: minute, RecoverAfter: minute, Warning: new(3.0), Critical: new(10.0), Destinations: []string{"chat"}, Note: "Tell the carrier which calls, with the link."},
		definitions.AlertRule{Name: "Server responses (5xx) by trunk", Enabled: true, Type: "codes", Parameters: definitions.AlertParameters{Codes: []string{"5xx"}, Share: true}, By: "trunk", Window: 1800, MinimumCalls: 20, Warning: new(10.0), Critical: new(30.0), Destinations: []string{"chat"}},
		definitions.AlertRule{Name: "NER by trunk", Enabled: true, Type: "metric", Parameters: definitions.AlertParameters{Metric: "ner"}, By: "trunk", Window: 300, For: minute, RecoverAfter: minute, Warning: new(90.0), Critical: new(80.0), Destinations: []string{"chat"}, Schedule: []definitions.AlertSchedule{{Days: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, From: "00:00", To: "00:00", Zone: "UTC"}}},
		definitions.AlertRule{Name: "Clocks of the nodes", Enabled: true, Type: definitions.AlertClockOffset, Severity: "warning", For: minute, RecoverAfter: minute},
		definitions.AlertRule{Name: "Attempts by destination group", Type: definitions.AlertDestinationSpike, Warning: new(3.0), Critical: new(10.0), Destinations: []string{"chat"}},
	)
	r.Offset("edge-a", 340*time.Millisecond)
	r.Evaluate(2 * time.Minute)
	r.Offset("edge-a", time.Millisecond)
	r.Evaluate(4 * time.Minute)
	now := r.Clock.Now()
	if _, err := r.Alerts.AddSilence(alerts.Silence{Rules: ids[3:4], Nodes: []string{"edge-b"}, StartsAt: now, EndsAt: now.Add(2 * time.Hour), Reason: "The NTP server of edge-b is being changed", CreatedBy: state.Actor{User: "bruno"}}, func(*alerts.Silence) error { return nil }); err != nil {
		panic(err)
	}
	var calls []*writeq.CallRecord
	for n := range 143 { // 125 of them through carrier-a
		at := r.Clock.Now().Add(-time.Duration(100+n) * time.Second)
		c := &writeq.CallRecord{
			CallID: fmt.Sprintf("watched-%d@example.com", n), FirstAt: at, LastAt: r.Clock.Now(), Nodes: []string{"edge-a"}, CountNode: new("edge-a"), Trunk: new("customer"), TrunkOut: new("carrier-a"), Destination: new("national"),
			FinalStatus: new(200), SetupMS: new(int64(1400)), AnswerAt: new(at.Add(8 * time.Second)), DurationMS: new(int64(92_000)), Outcome: new("answered"), MediaClass: new(writeq.MediaBoth), RTPFwd: &writeq.RTPTotals{Packets: 4600}, RTPRev: &writeq.RTPTotals{Packets: 4600},
		}
		if n%23 == 1 {
			c.MediaClass, c.RTPRev = new(writeq.MediaOneWay), nil
		}
		if n%8 == 0 {
			c.TrunkOut = new("carrier-b")
		}
		calls = append(calls, c)
	}
	r.Count(calls...)
	r.Evaluate(90 * time.Second)
}

// destinations of alerts are in the configuration.
func destinations(address string) func(*config.Config) {
	if err := os.Setenv("AZTARN_SCREENSHOTS_SECRET", secretOfAlerts); err != nil {
		panic(err)
	}
	return func(c *config.Config) {
		c.Alerts.Destinations = []config.AlertDestination{{Name: "chat", Kind: config.KindWebhook, URL: address, AllowUnencrypted: true, SecretEnv: "AZTARN_SCREENSHOTS_SECRET"}}
	}
}

const secretOfAlerts = "a secret of the images, 32 characters"

// programs makes the tokens of a team that begins with accounts, once.
func programs(r *webrig.Rig) {
	if slices.ContainsFunc(r.APITokens.List(false), func(t access.Token) bool { return t.Name == "wall display" }) {
		return
	}
	r.Token("maria", []access.Permission{access.ViewCalls, access.ViewRaw, access.ManageRules})
	r.Token("wall display", []access.Permission{access.ViewCalls})
}

// customers defines two tenants, once.
func customers(r *webrig.Rig) {
	d := r.Definitions.Current().Document()
	if len(d.Tenants) > 0 {
		return
	}
	next := d.Clone()
	next.Tenants = []definitions.Tenant{{Name: "acme", Label: "Acme", Trunks: []string{"carrier-a"}}, {Name: "globex", Label: "Globex", Trunks: []string{"carrier-b"}, Nodes: []string{"edge-b"}}}
	if _, err := r.Definitions.Change(d.Version, "ana", next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		panic(err)
	}
}

// asAdministrator adds the accounts, and returns how their administrator
// signs in.
func asAdministrator(r *webrig.Rig) func(*browser.Page, string) {
	ana := r.Person("ana", accounts.Limits{}, accounts.RoleAdmin)
	r.Person("bruno", accounts.Limits{}, accounts.RoleOperator)
	r.Person("carla", accounts.Limits{Nodes: []string{"edge-a"}}, accounts.RoleOperator, accounts.RoleListener)
	r.Person("diego", accounts.Limits{}, accounts.RoleViewer)
	return func(p *browser.Page, _ string) {
		p.Go(r.URL + "/sign-in")
		p.Type("#name", ana.Name)
		p.Type("#password", webrig.Password)
		browser.Eval[any](p, `(() => { const s = document.querySelector("#with"); if (s) s.value = ""; return null })()`)
		p.Follow("#person button.primary")
		p.Type("#code", r.Next(ana.Key))
		p.Follow("#step button.primary")
	}
}

// connected has two agents and a HEP source.
func connected(r *webrig.Rig) {
	now := r.Clock.Now()
	for i, id := range []string{"edge-a", "edge-b"} {
		until := now.Add(80 * 24 * time.Hour)
		if err := r.NodeStore.Enroll(id, state.Cert{Serial: "01", NotAfter: until}, now); err != nil {
			panic(err)
		}
		r.Nodes.Update(id, nodes.KindAgent, nodes.AuthCertificate, func(n *nodes.Status) {
			n.Connection, n.LastDataAt, n.Cert = nodes.Connected, now, &nodes.Cert{Serial: "01", NotAfter: until}
			n.Clock = &nodes.Clock{OffsetNS: int64(i*812+1) * 1_000_000, Source: "measured", Confidence: 1}
			n.Drops = map[string]uint64{"queue_full": uint64(3 * i)}
		})
	}
	r.Nodes.HEPPacket("edge-proxy", 2001, nodes.AuthHEPKey, now)
}

// played has the legs that each collector has got.
var played = map[*webrig.Rig][]string{}

// legs has a call of four legs, that two nodes saw.
func legs(r *webrig.Rig) []string {
	if ids := played[r]; ids != nil {
		return ids
	}
	at := r.Clock.Now()
	list := append(webrig.Transferred("a84b4c76e66710"), webrig.Recorder("a84b4c76e66710"))
	ids := r.PlayLegs(at, list)
	r.EndLegs(at, list)
	r.Resembles(at, ids[2], ids[3], 82)
	played[r] = ids
	return ids
}

// talk begins the calls in progress of the live panel, once.
func talk(r *webrig.Rig) {
	if rows, _ := r.Hub.Query(nil, access.Everything(), 1); len(rows) > 0 {
		return
	}
	for i, answers := range [][]string{{"200 OK"}, {"200 OK"}, {"100 Trying", "180 Ringing"}, {"100 Trying"}} {
		id, at := fmt.Sprintf("live-%d@example.com", i), r.Clock.Now().Add(-time.Duration(95-27*i)*time.Second)
		from, to := fmt.Sprintf("<sip:555010%d@example.com>;tag=a", i), fmt.Sprintf("<sip:555020%d@example.net>", i)
		r.Play(webrig.Message{Node: "edge-a", At: at, First: "INVITE sip:5550200@example.net SIP/2.0", CallID: id, CSeq: "1 INVITE", From: from, To: to})
		for n, x := range answers {
			r.Play(webrig.Message{Node: "edge-a", At: at.Add(time.Duration(n+1) * time.Second), Src: webrig.Bob, Dst: webrig.Alice, First: "SIP/2.0 " + x, CallID: id, CSeq: "1 INVITE", From: from, To: to + ";tag=b"})
		}
		r.Live(id, 1+len(answers))
		if answers[0] != "200 OK" {
			continue
		}
		a, b := fmt.Sprintf("192.0.2.10:%d", 4000+2*i), fmt.Sprintf("198.51.100.20:%d", 4000+2*i)
		r.PlayMedia(webrig.Media{Node: "edge-a", CallID: id, Src: a, Dst: b, At: at, SSRC: uint32(2*i + 1), Packets: 4650 - 1350*uint64(i)})
		r.PlayMedia(webrig.Media{Node: "edge-a", CallID: id, Src: b, Dst: a, At: at, SSRC: uint32(2*i + 2), Packets: []uint64{4648, 61}[i], Back: true})
	}
}

// assistance chooses how much the screens say beside the measurements; empty
// is what the installation has.
func assistance(p *browser.Page, r *webrig.Rig, level string) {
	p.Go(r.URL + "/preferences")
	browser.Eval[bool](p, `((e) => { e.value = "`+level+`"; e.dispatchEvent(new Event("change", { bubbles: true })); return true; })(document.getElementById("assistance"))`)
	p.Follow("main button.primary")
}

func scrollTo(p *browser.Page, selector string) {
	browser.Eval[bool](p, `(document.querySelector("`+selector+`").scrollIntoView({ block: "center" }), true)`)
}

func openCall(p *browser.Page, r *webrig.Rig, golden string) {
	p.Go(r.URL + "/calls/" + r.Calls[golden][0].String())
	p.Until(drawnCall)
}

func main() {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "screenshots:", err)
		os.Exit(1)
	}
	os.Exit(Run(root, os.Args[1:], os.Stdout, os.Stderr))
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run inside the repository")
		}
		dir = parent
	}
}

// Run writes the images. root is the repository root.
func Run(root string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("screenshots", flag.ContinueOnError)
	fs.SetOutput(stderr)
	docs := fs.String("docs", filepath.Join(root, "docs"), "directory with en/images and es/images")
	size := fs.String("size", "1440x900", "width and height of the window")
	only := fs.String("only", "", "names of images, separated by commas; all when empty")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	width, height, err := parseSize(*size)
	if err == nil {
		err = known(*only)
	}
	if err != nil {
		fmt.Fprintln(stderr, "screenshots:", err)
		return 1
	}
	defer browser.Stop()
	n := 0
	err = stage.Run(context.Background(), stderr, func(t testing.TB) {
		draw := func(r *webrig.Rig, administrator bool, images []image) {
			_, secret := r.Token("operator", nil)
			enter := signIn
			if administrator {
				enter = asAdministrator(r)
			}
			for _, lang := range []string{"en", "es"} {
				dir := filepath.Join(*docs, lang, "images")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				for _, dark := range []bool{false, true} {
					p := browser.Open(t, browser.Options{Lang: lang, Dark: dark, Width: width, Height: height, Calm: true})
					p.Go(r.URL + "/search")
					if images[0].show != nil {
						enter(p, secret)
					}
					for _, im := range images {
						if im.show != nil {
							im.show(p, r)
						}
						if *only == "" || contains(*only, im.name) {
							path := filepath.Join(dir, fileName(im.name, dark))
							if err := os.WriteFile(path, picture(p), 0o644); err != nil {
								t.Fatal(err)
							}
							n++
						}
						if im.show == nil {
							enter(p, secret)
						}
					}
					r.Clock.Forward(time.Minute) // below the limits of requests
				}
			}
		}
		corpus := filepath.Join(root, "testdata", "golden")
		if some(images, *only) {
			draw(webrig.Start(t, corpus), false, images)
		}
		if some(people, *only) {
			org := webrig.NewSSO(t)
			org.LDAP.Person("elena", "noc", "sales")
			r := webrig.Start(t, corpus, org.Config, destinations("https://hooks.example.com/aztarn"))
			org.Join(r)
			draw(r, true, people)
		}
		if some(busy, *only) {
			r := webrig.Start(t, corpus)
			r.Clock.Forward(5 * time.Hour) // away from the golden calls
			r.Traffic()
			draw(r, false, busy)
		}
		if some(watch, *only) {
			hook := receivers.NewWebhook(secretOfAlerts, false)
			defer hook.Close()
			r := webrig.Start(t, "", destinations(hook.URL+"/aztarn"))
			watched(r)
			draw(r, true, watch)
		}
	})
	if err != nil {
		fmt.Fprintln(stderr, "screenshots:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%d images in %s\n", n, *docs)
	return 0
}

// picture is what is seen, without the blinking caret of a field.
func picture(p *browser.Page) []byte {
	browser.Eval[bool](p, `(document.activeElement?.matches("input, textarea") && document.activeElement.blur(), document.fonts.ready.then(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true))))))`)
	return p.Image()
}

func fileName(name string, dark bool) string {
	if dark {
		name += "-dark"
	}
	return name + ".png"
}

func parseSize(s string) (width, height int, err error) {
	a, b, _ := strings.Cut(s, "x")
	width, e1 := strconv.Atoi(a)
	height, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || width < 320 || height < 200 || width > 8000 || height > 8000 {
		return 0, 0, fmt.Errorf("-size %q: want for example 1440x900", s)
	}
	return width, height, nil
}

func known(only string) error {
	if only == "" {
		return nil
	}
	var names []string
	for _, im := range slices.Concat(images, people, busy, watch) {
		names = append(names, im.name)
	}
	all := strings.Join(names, ",")
	for name := range strings.SplitSeq(only, ",") {
		if !contains(all, name) {
			return fmt.Errorf("-only %q: the images are %s", name, all)
		}
	}
	return nil
}

// some tells whether one of the images was asked for.
func some(images []image, only string) bool {
	return only == "" || slices.ContainsFunc(images, func(im image) bool { return contains(only, im.name) })
}

func signIn(p *browser.Page, secret string) {
	p.Type("#token", secret)
	p.Follow("button.primary")
}

func contains(list, name string) bool {
	for x := range strings.SplitSeq(list, ",") {
		if x == name {
			return true
		}
	}
	return false
}
