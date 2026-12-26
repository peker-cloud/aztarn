// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The pages are on the listener of the API, and a session of theirs ends by
// itself.
//
// Requirements: 005/FR-001, 005/FR-023, 005/FR-031
func TestWebInterface(t *testing.T) {
	r := webrig.Start(t, "")
	id, secret := r.Token("person", nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	status := func(path string) int {
		t.Helper()
		resp, err := c.Get(r.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	resp, err := c.PostForm(r.URL+"/sign-in", url.Values{"token": {secret}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/search" {
		t.Fatalf("%d at %s", resp.StatusCode, resp.Request.URL)
	}
	// The same session is accepted by the API.
	if n := status(api.Base + "/nodes"); n != http.StatusOK {
		t.Errorf("the API: %d", n)
	}
	if u := r.StatusView().UI; u == nil || !u.Enabled || u.Sessions["normal"] != 1 || u.Sessions["monitoring"] != 0 {
		t.Errorf("status %+v", u)
	}
	// Nobody asks for anything: the sweep ends it.
	r.Clock.Forward(r.Config().UI.SessionIdle.D())
	for end := time.Now().Add(5 * time.Second); r.Sessions.Counts()[session.Normal] != 0; time.Sleep(10 * time.Millisecond) { //aztarn:allow-sleep a running collector
		if time.Now().After(end) {
			t.Fatal("the session goes on")
		}
	}
	if _, _, err := r.APITokens.Revoke(id, state.Actor{User: "root"}, nil); err != nil {
		t.Error(err)
	}
}

// Without it, those paths answer like any other that the API does not have.
//
// Requirements: 005/FR-001
func TestWebInterfaceTurnedOff(t *testing.T) {
	r := webrig.Start(t, "", func(c *config.Config) { c.UI.Enabled = false })
	for path, want := range map[string]int{"/": 401, "/sign-in": 401, api.Base + "/version": 200} {
		resp, err := http.Get(r.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	if u := r.StatusView().UI; u == nil || u.Enabled || len(u.Sessions) != 0 {
		t.Errorf("status %+v", u)
	}
}
