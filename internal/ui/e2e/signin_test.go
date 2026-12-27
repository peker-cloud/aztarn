// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

var operator = state.Actor{User: "root"}

// shot keeps what is seen in the directory UI_SHOTS, for a person to look
// at. Without it, it does nothing.
func shot(p *browser.Page, name string) {
	if dir := os.Getenv("UI_SHOTS"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, name+".png"), p.Image(), 0o600)
	}
}

// signIn fills in the form of the page that is open.
func signIn(p *browser.Page, secret string) {
	p.Type("#token", secret)
	p.Follow("button.primary")
}

func at(t *testing.T, p *browser.Page, want string) {
	t.Helper()
	if got := p.URL(); got != want {
		t.Errorf("at %s, want %s", got, want)
	}
}

// Requirements: 005/FR-009, 005/FR-021, 005/FR-028, 005/FR-029, 005/FR-033
func TestSignIn(t *testing.T) {
	r := webrig.Start(t, "")
	_, soon, err := r.APITokens.Create(access.NewToken{Name: "support desk", Permissions: access.Permissions, TTL: 10 * 24 * time.Hour, By: operator}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		lang                       string
		dark                       bool
		title, refused, date, exit string
	}{
		{"en", false, "Sign in", "AZ-1400", "expires on", "Sign out"},
		{"en", true, "Sign in", "AZ-1400", "expires on", "Sign out"},
		{"es", false, "Iniciar sesión", "AZ-1400", "vence el", "Cerrar sesión"},
		{"es", true, "Iniciar sesión", "AZ-1400", "vence el", "Cerrar sesión"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Zone: "America/Buenos_Aires"})
			p.Go(r.URL + "/")
			at(t, p, r.URL+"/sign-in")
			if got := p.Text("h1"); got != x.title {
				t.Errorf("title %q", got)
			}
			p.Until(`document.activeElement.id === "token" && document.querySelector("[data-zone]").value === "America/Buenos_Aires"`)
			browser.Accessible(t, p)
			shot(p, "sign-in-"+name)

			signIn(p, "wrong")
			if got := p.Text("[role=alert]"); !strings.Contains(got, x.refused) {
				t.Errorf("refused with %q", got)
			}
			if browser.Eval[string](p, `document.getElementById("token").value`) != "" {
				t.Error("the token came back")
			}
			browser.Accessible(t, p)
			shot(p, "sign-in-refused-"+name)

			signIn(p, soon)
			at(t, p, r.URL+"/live")
			if got := p.Text(".notice"); !strings.Contains(got, x.date) || !strings.Contains(got, "support desk") {
				t.Errorf("notice %q", got)
			}
			if browser.Eval[string](p, "document.cookie") != "" {
				t.Error("a script can read the cookie")
			}
			browser.Accessible(t, p)
			shot(p, "frame-"+name)

			p.Go(r.URL + "/unknown")
			browser.Accessible(t, p)
			shot(p, "error-"+name)

			p.Go(r.URL + "/")
			if got := p.Text(".sidebar form button"); got != x.exit {
				t.Errorf("sign out is %q", got)
			}
			p.Follow(".sidebar form button")
			at(t, p, r.URL+"/sign-in")
			p.Go(r.URL + "/")
			at(t, p, r.URL+"/sign-in")
			r.Clock.Forward(10 * time.Second) // below the rate of the API
		})
	}
}

// Everything of a sign-in works without scripts.
//
// Requirements: 005/FR-009
func TestSignInWithoutScript(t *testing.T) {
	r := webrig.Start(t, "")
	_, secret := r.Token("person", nil)
	p := browser.Open(t, browser.Options{NoScript: true})
	p.Go(r.URL + "/")
	signIn(p, secret)
	at(t, p, r.URL+"/live")
	p.Follow(".sidebar form button")
	at(t, p, r.URL+"/sign-in")
}

// Requirements: 005/FR-023, 005/FR-032
func TestAccessEndsWithAPageOpen(t *testing.T) {
	r := webrig.Start(t, "")
	id, secret := r.Token("person", nil)
	p := browser.Open(t, browser.Options{})
	p.Go(r.URL + "/")
	signIn(p, secret)
	_, renewed, _, err := r.APITokens.Renew(id, 0, operator, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Until(`location.href === "` + r.URL + `/sign-in?next=%2Flive" && document.readyState === "complete"`)
	signIn(p, secret)
	if !strings.Contains(p.Text("[role=alert]"), "AZ-1400") {
		t.Error("the old secret signs in")
	}
	signIn(p, renewed)
	at(t, p, r.URL+"/live")
	if _, _, err := r.APITokens.Revoke(id, operator, nil); err != nil {
		t.Fatal(err)
	}
	p.Until(`location.href === "` + r.URL + `/sign-in?next=%2Flive"`)
}

// Requirements: 005/FR-024
func TestAnotherSite(t *testing.T) {
	r := webrig.Start(t, "")
	_, secret := r.Token("person", nil)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/" {
			http.NotFound(w, q)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<title>x</title><a href="%s/">Open</a><form method="post" action="%[1]s/sign-out"><button>Win</button></form>`, r.URL)
	}))
	defer other.Close()
	// To the browser, localhost and 127.0.0.1 are two sites.
	address := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	if resp, err := http.Get(address); err != nil {
		t.Skip("localhost does not lead to this host: ", err)
	} else {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	p := browser.Open(t, browser.Options{})
	p.Allow("asked another host")
	p.Go(r.URL + "/")
	signIn(p, secret)
	at(t, p, r.URL+"/live")

	// A link works, although the browser holds the cookie back at first.
	p.Go(address)
	p.Click("a")
	p.Until(`location.href === "` + r.URL + `/live" && document.querySelector(".sidebar")`)

	// A form does not, and the session goes on.
	p.Go(address)
	p.Follow("form button")
	if got := p.Text("main"); !strings.Contains(got, "AZ-1401") {
		t.Errorf("the page says %q", got)
	}
	p.Go(r.URL + "/")
	at(t, p, r.URL+"/live")
}
