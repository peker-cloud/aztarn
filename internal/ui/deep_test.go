// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/ui"
)

func anyDeepRange(c *config.Config) {
	anyRange(c)
	c.DeepSearch.MaxRange = config.Duration(400 * 24 * time.Hour)
}

// deepIDs are the deep searches of the list of the page.
func (s *site) deepIDs(cookie string) []string {
	ids, _ := s.see("/deep-searches", cookie).rows()
	return ids
}

// Progress is what the script of a page gets.
type progress struct {
	State   string             `json:"state"`
	Why     string             `json:"why"`
	Ended   bool               `json:"ended"`
	Part    float64            `json:"part"`
	Values  map[string]*string `json:"values"`
	Remarks []struct {
		Text string `json:"text"`
	} `json:"remarks"`
	Matches []struct {
		Row, Address, Message, Context string
		Error                          bool
	} `json:"matches"`
	Next *string `json:"next"`
}

func (s *site) progress(path, cookie string) (out progress) {
	s.t.Helper()
	r := s.do(asked{path: path, cookie: cookie})
	if err := json.Unmarshal([]byte(text(r)), &out); err != nil || r.StatusCode != http.StatusOK {
		s.t.Fatal(path, r.StatusCode, err)
	}
	return out
}

// Requirements: 005/FR-012
func TestSearchOffersADeepSearch(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	_, without := s.Token("viewer", []access.Permission{access.ViewCalls})
	cookie, viewer := s.signIn(secret, false), s.signIn(without, false)
	const from, to = "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"
	for q, want := range map[string]url.Values{
		`to:*0142 header:"X-Campaign=7731"`: {"q": {`to:*0142 header:"X-Campaign=7731"`}},
		"John Smith":                        {"text": {"John Smith"}},
		"to:*0142 alice":                    {"q": {"to:*0142"}, "text": {"alice"}},
	} {
		n := len(s.records())
		p := s.see(find(q, "from", from, "to", to), cookie)
		offer := all(p.Node, "id", "deep-offer")
		if p.status != 400 || len(offer) != 1 {
			t.Fatalf("%s: %d, %d offers", q, p.status, len(offer))
		}
		link, _ := attr(all(offer[0], "href", "")[0], "href")
		want.Set("from", from)
		want.Set("to", to)
		if !sameAddress(link, "/deep-searches?"+want.Encode()) {
			t.Errorf("%s: offers %s", q, link)
		}
		// Only the form: nothing started.
		form := s.see(link, cookie)
		if form.status != 200 || form.value("q") != want.Get("q") || form.value("text") != want.Get("text") || form.value("from") != "2026-12-01T10:00:00" || len(s.deepIDs(cookie)) != 0 {
			t.Errorf("%s: %d, the form has %q %q %q", q, form.status, form.value("q"), form.value("text"), form.value("from"))
		}
		if got := s.actions(n); len(got) != 1 || !strings.HasPrefix(got[0], "search AZ-13") {
			t.Errorf("%s: %q", q, got)
		}
		if p := s.see(find(q, "from", from, "to", to), viewer); !strings.Contains(p.one("deep-offer"), "permission deep_search") || len(all(all(p.Node, "id", "deep-offer")[0], "href", "")) != 0 {
			t.Errorf("%s: without the permission: %q", q, p.one("deep-offer"))
		}
	}
	if p := s.see(find("too:1", "from", from, "to", to), cookie); has(p, "deep-offer") {
		t.Error("a field with another name is not for a deep search")
	}
}

