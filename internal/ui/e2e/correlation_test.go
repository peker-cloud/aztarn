// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// marks are the texts of the marks of legs in a list.
const marks = `[...document.querySelectorAll("a.legs")].map((x) => x.textContent.trim())`

// The mark of a whole call appears in live by itself, and leads to it, to
// its legs and to those that are stored.
//
// Requirements: 007/FR-025, 007/FR-026
func TestLegsMark(t *testing.T) {
	for _, x := range []struct{ lang, two, three string }{{"en", "2 legs", "3 legs"}, {"es", "2 legs", "3 legs"}} {
		t.Run(x.lang, func(t *testing.T) {
			r := quick(t)
			at := r.Clock.Now()
			// Those that go on, and two more with the same identifier.
			legs := slices.Delete(webrig.Transferred("mark"), 1, 2)
			for i := range 2 {
				l := webrig.Recorder(fmt.Sprintf("mark-%d", i))
				l.More = legs[0].More
				l.Dst = fmt.Sprintf("192.0.2.8%d:5060", i)
				legs = append(legs, l)
			}
			p := watching(t, r, browser.Options{Lang: x.lang, Dark: x.lang == "es"})
			until := func(js string) {
				t.Helper()
				r.Until(js, func() bool { r.Clock.Forward(time.Second); return browser.Eval[bool](p, js) })
			}
			ids := r.PlayLegs(at, legs[:2])
			until(marks + `.join() === "` + x.two + `,` + x.two + `"`)
			ids = append(ids, r.PlayLegs(at, legs[2:3])...)
			until(marks + `.join() === "` + strings.Repeat(x.three+",", 2) + x.three + `"`)
			browser.Accessible(t, p)
			shot(p, "mark-live-"+x.lang)

			// The legs of a whole call: another call is not there, and one that
			// joins them is.
			q := url.QueryEscape("group:" + ids[0])
			p.Go(r.URL + "/live?q=" + q)
			p.Until(connected + ` && document.querySelectorAll("#rows tr").length === 3`)
			ring(r, "other@example.com")
			ids = append(ids, r.PlayLegs(at, legs[3:])...)
			until(fmt.Sprintf(`document.querySelectorAll("#rows tr").length === 4 && %s !== null`, row(ids[3])))

			r.EndLegs(at, legs)
			r.Until("the legs in the storage", func() bool {
				r.Clock.Forward(5 * time.Second)
				p.Go(r.URL + "/search?last=1h&q=" + q)
				return browser.Eval[int](p, `document.querySelectorAll("tbody tr[data-row]").length`) == 4 && browser.Eval[int](p, marks+`.length`) == 4
			})
			browser.Accessible(t, p)
			shot(p, "mark-search-"+x.lang)
			p.Follow("a.legs")
			p.Until(drawn)
		})
	}
}

