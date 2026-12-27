// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// agent enrolls a node that sends data.
func agent(t *testing.T, r *webrig.Rig, id string) {
	t.Helper()
	until := r.Clock.Now().Add(80 * 24 * time.Hour)
	if err := r.NodeStore.Enroll(id, state.Cert{Serial: "01", NotAfter: until}, r.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.Nodes.Update(id, nodes.KindAgent, nodes.AuthCertificate, func(n *nodes.Status) {
		n.Connection, n.LastDataAt, n.Cert = nodes.Connected, r.Clock.Now(), &nodes.Cert{Serial: "01", NotAfter: until}
		n.Clock = &nodes.Clock{OffsetNS: -48_000_000, Source: "measured", Confidence: 1}
		n.Drops = map[string]uint64{"kernel": 1200, "queue_full": 3}
	})
}

func hepSource(r *webrig.Rig, v url.Values) string {
	return r.URL + "/nodes/hep-source?" + v.Encode()
}

var hexKey = regexp.MustCompile(`^[0-9a-f]{48}$`)

// The five scenarios of the story, in both languages and themes.
//
// Requirements: 005/FR-005, 005/FR-014, 005/FR-016, 005/FR-022
func TestAdministration(t *testing.T) {
	r := webrig.Start(t, "")
	r.Nodes.HEPPacket("old-pbx", 7, nodes.AuthNone, r.Clock.Now())
	for _, x := range []struct {
		lang                                 string
		dark                                 bool
		shown, nothing, revoked, notice, sys string
	}{
		{"en", false, "It was shown once.", "Nothing was created", "Revoked", "Data was dropped", "System"},
		{"en", true, "It was shown once.", "Nothing was created", "Revoked", "Data was dropped", "System"},
		{"es", false, "Se mostró una vez.", "No se creó nada", "Revocado", "Se descartaron datos", "Sistema"},
		{"es", true, "Se mostró una vez.", "No se creó nada", "Revocado", "Se descartaron datos", "Sistema"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			id := "edge-" + name
			agent(t, r, id)
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Zone: "America/Buenos_Aires"})
			fits := func(what string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", what, wide)
				}
				browser.Accessible(t, p)
				shot(p, "admin-"+what+"-"+name)
			}

			// 1: the command once, copied, and not after "back".
			p.Go(r.URL + "/nodes")
			fits("nodes")
			p.Click("#add-agent summary")
			p.Type("#node", "new-"+name)
			fits("enroll")
			p.Follow("#enroll button")
			command := p.Text("#command")
			if !strings.HasPrefix(command, "sudo aztarn agent enroll --collector ") || !strings.Contains(command, " --token ") {
				t.Errorf("the command is %q", command)
			}
			fits("token")
			browser.Eval[bool](p, `navigator.clipboard.writeText = async (x) => { window.copied = x; }, true`)
			p.Click(`[data-copy=command]`)
			p.Until(`window.copied === document.getElementById("command").textContent`)
			p.Go(r.URL + "/nodes")
			browser.Eval[bool](p, `history.back(), true`)
			p.Until(`document.readyState === "complete" && (document.getElementById("command") !== null || !location.pathname.endsWith("/nodes"))`)
			token := command[strings.LastIndex(command, " ")+1:]
			if got := browser.Eval[string](p, `document.documentElement.outerHTML`); strings.Contains(got, token) {
				t.Error("the token is there after back")
			}
			if browser.Eval[bool](p, `document.getElementById("command") !== null`) && p.Text("#command") != x.shown {
				t.Errorf("after back: %q", p.Text("#command"))
			}

			// 2: the command of heplify, with a key that only the browser has.
			p.Go(r.URL + "/nodes")
			p.Follow("#add-hep")
			fits("hep-form")
			p.Type("#name", "edge-proxy")
			p.Type("#addresses", "192.0.2.10")
			p.Follow("#hep-form button")
			p.Until(`!document.getElementById("key-made").hidden`)
			keys := browser.Eval[[]string](p, `[...document.querySelectorAll("[data-secret]")].map((x) => x.textContent)`)
			if len(keys) != 3 || !hexKey.MatchString(keys[0]) || keys[0] != keys[1] || keys[1] != keys[2] {
				t.Fatalf("the keys are %q", keys)
			}
			if got := p.Text("#command"); !strings.HasPrefix(got, "sudo heplify -i any -m SIPRTCP -hs 127.0.0.1:9064 -hi 2001 -nt udp -hp ") || !strings.HasSuffix(got, keys[0]) {
				t.Errorf("the command is %q", got)
			}
			if !strings.Contains(p.Text("#nothing-made"), x.nothing) || !strings.Contains(p.Text("#config"), "/etc/aztarn/hep-edge-proxy.key") {
				t.Error("the page does not say that nothing was created")
			}
			if browser.Eval[bool](p, `performance.getEntries().some((x) => x.name.includes(document.querySelector("[data-secret]").textContent))`) || strings.Contains(p.URL()+r.Logs(), keys[0]) {
				t.Error("the key left the browser")
			}
			fits("hep")

			// 3: revoked after a question with the name.
			p.Go(r.URL + "/nodes")
			p.Follow(`a[href="/nodes/` + id + `/revoke"]`)
			if p.Text("#node") != id || !strings.Contains(p.Text("#revoke button"), id) || r.NodeStore.Revoked(id) {
				t.Errorf("the question is about %q", p.Text("#node"))
			}
			fits("revoke")
			p.Follow("#revoke button")
			at(t, p, r.URL+"/nodes")
			if !r.NodeStore.Revoked(id) || !strings.Contains(p.Text("#nodes"), x.revoked) {
				t.Error("not revoked")
			}

			// 5: a notice on any screen, with its detail.
			r.Events.Add(observe.Event{Type: observe.EventCapReached, Subject: "limits.active_calls", Value: 50001, Threshold: 50000, Unit: "items", At: r.Clock.Now()})
			p.Go(r.URL + "/live")
			if got := p.Text(`[data-notice=events]`); !strings.Contains(got, x.notice) {
				t.Errorf("the notice is %q", got)
			}
			p.Click(`[data-notice=events] a`)
			p.Until(`location.pathname === "/system" && document.querySelector("#events tbody tr") !== null`)
			if p.Text("h1") != x.sys || !strings.Contains(p.Text("#events"), "limits.active_calls") {
				t.Errorf("%q: %q", p.Text("h1"), p.Text("#events"))
			}
			fits("system")
			r.Clock.Forward(10 * time.Second)
		})
	}

	// 4: neither offered nor accepted without the permission.
	t.Run("viewer", func(t *testing.T) {
		_, secret := r.Token("viewer", []access.Permission{access.ViewCalls})
		p := browser.Open(t, browser.Options{})
		p.Go(r.URL + "/nodes")
		signIn(p, secret)
		at(t, p, r.URL+"/nodes")
		if browser.Eval[bool](p, `document.querySelector("#add-agent, #add-hep, [data-notice], a[href^='/system'], a[href$='/revoke']") !== null`) {
			t.Error("the page offers what it cannot do")
		}
		p.Allow("403")
		for _, path := range []string{"/system", "/nodes/hep-source", "/nodes/edge-en-light/revoke"} {
			p.Go(r.URL + path)
			if got := p.Text("main"); !strings.Contains(got, "AZ-1321") {
				t.Errorf("%s: %q", path, got)
			}
		}
	})
}