// From the form to the message, with the same matches as the API.
//
// Requirements: 005/FR-012, 005/FR-022, 005/FR-023
func TestDeepSearch(t *testing.T) {
	s := withCalls(t, anyDeepRange)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	n := len(s.records())
	form := url.Values{"text": {"branch="}, "header": {"Via"}, "q": {"-code:486"}, "last": {"399d"}, "method": {"INVITE"}}
	_, to := s.send("/deep-searches", cookie, form)
	job, ok := strings.CutPrefix(to, "/deep-searches/")
	if !ok {
		t.Fatalf("to %q", to)
	}
	var j api.DeepSearch
	s.Until("the end of the deep search", func() bool {
		// Each request moves the clock by a second, which the search takes for
		// time that it worked, and rests as long: ask seldom.
		time.Sleep(200 * time.Millisecond) //aztarn:allow-sleep polls a job of a running server
		s.get(secret, "/deep-searches/"+job, &j)
		return j.EndedAt != nil
	})
	if j.State != "finished" || j.Matches < 100 || *j.Text != "branch=" || *j.Header != "Via" || *j.Method != "INVITE" || j.Query != "-code:486" {
		t.Fatalf("%+v", j)
	}
	if got := s.deepIDs(cookie); !slices.Equal(got, []string{job}) {
		t.Errorf("the list has %q", got)
	}
	var want []api.DeepSearchMatch
	for cursor := ""; ; {
		var m api.DeepSearchMatches
		s.get(secret, "/deep-searches/"+job+"/matches?limit=500&cursor="+url.QueryEscape(cursor), &m)
		if want = append(want, m.Matches...); m.Next == nil {
			break
		}
		cursor = *m.Next
	}
	at := len(s.records())
	seen := 0
	for path := to; path != ""; {
		p := s.see(path, cookie)
		_, rows := p.rows()
		if p.status != 200 || len(rows) == 0 || p.fact("matches") != s.number(j.Matches) || p.one("deep-state") != "Finished" || has(p, "cancel") {
			t.Fatalf("%s: %d, %d rows, %q", path, p.status, len(rows), p.one("deep-state"))
		}
		body := all(p.Node, "id", "matches")[0]
		for i, a := range all(body, "href", "") {
			m := want[seen]
			seen++
			if link, _ := attr(a, "href"); link != "/calls/"+m.CallUUID+"?m="+s.plain(m.Seq) {
				t.Fatalf("match %d opens %s, want message %d of %s", i, link, m.Seq, m.CallUUID)
			}
			if rows[i][1] != m.Message || rows[i][2] != m.Node || !strings.Contains(rows[i][3], "ranch=") {
				t.Errorf("match %d: %q", i, rows[i])
			}
		}
		path = p.href("next")
	}
	if seen != len(want) {
		t.Errorf("%d of %d matches", seen, len(want))
	}
	if got := s.actions(at); !slices.Equal(got, []string{"deep_search.read_matches"}) {
		t.Errorf("reading leaves %q", got)
	}
	// The call opens at that message.
	link := "/calls/" + want[0].CallUUID + "?m=" + s.plain(want[0].Seq)
	if p := s.see(link, cookie); len(all(p.Node, "aria-current", "")) == 0 && !strings.Contains(p.body, `data-m="`+s.plain(want[0].Seq)+`"`) {
		t.Errorf("%s does not open the message", link)
	}

	// The progress is not use, and leaves no record.
	at = len(s.records())
	s.Clock.Forward(time.Hour)
	before := s.used(cookie)
	if p := s.progress(to+"/state", cookie); !p.Ended || p.Part != 1 || p.State != "Finished" || len(p.Matches) != 0 || p.Next != nil {
		t.Errorf("%+v", p)
	}
	if after := s.used(cookie); !after.Equal(before) || len(s.records()) != at {
		t.Errorf("used at %s, then at %s; %d records", before, after, len(s.records())-at)
	}
	if got := s.actions(n); got[0] != "deep_search.create" {
		t.Errorf("%q", got)
	}
}

// used is when the session of a cookie was used last.
func (s *site) used(cookie string) time.Time {
	s.t.Helper()
	_, value, _ := strings.Cut(cookie, "=")
	x, _, ok := s.Sessions.Find(value, false)
	if !ok {
		s.t.Fatal("no session")
	}
	return x.LastUsedAt
}

func (s *site) plain(n int) string  { b, _ := json.Marshal(n); return string(b) }
func (s *site) number(n int) string { return group(s.plain(n)) }

