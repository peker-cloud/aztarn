// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
)

// sessions gives the server the sessions that the web interface has.
func (r *rig) sessions() *session.Store {
	r.t.Helper()
	dir := r.t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		r.t.Fatal(err)
	}
	ofSession := func(who access.Ref, _ session.Kind) (*access.Identity, bool) { return r.s.o.Current(who) }
	s, err := session.Open(session.Options{
		State: st, Config: func() config.UI { return config.Defaults().UI }, Identity: ofSession, Used: ofSession, Clock: r.clk, Metrics: r.reg, Log: r.s.o.Log,
		Ended: func(x session.Session, _ *access.Identity, why session.Reason) { r.s.EndSession(x.ID, why) },
	})
	if err != nil {
		r.t.Fatal(err)
	}
	r.s.o.Sessions = s
	return s
}

func (r *rig) session(token string, k session.Kind) (id, cookie string) {
	r.t.Helper()
	x, text, err := r.s.o.Sessions.Begin(r.who[token], k, remote("192.0.2.1"), "", nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return x.ID, text
}

func with(cookie string, more ...string) map[string]string {
	h := map[string]string{"Cookie": CookieLocal + "=" + cookie}
	for i := 0; i < len(more); i += 2 {
		h[more[i]] = more[i+1]
	}
	return h
}

// Requirements: 005/FR-022, 005/FR-023, 005/FR-024
func TestSessionInTheAPI(t *testing.T) {
	who := ""
	seen := func(c *call) error { who = c.who.ID; return ok(c) }
	change := get("/change", seen)
	change.method = http.MethodPost
	r := newRig(t, get("/seen", seen), change)
	before := "0000000000000000.0000000000000000000000000000000000000000000000000000000000000000"
	r.failed(r.do(asked{path: "/seen", header: with(before)}), 401, errcode.APIUnauthenticated) // no web interface
	r.sessions()
	r.failed(r.do(asked{path: "/seen", header: with(before)}), 401, errcode.APIUnauthenticated)
	_, all := r.session("all", session.Normal)
	_, calls := r.session("calls", session.Normal)
	_, screen := r.session("all", session.Monitoring)
	good := func(name, want string, a asked) {
		t.Helper()
		who = ""
		if w := r.do(a); w.Code != 200 || who != want {
			t.Errorf("%s: %d as %q, want %q: %s", name, w.Code, who, want, w.Body)
		}
	}
	good("with the session", "all", asked{path: "/seen", header: with(all)})
	good("a token wins", "calls", asked{path: "/seen", token: "calls", header: with(all)})
	r.failed(r.do(asked{path: "/seen", token: "wrong", header: with(all)}), 401, errcode.APIUnauthenticated)
	r.failed(r.do(asked{path: "/seen", header: map[string]string{"Cookie": CookieSecure + "=" + all}}), 401, errcode.APIUnauthenticated)
	r.failed(r.do(asked{path: "/collector/status", header: with(calls)}), 403, errcode.APIPermissionMissing)

	// What changes something comes from the same site.
	for _, h := range [][]string{{"Sec-Fetch-Site", "same-origin"}, {"Sec-Fetch-Site", "none"}, {"Origin", "http://example.com"}, {}} {
		good("the same site", "all", asked{path: "/change", method: "POST", header: with(all, h...)})
	}
	for _, h := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"}, {"Origin", "https://example.org"}, {"Origin", "null"}} {
		r.failed(r.do(asked{path: "/change", method: "POST", header: with(all, h...)}), 403, errcode.OtherSite)
	}
	good("a token is of no site", "all", asked{path: "/change", method: "POST", token: "all", header: map[string]string{"Origin": "https://example.org"}})
	if n := r.reg.Counter("collector_api_refused_total", "site").Value(); n != 4 {
		t.Errorf("%d refused by site", n)
	}

	// A monitoring screen.
	for _, a := range []asked{{path: "/seen"}, {path: "/unknown"}, {path: "/live/events"}} {
		a.header = with(screen)
		r.failed(r.do(a), 403, errcode.NotForMonitoring)
	}
	if w := r.do(asked{path: "/version", header: with(screen)}); w.Code != 200 {
		t.Errorf("the version: %d", w.Code)
	}
	if n := r.reg.Counter("collector_api_refused_total", "monitoring").Value(); n != 3 {
		t.Errorf("%d refused to a monitoring screen", n)
	}

	// Behind a proxy, and with the same limits.
	r.set(func(c *config.API) { c.TrustedProxies = []string{"192.0.2.1"}; c.Rate.PerIdentity = 1 })
	good("through a proxy", "all", asked{path: "/seen", header: map[string]string{"Cookie": CookieSecure + "=" + all, "X-Forwarded-Proto": "https", "X-Forwarded-For": "198.51.100.1"}})
	r.failed(r.do(asked{path: "/seen", header: with(all, "X-Forwarded-Proto", "https")}), 401, errcode.APIUnauthenticated)
	for i := range 4 {
		w := r.do(asked{path: "/seen", header: map[string]string{"Cookie": CookieSecure + "=" + all, "X-Forwarded-Proto": "https"}})
		if i == 3 && w.Code != 429 {
			t.Errorf("no limit: %d", w.Code)
		}
	}
}