// Requirements: 005/FR-006
func TestAdministrationOnSmallScreens(t *testing.T) {
	r := webrig.Start(t, "")
	long := strings.Repeat("node-", 12) + "last"
	agent(t, r, long)
	r.Events.Add(observe.Event{Type: observe.EventWriteQueueFull, Subject: "writeq", Value: 2, Threshold: 1, Unit: "bytes", At: r.Clock.Now()})
	for _, width := range []int{390, 1024, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			for name, address := range map[string]string{
				"nodes": r.URL + "/nodes", "revoke": r.URL + "/nodes/" + long + "/revoke", "system": r.URL + "/system",
				"hep": hepSource(r, url.Values{"name": {long}, "addresses": {"2001:db8::/64, 192.0.2.10, 198.51.100.0/28"}, "transport": {"tls"}}),
			} {
				p.Go(address)
				if name == "nodes" {
					p.Click("#add-agent summary")
				}
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", name, wide)
				}
				browser.Accessible(t, p)
				shot(p, fmt.Sprintf("admin-%s-%d", name, width))
			}
			p.Go(r.URL + "/nodes")
			p.Click("#add-agent summary")
			p.Follow("#enroll button")
			if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
				t.Errorf("token: wider than the window: %q", wide)
			}
			shot(p, fmt.Sprintf("admin-token-%d", width))
			r.Clock.Forward(10 * time.Second)
		})
	}
}

// Without script the person writes the key.
//
// Requirements: 005/FR-014
func TestAdministrationWithoutScript(t *testing.T) {
	r := webrig.Start(t, "")
	p := searching(t, r, browser.Options{NoScript: true})
	p.Go(r.URL + "/nodes")
	p.Click("#add-agent summary")
	p.Follow("#enroll button")
	if !strings.Contains(p.Text("#command"), " --token ") {
		t.Error("no command")
	}
	p.Go(hepSource(r, url.Values{"name": {"p"}, "addresses": {"192.0.2.10"}}))
	if got := p.Text("main"); !strings.Contains(p.Text("#command"), "-hp KEY") || !strings.Contains(got, "openssl rand -hex 24") {
		t.Errorf("%q", got)
	}
}
