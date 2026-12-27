// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui/format"
)

// withCalls is a collector that has the golden calls.
func withCalls(t *testing.T, change ...func(*config.Config)) *site {
	t.Helper()
	s := &site{Rig: webrig.Start(t, "../../testdata/golden", change...), t: t}
	s.with()
	return s
}

func anyRange(c *config.Config) { c.Search.MaxRange = config.Duration(400 * 24 * time.Hour) }

// seen is a page as a reader of its structure sees it.
type seen struct {
	*parse.Node
	status int
	body   string
}

func (s *site) see(path, cookie string) seen {
	s.t.Helper()
	s.Clock.Forward(time.Second) // below the rate of the API
	r := s.do(asked{path: path, cookie: cookie})
	x := seen{status: r.StatusCode, body: text(r)}
	x.Node = parsed(s.t, x.body)
	return x
}

func parsed(t *testing.T, body string) *parse.Node {
	t.Helper()
	n, err := parse.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func attr(n *parse.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

// all finds the elements with an attribute, with any value when it is empty.
func all(root *parse.Node, name, value string) (out []*parse.Node) {
	for n := range root.Descendants() {
		if v, ok := attr(n, name); ok && (value == "" || v == value) {
			out = append(out, n)
		}
	}
	return out
}

func words(n *parse.Node) string {
	var b strings.Builder
	for x := range n.Descendants() {
		if x.Type == parse.TextNode {
			b.WriteString(x.Data)
		}
	}
	return strings.TrimSpace(b.String())
}

// one returns the text of the element with an ID.
func (x seen) one(id string) string {
	if n := all(x.Node, "id", id); len(n) == 1 {
		return words(n[0])
	}
	return ""
}

func (x seen) value(id string) string {
	if n := all(x.Node, "id", id); len(n) == 1 {
		v, _ := attr(n[0], "value")
		return v
	}
	return "?"
}

func (x seen) href(id string) string {
	if n := all(x.Node, "id", id); len(n) == 1 {
		v, _ := attr(n[0], "href")
		return v
	}
	return ""
}

// rows are the calls of the list, each with its cells.
func (x seen) rows() (ids []string, cells [][]string) {
	for _, tr := range all(x.Node, "data-row", "") {
		id, _ := attr(tr, "data-row")
		ids = append(ids, id)
		var c []string
		for td := range tr.ChildNodes() {
			c = append(c, words(td))
		}
		cells = append(cells, c)
	}
	return ids, cells
}

func find(q string, more ...string) string {
	v := url.Values{"q": {q}}
	for i := 0; i < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return "/search?" + v.Encode()
}

// ask is a search through the API.
func (s *site) ask(secret, path string) (int, api.Calls, api.Error) {
	s.t.Helper()
	s.Clock.Forward(time.Second)
	r, _ := http.NewRequestWithContext(s.t.Context(), http.MethodGet, s.URL+api.Base+"/calls?"+strings.TrimPrefix(path, "/search?"), nil)
	r.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	b := []byte(text(resp))
	var c api.Calls
	var e api.Error
	if err := json.Unmarshal(b, &c); err != nil {
		s.t.Fatal(err)
	}
	_ = json.Unmarshal(b, &e)
	return resp.StatusCode, c, e
}

// Every example of the guide, and every golden call: the page has the calls
// of the API, in its order and with its values. SC-010.
//
// Requirements: 005/FR-012, 005/FR-029
func TestSearchIsThatOfTheAPI(t *testing.T) {
	s := withCalls(t, anyRange)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	guide, err := os.ReadFile("../../docs/en/user-guide/search.md")
	if err != nil {
		t.Fatal(err)
	}
	queries := []string{""}
	for _, m := range regexp.MustCompile("(?ms)^```text\n(.*?)^```").FindAllStringSubmatch(string(guide), -1) {
		queries = append(queries, strings.Split(strings.TrimSpace(m[1]), "\n")...)
	}
	for _, m := range regexp.MustCompile("(?m)^\\| .*`(.+?)`").FindAllStringSubmatch(string(guide), -1) {
		queries = append(queries, m[1])
	}
	queries = append(queries, "code:200", "code:486", "-loss:none", "tenant:a", "partial:yes")
	if len(queries) < 40 {
		t.Fatalf("only %d examples", len(queries))
	}
	to := s.Clock.Now().UTC().Truncate(time.Second)
	from := to.Add(-399 * 24 * time.Hour).Format(time.RFC3339)
	f := format.New("en", time.UTC)
	matched, mistakes := 0, 0
	for _, q := range queries {
		if q == "1155550142" { // becomes number:1155550142
			continue
		}
		path := find(q, "from", from, "to", to.Format(time.RFC3339))
		for path != "" {
			status, want, wrong := s.ask(secret, path)
			got := s.see(path, cookie)
			if got.status != status {
				t.Errorf("%s: %d, the API %d", q, got.status, status)
			}
			if status != http.StatusOK {
				mistakes++
				if !strings.Contains(got.body, wrong.Error.Code) || got.value("q") != q {
					t.Errorf("%s: no %s, or not what was typed: %q", q, wrong.Error.Code, got.value("q"))
				}
				break
			}
			ids, cells := got.rows()
			if len(ids) != len(want.Calls) {
				t.Fatalf("%s: %d calls, the API has %d", q, len(ids), len(want.Calls))
			}
			column := format.Column{}
			if n := len(want.Calls); n > 0 {
				column = f.Over(want.Calls[n-1].FirstAt, want.Calls[0].FirstAt)
			}
			for i, c := range want.Calls {
				matched++
				loss := func(r *api.RTPTotals) string {
					if r == nil {
						return format.Absent
					}
					return format.Or(r.LossPercent, f.Percent)
				}
				same := func(s string) string { return s }
				list := func(l []string) string {
					if len(l) == 0 {
						return format.Absent
					}
					return strings.Join(l, ", ")
				}
				title := func(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
				values := []string{
					column.Cell(c.FirstAt), format.Or(c.Caller, same), format.Or(c.Callee, same), format.Or(c.Outcome, title),
					format.Or(c.DurationMS, func(ms int64) string { return f.Duration(time.Duration(ms) * time.Millisecond) }),
					format.Or(c.SRDMS, func(ms int64) string { return f.Millis(time.Duration(ms) * time.Millisecond) }),
					loss(c.RTPFromCaller), loss(c.RTPFromCallee), format.Or(c.ReleasedBy, title), format.Or(c.Src, same), format.Or(c.Dst, same), list(c.NodeIDs), list(c.Codecs),
				}
				if ids[i] != c.CallUUID || !slices.Equal(cells[i][:len(values)], values) {
					t.Errorf("%s, call %d:\n%q\n%q", q, i, cells[i], values)
				}
				if marked := strings.Contains(strings.Join(cells[i][len(values):], ""), "Start not observed"); marked != c.Partial {
					t.Errorf("%s, call %d: marked %v, partial %v", q, i, marked, c.Partial)
				}
			}
			// The next page, until the last one.
			path = got.href("next")
			if (path != "") != (want.Next != nil) {
				t.Fatalf("%s: next is %q, the API has %v", q, path, want.Next)
			}
		}
	}
	if matched < 50 || mistakes < 4 {
		t.Errorf("%d calls compared, %d mistakes", matched, mistakes)
	}
}

// Requirements: 005/FR-012, 005/FR-018
func TestSearchAddressIsAbsolute(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	r := s.do(asked{method: "POST", path: "/sign-in", form: url.Values{"token": {secret}, "zone": {"America/New_York"}}})
	cookie := r.Cookies()[0].Name + "=" + r.Cookies()[0].Value
	n := len(s.records())
	const from, to = "2026-12-01T10:00:00Z", "2026-12-01T11:30:00.25Z"
	fixed := func(q string) string { return find(q, "from", from, "to", to) }
	for name, x := range map[string]struct{ path, want string }{
		"a number":               {find("+1 155 555-0142", "from", from, "to", to), fixed("number:11555550142")},
		"a Call-ID":              {find("a@example.com", "from", from, "to", to), fixed("callid:a@example.com")},
		"times of the person":    {find("", "from", "2026-12-01T05:00", "to", "2026-12-01T06:30:00"), find("", "from", from, "to", "2026-12-01T11:30:00Z")},
		"another way to write":   {find("", "from", "2026-12-01T07:00:00-03:00", "to", to), fixed("")},
		"a filter":               {find("", "from", from, "to", to, "field", "to", "op", "suffix", "value", "0142"), fixed("to:*0142")},
		"a filter more":          {find("code:486", "from", from, "to", to, "field", "codec", "op", "none", "value", ""), fixed("code:486 codec:none")},
		"a filter to a choice":   {find("code:486 OR code:603", "from", from, "to", to, "field", "node", "op", "equal", "value", "edge a"), fixed(`(code:486 OR code:603) node:"edge a"`)},
		"the filter left empty":  {find("code:486", "from", from, "to", to, "field", "", "op", "equal", "value", ""), fixed("code:486")},
		"the period left as is":  {find("code:486", "from", from, "to", to, "last", ""), fixed("code:486")},
		"a page of another time": {find("code:486", "from", from, "to", "2026-12-01T08:30:00.25-03:00", "cursor", "x"), fixed("code:486")},
	} {
		r := s.do(asked{path: x.path, cookie: cookie})
		if got := r.Header.Get("Location"); r.StatusCode != http.StatusSeeOther || got != x.want {
			t.Errorf("%s: %d to %s, want %s", name, r.StatusCode, got, x.want)
		}
		s.Clock.Forward(time.Second)
	}
	for last, length := range map[string]time.Duration{"15m": 15 * time.Minute, "24h": 24 * time.Hour, "": time.Hour, "90s": 90 * time.Second} {
		now := s.Clock.Now()
		// The form sends the times too: the choice counts.
		path := find("code:486", "last", last, "from", from)
		if last == "" {
			path = find("code:486")
		}
		u, err := url.Parse(s.do(asked{path: path, cookie: cookie}).Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		a, err1 := time.Parse(time.RFC3339, u.Query().Get("from"))
		b, err2 := time.Parse(time.RFC3339, u.Query().Get("to"))
		if err1 != nil || err2 != nil || b.Sub(a) != length || b.Sub(now).Abs() > 2*time.Second || u.Query().Has("last") {
			t.Errorf("last %q: %s", last, u)
		}
		s.Clock.Forward(time.Second)
	}
	if got := s.actions(n); len(got) != 0 {
		t.Errorf("recorded before the search: %q", got)
	}

	// The page writes the times of the person, and leads to the latest time.
	p := s.see(fixed("code:486"), cookie)
	if p.value("from") != "2026-12-01T05:00:00" || p.value("to") != "2026-12-01T06:30:00" || p.href("again") != find("code:486", "last", "5401s") {
		t.Errorf("%s %s %s", p.value("from"), p.value("to"), p.href("again"))
	}
	// 01:30 the second time, after the clock was moved back.
	p = s.see(find("", "from", "2026-11-01T05:30:00Z", "to", "2026-11-01T06:30:00Z"), cookie)
	if p.value("from") != "2026-11-01T01:30:00" || p.value("to") != "2026-11-01T01:30:00-05:00" {
		t.Errorf("%s %s", p.value("from"), p.value("to"))
	}
	// Nothing is searched before somebody asks.
	n = len(s.records())
	if p = s.see("/search", cookie); p.status != 200 || len(all(p.Node, "data-row", "")) != 0 || !strings.Contains(p.body, "to:*0142") {
		t.Errorf("the empty screen: %d", p.status)
	}
	if got := s.actions(n); len(got) != 0 {
		t.Errorf("%q", got)
	}
}

// Requirements: 005/FR-012, 005/FR-022
func TestSearchMistakes(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	const from, to = "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"
	for q, x := range map[string]struct{ code, mistake, meant string }{
		`node:"ñ" too:*0142`: {"AZ-1301", "too", `node:"ñ" to:*0142`},
		"alice":              {"AZ-1300", "alice", "number:alice"},
		"code:486 to:":       {"AZ-1300", "…", ""},
		"method:OPTIONS":     {"AZ-1302", "method", ""},
		"<b>:1":              {"AZ-1301", "<b>", ""},
	} {
		n := len(s.records())
		p := s.see(find(q, "from", from, "to", to), cookie)
		if p.status != http.StatusBadRequest || !strings.Contains(p.one("why"), x.code) || p.one("mistake") != x.mistake || p.value("q") != q {
			t.Errorf("%s: %d, mistake %q, kept %q", q, p.status, p.one("mistake"), p.value("q"))
		}
		if v, _ := attr(all(p.Node, "id", "q")[0], "aria-invalid"); v != "true" {
			t.Errorf("%s: the field does not say it", q)
		}
		if x.meant != "" && len(all(p.Node, "href", find(x.meant, "from", from, "to", to))) != 1 {
			t.Errorf("%s: no link to %s", q, x.meant)
		}
		if got := s.actions(n); !slices.Equal(got, []string{"search " + x.code}) {
			t.Errorf("%s: %q", q, got)
		}
	}
	// A range with a mistake is kept too.
	for name, path := range map[string]string{
		"backwards": find("code:486", "from", to, "to", from), "no time": find("code:486", "from", "yesterday", "to", to), "no duration": find("code:486", "last", "soon"),
	} {
		p := s.see(path, cookie)
		if p.status != http.StatusBadRequest || !strings.Contains(p.one("why"), "AZ-1304") || p.value("q") != "code:486" {
			t.Errorf("%s: %d", name, p.status)
		}
		if name == "no time" && p.value("from") != "yesterday" {
			t.Errorf("the time that was typed: %q", p.value("from"))
		}
	}
	if p := s.see(find("code:486", "from", from, "to", to, "cursor", "x"), cookie); p.status != 400 || !strings.Contains(p.body, "AZ-1306") {
		t.Errorf("a cursor of nobody: %d", p.status)
	}
}

// Requirements: 005/FR-012, 005/FR-029
func TestSearchOverTheMaximum(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	to := s.Clock.Now().UTC().Truncate(time.Second)
	path := func(days int) string {
		return find("code:486", "from", to.Add(-time.Duration(days)*24*time.Hour).Format(time.RFC3339), "to", to.Format(time.RFC3339))
	}
	p := s.see(path(100), cookie)
	if p.status != http.StatusBadRequest || !strings.Contains(p.one("why"), "7d") || p.value("q") != "code:486" {
		t.Fatalf("%d %s", p.status, p.one("why"))
	}
	table := all(p.Node, "id", "counts")
	if len(table) != 1 {
		t.Fatal("no counts")
	}
	sum, bars := 0, 0
	for n := range table[0].Descendants() {
		switch class, _ := attr(n, "class"); {
		case n.Data == "td" && class == "number":
			v, err := strconv.Atoi(words(n))
			if err != nil {
				t.Fatal(err)
			}
			sum += v
		case n.Data == "rect":
			bars++
		}
	}
	calls := 0
	for name, c := range s.Calls {
		if name != "ssrc-change" { // of the year 2000
			calls += len(c)
		}
	}
	links := 0
	for _, a := range all(table[0], "href", "") {
		links++
		href, _ := attr(a, "href")
		if r := s.see(href, cookie); r.status != 200 || r.value("q") != "code:486" {
			t.Errorf("%s: %d", href, r.status)
		}
	}
	if sum < 20 || sum > calls+5 || bars != links || bars == 0 {
		t.Errorf("%d calls counted of %d, %d bars, %d rows", sum, calls, bars, links)
	}
	// Longer than what can be counted: the reason is enough.
	if p = s.see(path(5000), cookie); p.status != 400 || !strings.Contains(p.one("why"), "AZ-1305") {
		t.Errorf("%d", p.status)
	}
	// A whole number may.
	if p = s.see(strings.Replace(path(5000), "code%3A486", "number%3A5550142", 1), cookie); p.status != 200 {
		t.Errorf("a whole number: %d", p.status)
	}
}

// What the collector answers when it is busy, slow or without its database.
//
// Requirements: 005/FR-012, 005/FR-026, 005/FR-029
func TestSearchSaysWhatIsMissing(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	from, to := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	path := find("tenant:a", "from", from.Format(time.RFC3339), "to", to.Format(time.RFC3339))
	one := []api.FoundCall{{Call: api.Call{CallUUID: "0198", FirstAt: from}, Detail: "expired", Rehydrated: true}}
	answer := func(calls []api.FoundCall, change func(*api.Calls)) seen {
		t.Helper()
		c := &api.Calls{Calls: calls, PageInfo: api.PageInfo{Range: api.Range{From: from, To: to}, CompleteFrom: from}}
		if change != nil {
			change(c)
		}
		s.ui.Finds(func(*api.Caller, api.SearchRequest) (*api.Calls, error) { return c, nil })
		return s.see(path, cookie)
	}
	next := func(c *api.Calls) { c.Next = new("abc") }

	p := answer(one, nil)
	if _, cells := p.rows(); p.one("count") != "1 call" || slices.Contains(cells[0][1:13], "0") || strings.Count(strings.Join(cells[0], "|"), "–") != 12 {
		t.Errorf("one: %q %q", p.one("count"), cells)
	}
	if !strings.Contains(p.body, "Only this summary") || !strings.Contains(p.body, "From the archive") {
		t.Error("the state of the row is not said")
	}
	if p = answer(one, next); !strings.Contains(p.one("count"), "there are more") || p.href("next") != path[:8]+"cursor=abc&"+path[8:] {
		t.Errorf("more: %q %q", p.one("count"), p.href("next"))
	}
	if p = answer(one, func(c *api.Calls) {
		c.Partial, c.Reason, c.CompleteFrom = true, new("timeout"), from.Add(40*time.Minute)
		next(c)
	}); !strings.Contains(p.body, "from 1 Dec 2026, 10:40:00 UTC to 1 Dec 2026, 11:00:00 UTC") || !strings.Contains(p.href("continue"), "cursor=abc") || p.href("next") != "" {
		t.Error("partial:", p.body)
	}
	if p = answer(nil, func(c *api.Calls) { c.NotMeasured, c.OldestStored = []string{"tenant"}, new(from.Add(time.Minute)) }); !strings.Contains(p.body, "does not measure: tenant") || !strings.Contains(p.body, "oldest stored day") {
		t.Error("not measured:", p.body)
	}

	for _, x := range []struct {
		err    error
		status int
		code   string
	}{
		{errcode.New(errcode.APIStorageNotAvailable), http.StatusServiceUnavailable, "AZ-1325"},
		{errcode.New(errcode.SearchBusy), http.StatusServiceUnavailable, "AZ-1307"},
	} {
		s.ui.Finds(func(*api.Caller, api.SearchRequest) (*api.Calls, error) { return nil, x.err })
		p := s.see(path, cookie)
		if p.status != x.status || !strings.Contains(p.one("why"), x.code) || p.value("q") != "tenant:a" || len(all(p.Node, "href", path)) == 0 || len(all(p.Node, "data-row", "")) != 0 {
			t.Errorf("%s: %d %s", x.code, p.status, p.one("why"))
		}
	}
}

// Requirements: 005/FR-012, 005/FR-022, 005/FR-026
func TestSearchRecords(t *testing.T) {
	s := withCalls(t, anyRange)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	s.ui.Finds(func(c *api.Caller, r api.SearchRequest) (*api.Calls, error) {
		r.Limit = 10
		return c.Search(r)
	})
	n := len(s.records())
	r := s.do(asked{path: find("", "last", "399d"), cookie: cookie})
	path := r.Header.Get("Location")
	pages := 0
	for next := path; next != ""; pages++ {
		p := s.see(next, cookie)
		if p.status != 200 {
			t.Fatal(p.status)
		}
		if next = p.href("next"); next == "" && !strings.Contains(p.one("count"), "last page") {
			t.Errorf("%q", p.one("count"))
		}
	}
	got := s.records()[n:]
	if pages < 3 || len(got) != 1 || string(got[0].Action) != "search" || got[0].Calls == nil {
		t.Errorf("%d pages left %d records: %+v", pages, len(got), got)
	}
	// Who may not see calls has no search.
	if x := s.do(asked{path: path}); x.StatusCode != http.StatusSeeOther || !strings.HasPrefix(x.Header.Get("Location"), "/sign-in?next=%2Fsearch%3F") {
		t.Errorf("without a session: %d %s", x.StatusCode, x.Header.Get("Location"))
	}
	if first := s.do(asked{path: "/", cookie: cookie}); first.Header.Get("Location") != "/live" {
		t.Errorf("the first screen is %q", first.Header.Get("Location"))
	}
}