// last expects the end of a stream, after any number of beats.
func (f *follower) last(want string) {
	f.r.t.Helper()
	got := f.next()
	for got == "beat" {
		got = f.next()
	}
	if got != want {
		f.r.t.Errorf("got %q, want %q", got, want)
	}
	f.want("EOF")
}

// Requirements: 005/FR-023
func TestWhatIsUseOfASession(t *testing.T) {
	r := newRig(t, get("/seen", ok))
	r.sessions()
	addr := r.listen()
	idle := config.Defaults().UI.SessionIdle.D()
	for name, x := range map[string]struct {
		header []string
		use    bool
	}{"a person": {nil, true}, "a script": {[]string{HeaderPassive, "1"}, false}, "the page itself": {[]string{"Sec-Fetch-Site", "same-origin"}, true}} {
		_, cookie := r.session("all", session.Normal)
		r.clk.Advance(idle - time.Minute)
		if w := r.do(asked{path: "/seen", header: with(cookie, x.header...)}); w.Code != 200 {
			t.Fatalf("%s: %d", name, w.Code)
		}
		r.clk.Advance(2 * time.Minute)
		if w := r.do(asked{path: "/seen", header: with(cookie)}); (w.Code == 200) != x.use {
			t.Errorf("%s: %d after the limit", name, w.Code)
		}
	}

	// A live stream is no use, and ends with its session.
	follow := func(cookie string) *follower {
		f := r.follow(addr, "", "", "Cookie", CookieLocal+"="+cookie)
		f.want("ready 0")
		return f
	}
	_, cookie := r.session("all", session.Normal)
	r.clk.Advance(idle - time.Minute)
	f := follow(cookie)
	r.clk.Advance(2 * time.Minute)
	if w := r.do(asked{path: "/seen", header: with(cookie)}); w.Code != 401 {
		t.Errorf("after the limit: %d", w.Code)
	}
	f.last("end idle")
	id, cookie := r.session("all", session.Normal)
	f, other := follow(cookie), r.follow(addr, "all", "")
	other.want("ready 0")
	r.s.o.Sessions.End(id)
	f.last("end sign_out")
	if r.openStreams() != 1 {
		t.Error("the stream of the token itself ended")
	}

	// A renewal of the token ends every stream, also one that was beginning.
	_, cookie = r.session("other", session.Normal)
	f = follow(cookie)
	r.s.EndStreams(access.Ref{Kind: access.KindToken, ID: "other"}, access.TokenRenewed)
	f.last("end renewed")
	was := *r.who["other"]
	r.s.o.Authenticate = func(string) (*access.Identity, bool) { return &was, true }
	r.mu.Lock()
	r.who["other"].Generation++
	r.mu.Unlock()
	if w := r.do(asked{path: "/live/events", token: "x"}); w.Code != 401 {
		t.Errorf("a stream of the previous secret: %d", w.Code)
	}
}