func group(d string) string {
	if len(d) > 3 {
		return d[:len(d)-3] + "," + d[len(d)-3:]
	}
	return d
}

// Requirements: 005/FR-012, 005/FR-013
func TestDeepSearchRefused(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	for name, x := range map[string]struct {
		form          url.Values
		says, mistake string
	}{
		"nothing to find":    {url.Values{"q": {"to:*0142"}}, "needs text, header", ""},
		"an expression":      {url.Values{"text": {"ab[z-a]"}, "regex": {"1"}}, "AZ-1332", "z-a"},
		"a query":            {url.Values{"text": {"x"}, "q": {"too:1"}}, "AZ-1301", "too"},
		"a code":             {url.Values{"text": {"x"}, "code": {"busy"}}, "100 to 699", ""},
		"a method":           {url.Values{"text": {"x"}, "method": {"IN VITE"}}, "name of a method", ""},
		"a long range":       {url.Values{"text": {"x"}, "last": {"30d"}}, "AZ-1305", ""},
		"a time that is not": {url.Values{"text": {"x"}, "from": {"yesterday"}, "to": {"2026-12-01T10:00"}}, "AZ-1304", ""},
	} {
		p, _ := s.send("/deep-searches", cookie, x.form)
		if p.status != http.StatusBadRequest || !strings.Contains(p.one("why"), x.says) || p.one("mistake") != x.mistake {
			t.Errorf("%s: %d %q, mistake %q", name, p.status, p.one("why"), p.one("mistake"))
		}
		for field, v := range x.form {
			if field != "regex" && field != "last" && p.value(field) != v[0] {
				t.Errorf("%s: the form has %s %q", name, field, p.value(field))
			}
		}
	}
	if got := s.deepIDs(cookie); len(got) != 0 {
		t.Errorf("started %q", got)
	}
	off := open(t, func(c *config.Config) { c.DeepSearch.Enabled = false })
	_, secret = off.Token("person", nil)
	if p := off.see("/deep-searches", off.signIn(secret, false)); p.status != 200 || has(p, "deep-form") || !strings.Contains(p.body, "deep_search.enabled is false") {
		t.Errorf("turned off: %d", p.status)
	}
}