// The settings: a change is in use for the next call, and a header is
// ignored for a trunk.
//
// Requirements: 007/FR-014, 007/FR-015, 007/FR-023
func TestCorrelationSettings(t *testing.T) {
	for _, x := range []struct {
		lang      string
		dark      bool
		kept, now string
	}{
		{"en", false, "The settings are saved", "Saved now: 15"},
		{"en", true, "The settings are saved", "Saved now: 15"},
		{"es", false, "La configuración está guardada", "Guardado ahora: 15"},
		{"es", true, "La configuración está guardada", "Guardado ahora: 15"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			r := quick(t)
			d := r.Definitions.Current().Document().Clone()
			d.Trunks = []definitions.Trunk{{Name: "carrier-a", Matches: []definitions.Match{{Network: "192.0.2.10/32"}}}}
			if _, err := r.Definitions.Change(d.Version, "test", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
				t.Fatal(err)
			}
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1600})
			seen := func(shown string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", shown, wide)
				}
				browser.Accessible(t, p)
				shot(p, "correlation-"+shown+"-"+name)
			}
			linked := func(call string) bool {
				at := r.Clock.Now()
				a := webrig.Message{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: call + "-a@example.com", CSeq: "1 INVITE", More: []string{"X-Call-Ref: " + call}}
				b := webrig.Message{At: at.Add(100 * time.Millisecond), First: a.First, CallID: call + "-b@example.com", CSeq: "1 INVITE", More: a.More, Src: "192.0.2.50:5060"}
				r.Play(a, b)
				r.Live(a.CallID, 1)
				id := r.Live(b.CallID, 1)
				row, _, _ := r.Index.Find(id)
				for range 20 {
					r.Clock.Forward(time.Second)
					if s := r.Hub.Sizes([]*live.IndexRow{row}, access.Everything()); len(s) == 1 {
						return true
					}
					time.Sleep(20 * time.Millisecond) //aztarn:allow-sleep nothing says that two calls are not linked
				}
				return false
			}
			if linked("before") {
				t.Error("linked by a header that is not in the settings")
			}
			p.Go(r.URL + "/correlation/settings")
			seen("settings")
			into(p, "headers", "X-CID\nX-Call-Ref")
			p.Follow("#save")
			if got := p.Text("#kept"); !strings.Contains(got, x.kept) {
				t.Errorf("saved: %q", got)
			}
			if !linked("after") {
				t.Error("the header is not in use")
			}
			into(p, "headers", "X-CID\nX-Call-Ref ignore=carrier-a")
			p.Follow("#save")
			if linked("ignored") {
				t.Error("linked by a header that is ignored for the trunk")
			}

			// Two windows: the second one does not write over the first.
			d = r.Definitions.Current().Document().Clone()
			d.Correlation.Fingerprint.Margin = new(15)
			if _, err := r.Definitions.Change(d.Version, "another person", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
				t.Fatal(err)
			}
			into(p, "fingerprint_margin", "20")
			p.Follow("#save")
			if got := p.Text("#fingerprint_margin-now"); got != x.now || browser.Eval[string](p, `document.getElementById("fingerprint_margin").value`) != "20" {
				t.Errorf("the other value is %q", got)
			}
			seen("conflict")
		})
	}
}

// The platforms with their state: one that is connected, one that refuses the
// account, and a program that sent pairs.
//
// Requirements: 007/FR-008, 007/FR-018
func TestSources(t *testing.T) {
	const secret = "secret-of-the-platform"
	pbx := func(answer string) string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				t.Cleanup(func() { c.Close() })
				fmt.Fprint(c, "Asterisk Call Manager/9.0.0\r\n"+answer)
			}
		}()
		return l.Addr().String()
	}
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	r := webrig.Start(t, "", func(c *config.Config) {
		c.Correlation.Platforms = []config.Platform{
			{Name: "pbx-a", Address: pbx("Response: Success\r\n\r\nEvent: Newstate\r\nUniqueid: 1\r\n\r\n"), Insecure: true, User: "monitor", SecretFile: file},
			{Name: "pbx-b", Address: pbx("Response: Error\r\nMessage: Authentication failed <b>\r\n\r\n"), Insecure: true, User: "monitor", SecretFile: file},
		}
	})
	r.Until("both answers", func() bool {
		s := r.CorrelationStatus().Sources
		return len(s) == 2 && s[0].LastDataAt != nil && s[1].State == "refused"
	})
	r.SendPairs("contact-center", [][2]string{{"one@example.com", "two@example.com"}})
	for _, x := range []struct {
		lang string
		want []string
	}{
		{"en", []string{"pbx-a Connected", "pbx-b RefusedAuthentication failed <b>", "contact-center Sends pairs"}},
		{"es", []string{"pbx-a Conectada", "pbx-b RechazadaAuthentication failed <b>", "contact-center Envía pares"}},
	} {
		t.Run(x.lang, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.lang == "es", Height: 1600})
			p.Go(r.URL + "/correlation/settings")
			got := browser.Eval[[]string](p, `[...document.querySelectorAll("#sources tbody tr")].map((x) => x.cells[0].textContent + " " + x.cells[1].textContent)`)
			if !slices.Equal(got, x.want) {
				t.Errorf("%q, want %q", got, x.want)
			}
			if strings.Contains(p.Text("main"), secret) {
				t.Error("the secret is on the page")
			}
			browser.Accessible(t, p)
			shot(p, "sources-"+x.lang)
		})
	}
}
