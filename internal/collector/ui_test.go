// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"bufio"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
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
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/live" {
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

// Other permissions are in use at once: what needed the ones that are gone
// ends, and the person stays signed in.
//
// Requirements: 006/FR-037, 006/FR-043
func TestPermissionsOfSomebodyWhoIsSignedIn(t *testing.T) {
	r := webrig.Start(t, "")
	id, secret := r.Token("person", []access.Permission{access.ViewCalls})
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	get := func(path string) *http.Response {
		t.Helper()
		resp, err := c.Get(r.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	resp, err := c.PostForm(r.URL+"/sign-in", url.Values{"token": {secret}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	stream := get(api.Base + "/live/events")
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("the stream: %d", stream.StatusCode)
	}
	if n := get(api.Base + "/collector/status").StatusCode; n != http.StatusForbidden {
		t.Errorf("the state before: %d", n)
	}
	began := time.Now()
	if _, _, n, err := r.APITokens.SetPermissions(id, []access.Permission{access.ManageSettings}, nil); err != nil || n[access.EndedStreams] != 1 {
		t.Fatalf("%v, ended %v", err, n)
	}
	var last string
	for s := bufio.NewScanner(stream.Body); s.Scan(); {
		if s.Text() != "" {
			last = s.Text()
		}
	}
	if d := time.Since(began); !strings.Contains(last, `"permissions_changed"`) || d > 5*time.Second {
		t.Errorf("the stream ended with %q after %v", last, d)
	}
	for path, want := range map[string]int{"/collector/status": http.StatusOK, "/live/events": http.StatusForbidden} {
		if n := get(api.Base + path).StatusCode; n != want {
			t.Errorf("%s after: %d", path, n)
		}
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