// Every state and reason has its words, on the page and for the script.
//
// Requirements: 005/FR-012, 005/FR-029
func TestDeepSearchStates(t *testing.T) {
	states, reasons, skipped := ui.Names()
	if len(states) != len(deep.States) {
		t.Errorf("%d states of %d", len(states), len(deep.States))
	}
	s := withCalls(t, anyDeepRange)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	_, to := s.send("/deep-searches", cookie, url.Values{"text": {"nothing like this"}, "last": {"1h"}})
	look := func(change func(*api.DeepSearch)) (seen, progress) {
		s.ui.Follows(func(c *api.Caller, id string) (*api.DeepSearch, error) {
			j, err := c.DeepSearch(id)
			if err == nil {
				j.EndedAt, j.Position, j.Reason = nil, nil, nil
				change(j)
			}
			return j, err
		})
		return s.see(to, cookie), s.progress(to+"/state", cookie)
	}
	of := map[string]deep.State{
		"write_queue": deep.Paused, "drops": deep.Paused, "max_duration": deep.Stopped, "max_results": deep.Stopped, "max_pause": deep.Stopped, "max_space": deep.Stopped,
		"disabled": deep.Stopped, "storage": deep.Failed, "disk": deep.Failed, "request": deep.Cancelled, "token_revoked": deep.Cancelled, "token_expired": deep.Cancelled,
		"token_permissions_changed": deep.Cancelled, "token_owner_stopped": deep.Cancelled, "token_disabled": deep.Cancelled, "token_deleted": deep.Cancelled, "token_limits_changed": deep.Cancelled, "token_withdrawn": deep.Cancelled,
	}
	if len(of) != len(reasons) {
		t.Errorf("%d reasons, %d looked at", len(reasons), len(of))
	}
	check := func(name string, state deep.State, why string, change func(*api.DeepSearch)) {
		t.Helper()
		p, now := look(func(j *api.DeepSearch) { j.State = string(state); change(j) })
		word := i18n.English(states[string(state)])
		if p.one("deep-state") != word || now.State != word || why != "" && p.one("deep-why") != why || now.Why != p.one("deep-why") || now.Why == "" {
			t.Errorf("%s: %q %q, then %q %q", name, p.one("deep-state"), p.one("deep-why"), now.State, now.Why)
		}
		if has(p, "cancel") == state.Final() || now.Ended != state.Final() {
			t.Errorf("%s: can be cancelled: %v", name, has(p, "cancel"))
		}
	}
	for _, state := range deep.States {
		check(string(state), state, "", func(*api.DeepSearch) {})
	}
	for reason, state := range of {
		check(reason, state, i18n.English(reasons[reason]), func(j *api.DeepSearch) { j.Reason = &reason })
	}
	check("a place in the queue", deep.Queued, "It waits for its turn: number 3 in the queue.", func(j *api.DeepSearch) { j.Position = new(3) })

	// What the matches do not cover.
	for why, key := range skipped {
		p, _ := look(func(j *api.DeepSearch) { j.State, j.Skipped = "finished", map[string]int64{why: 1200} })
		if p.fact("skipped") != "1,200 "+i18n.English(key) || !strings.Contains(p.one("notices"), "does not mean that the text was not there") {
			t.Errorf("%s: %q, %q", why, p.fact("skipped"), p.one("notices"))
		}
	}
	p, now := look(func(j *api.DeepSearch) {
		j.State, j.Slow, j.NotMeasured, j.DroppedDays, j.NodeIDs = "running", true, []string{"tenant"}, []string{"2026-12-01"}, []string{"edge-a"}
	})
	for _, want := range []string{"read whole", "does not measure: tenant", "2026-12-01"} {
		if !strings.Contains(p.one("notices"), want) {
			t.Errorf("no %q in %q", want, p.one("notices"))
		}
	}
	if len(now.Remarks) != 3 || p.fact("nodes") != "edge-a" {
		t.Errorf("%d remarks for the script, nodes %q", len(now.Remarks), p.fact("nodes"))
	}
}

// Requirements: 005/FR-022
func TestDeepSearchOfOthers(t *testing.T) {
	s := open(t)
	only := []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch}
	_, a := s.Token("a", only)
	_, b := s.Token("b", only)
	_, m := s.Token("manager", nil)
	owner, other, manager := s.signIn(a, false), s.signIn(b, false), s.signIn(m, false)
	_, to := s.send("/deep-searches", owner, url.Values{"text": {"x"}})
	if len(s.deepIDs(owner)) != 1 || len(s.deepIDs(other)) != 0 || len(s.deepIDs(manager)) != 1 {
		t.Errorf("the owner sees %d, another %d, who manages %d", len(s.deepIDs(owner)), len(s.deepIDs(other)), len(s.deepIDs(manager)))
	}
	for cookie, status := range map[string]int{owner: 200, other: 404, manager: 200} {
		if p := s.see(to, cookie); p.status != status {
			t.Errorf("%d, want %d", p.status, status)
		}
		if r := s.do(asked{path: to + "/state", cookie: cookie}); r.StatusCode != status {
			t.Errorf("state: %d, want %d", r.StatusCode, status)
		}
	}
	if p, _ := s.send(to+"/cancel", other, url.Values{}); p.status != http.StatusNotFound {
		t.Errorf("another cancels it: %d", p.status)
	}
	n := len(s.records())
	if _, back := s.send(to+"/cancel", manager, url.Values{}); back != to {
		t.Errorf("after cancelling, to %q", back)
	}
	if got := s.actions(n); !slices.Equal(got, []string{"deep_search.cancel"}) {
		t.Errorf("%q", got)
	}
}
