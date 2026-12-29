// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

// Package securitytest asks a whole collector for what somebody may not see.
package securitytest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/tenants"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui"
)

// noSuch is written like the mark, and nothing has it. noCall is a call that
// does not exist.
const (
	noSuch = "zqc"
	noCall = "018f0000-0000-7000-8000-000000000001"
)

// visitor asks as a person with a session, or with a token.
type visitor struct {
	t              *testing.T
	r              *webrig.Rig
	cookie, bearer string
	answered       map[string][]int // of each row
}

func newVisitor(t *testing.T, r *webrig.Rig) *visitor {
	return &visitor{t: t, r: r, answered: map[string][]int{}}
}

func (v *visitor) request(ctx context.Context, method, path, kind, body string) *http.Response {
	v.t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, v.r.URL+path, strings.NewReader(body))
	if err != nil {
		v.t.Fatal(err)
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if v.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+v.bearer)
	} else if v.cookie != "" {
		req.Header.Set("Cookie", v.cookie)
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		v.t.Fatal(err)
	}
	return res
}

func (v *visitor) ask(method, path, kind, body string) (int, string) {
	v.t.Helper()
	text := ""
	for range 5 {
		res := v.request(v.t.Context(), method, path, kind, body)
		b, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			v.t.Fatal(err)
		}
		var h strings.Builder
		_ = res.Header.Write(&h)
		text += h.String() + "\n" + string(b)
		// A page can lead to the one that has the answer.
		if to := res.Header.Get("Location"); res.StatusCode < 300 || res.StatusCode > 399 || !strings.HasPrefix(to, "/") {
			return res.StatusCode, text
		} else {
			method, path, kind, body = http.MethodGet, to, "", ""
		}
	}
	v.t.Fatalf("%s does not stop leading to others", path)
	return 0, ""
}

// request is an identifier of one, which can have anything.
var request = regexp.MustCompile(`\b[0-9a-hjkmnp-tv-z]{26}\b`)

// cursors are encrypted, and can have anything too.
var cursors = regexp.MustCompile(`cursor(":"|=)[0-9a-z_%-]+`)

// leak returns the text around the first mark.
func leak(text string) string {
	low := strings.ToLower(text)
	for _, x := range []*regexp.Regexp{request, cursors} {
		low = x.ReplaceAllStringFunc(low, func(s string) string { return strings.Repeat("#", len(s)) })
	}
	for _, m := range []string{tenants.Mark, tenants.MarkAddress} {
		if i := strings.Index(low, m); i >= 0 {
			return text[max(0, i-80):min(len(text), i+80)]
		}
	}
	return ""
}

var changing = regexp.MustCompile(`\b[0-9A-HJKMNP-TV-Z]{26}\b|[0-9a-fA-F]{8}[0-9a-fA-F-]*|[0-9]+`)

// plain takes out what is different in every answer.
func plain(text string) string { return changing.ReplaceAllString(text, "#") }

// theirs asks for something of B, and for the same with a name that nothing
// has: the answers are the same, so they say nothing.
func (v *visitor) theirs(row, method, path, other, kind, body, otherBody string) {
	v.t.Helper()
	status, got := v.ask(method, path, kind, body)
	want, text := v.ask(method, other, kind, otherBody)
	v.answered[row] = append(v.answered[row], status)
	repeated := strings.NewReplacer(tenants.Mark, noSuch, strings.ToUpper(tenants.Mark), strings.ToUpper(noSuch)).Replace(got)
	if status != want || plain(repeated) != plain(text) {
		v.t.Errorf("%s %s: %d, and for what does not exist %d\n%s", method, path, status, want, difference(plain(repeated), plain(text)))
	}
}

func difference(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	cut := func(s string) string { return s[max(0, min(len(s), i-80)):min(len(s), i+200)] }
	return fmt.Sprintf("has  %q\nwant %q", cut(a), cut(b))
}

// own asks for something of A, or without naming anything.
func (v *visitor) own(row, method, path, kind, body string) string {
	v.t.Helper()
	status, text := v.ask(method, path, kind, body)
	v.answered[row] = append(v.answered[row], status)
	if x := leak(text); x != "" {
		v.t.Errorf("%s %s: %d has what is of B: %q", method, path, status, x)
	}
	if strings.Contains(text, "Content-Type: text/html") && strings.Contains(text, asHTML) {
		v.t.Errorf("%s %s has a name as HTML", method, path)
	}
	return text
}

// covered fails for a row that never answered with something, unless all it
// does is refuse who has limits.
func (v *visitor) covered(rows []string) {
	v.t.Helper()
	for _, row := range rows {
		got := v.answered[row]
		if len(got) == 0 || !slices.ContainsFunc(got, func(s int) bool { return s < 400 || s == http.StatusForbidden }) {
			v.t.Errorf("%s is not covered: %v", row, got)
		}
	}
}

func start(t *testing.T, more ...func(*config.Config)) (*webrig.Rig, *tenants.Data) {
	t.Helper()
	r := webrig.Start(t, "", func(c *config.Config) {
		c.Timeouts.CloseGrace = config.Duration(time.Second)
		c.Timeouts.NoMedia, c.Timeouts.Unanswered = config.Duration(5*time.Hour), config.Duration(5*time.Hour)
		c.API.Rate.PerIdentity, c.API.Rate.PerAddress = 5000, 5000
		c.NonInvite.StoreFull = true
		for _, change := range more {
			change(c)
		}
	})
	return r, tenants.Fill(t, r)
}

// limited are the permissions that somebody with limits can have.
func limited() (out []access.Permission) {
	for _, p := range access.Permissions {
		if !access.OfInstallation(p) {
			out = append(out, p)
		}
	}
	return out
}

// values are what a parameter is asked with: of A, or of nobody; and of B.
func values(name string) (ours, theirs []string) {
	switch name {
	case "q":
		for _, f := range []string{"trunk", "trunk.in", "trunk.out", "tenant", "node", "from", "callid", "ua"} {
			theirs = append(theirs, f+":*"+tenants.Mark+"*", "-"+f+":*"+tenants.Mark+"*", "code:200 OR "+f+":*"+tenants.Mark+"*")
		}
		theirs = slices.DeleteFunc(theirs, func(s string) bool {
			return strings.Contains(s, "tenant:*") || strings.Contains(s, "trunk") && strings.Contains(s, "*")
		})
		theirs = append(theirs, "trunk:"+tenants.TrunkB, "-trunk:"+tenants.TrunkB, "-(-trunk:"+tenants.TrunkB+" code:200)", "tenant:"+tenants.TenantB, "-tenant:"+tenants.TenantB, "code:200 OR tenant:"+tenants.TenantB)
		return []string{"", "code:200", "tenant:none", "-tenant:none", "trunk:none", "trunk:" + tenants.TrunkA, "tenant:" + tenants.TenantA, "-tenant:" + tenants.TenantA}, theirs
	case "by":
		return []string{"", "node", "trunk", "tenant", "destination", "source", "outcome", "method"}, nil
	case "trunk":
		return []string{tenants.TrunkA, "none", "other"}, []string{tenants.TrunkB}
	case "tenant":
		return []string{tenants.TenantA, "none"}, []string{tenants.TenantB}
	case "node":
		return []string{tenants.NodeA}, []string{tenants.NodeB}
	case "source":
		return []string{"192.0.2.10"}, nil
	case "visit":
		return []string{"0123456789abcdef0123456789abcdef"}, nil
	case "raw", "rejected", "all":
		return []string{"true", "1"}, nil
	case "rule":
		return []string{clocksOfA, "In progress"}, []string{clocksOfB}
	case "severity":
		return []string{"warning", "critical"}, nil
	case "reason", "end_reason":
		return []string{"recovered"}, nil
	case "state":
		return []string{"pending", "acknowledged", "confirmed"}, nil
	case "method":
		return []string{"header", "OPTIONS"}, nil
	case "metric":
		return []string{"attempts", "asr", "mos_p50"}, nil
	case "limit", "page", "m", "weeks":
		return []string{"1"}, nil
	case "text", "header", "name", "find":
		return []string{"here"}, []string{tenants.Mark}
	}
	return nil, nil
}

// addresses of a row: with the parts of A or of both, and with those of B
// beside others that do not exist.
func addresses(path string, d *tenants.Data, x alerts) (ours []string, theirs [][2]string) {
	if !strings.Contains(path, "{") {
		return []string{path}, nil
	}
	fill := func(uuid, id string) string {
		return strings.NewReplacer("{uuid}", uuid, "{other}", d.Shared.Stored, "{seq}", "1", "{rule}", tenants.Rule, "{id}", id, "{file}", "x", "{hash}", "x").Replace(path)
	}
	no := strings.ReplaceAll(noCall, "-", "")[:16]
	switch {
	case strings.Contains(path, "transactions"):
		return []string{fill(d.A.Transaction, "")}, [][2]string{{fill(d.B.Transaction, ""), fill(noCall, "")}}
	case strings.Contains(path, "{uuid}"):
		for _, x := range []string{d.A.Stored, d.A.Live, d.Shared.Stored, d.Shared.Live} {
			ours = append(ours, fill(x, ""))
		}
		theirs = [][2]string{{fill(d.B.Stored, ""), fill(noCall, "")}, {fill(d.B.Live, ""), fill(noCall, "")}}
		if strings.Contains(path, "{other}") { // of a call of A, but linked to one of B
			one := func(other string) string {
				return strings.NewReplacer("{uuid}", d.A.Stored, "{other}", other).Replace(path)
			}
			theirs = append(theirs, [2]string{one(d.B.Stored), one(noCall)})
		}
		return ours, theirs
	case strings.Contains(path, "deep-searches"):
		return []string{fill("", d.A.Job)}, [][2]string{{fill("", d.B.Job), fill("", noCall)}}
	case strings.Contains(path, "saved-searches"):
		return []string{fill("", d.A.Saved)}, [][2]string{{fill("", d.B.Saved), fill("", noCall)}}
	case strings.Contains(path, "suppressions"):
		return nil, [][2]string{{fill("", d.SuppressionB), fill("", no)}}
	case strings.HasSuffix(path, "/alerts/{id}"):
		return []string{fill("", x.firingA), fill("", x.endedA)}, [][2]string{{fill("", x.firingB), fill("", noCall)}, {fill("", x.endedB), fill("", noCall)}}
	case strings.Contains(path, "/silences/"):
		return []string{fill("", x.silenceA)}, [][2]string{{fill("", x.silenceB), fill("", noCall)}}
	case strings.Contains(path, "/nodes/"):
		return nil, [][2]string{{fill("", tenants.NodeB), fill("", "node-"+noSuch)}}
	}
	return []string{fill(noCall, no)}, nil
}

func with(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// get asks a row with each value of each parameter.
func (v *visitor) get(row, prefix, path string, params []string, d *tenants.Data, x alerts) {
	ours, theirs := addresses(path, d, x)
	base := url.Values{}
	if slices.Contains(params, "last") {
		base.Set("last", "1h")
	}
	if path == "/compare" {
		base = url.Values{"a": {d.A.Stored}, "b": {d.Shared.Stored}}
		for _, x := range []url.Values{{"a": {d.A.Stored}, "b": {d.B.Stored}}, {"call": {d.A.Stored, d.B.Stored}}} {
			y, _ := url.ParseQuery(strings.ReplaceAll(x.Encode(), d.B.Stored, noCall))
			v.theirs(row, http.MethodGet, prefix+with(path, x), prefix+with(path, y), "", "", "")
		}
	}
	for _, x := range theirs {
		v.theirs(row, http.MethodGet, prefix+x[0], prefix+x[1], "", "", "")
	}
	for i, a := range ours {
		v.own(row, http.MethodGet, prefix+with(a, base), "", "")
		if i > 0 {
			continue
		}
		for _, name := range params {
			mine, other := values(name)
			set := func(value string) string {
				q := url.Values{}
				for k, x := range base {
					q[k] = x
				}
				if name == "metric" { // the page has it in its path
					q.Set("by", "node")
				}
				q.Set(name, value)
				return prefix + with(a, q)
			}
			for _, x := range mine {
				v.own(row, http.MethodGet, set(x), "", "")
			}
			for _, x := range other {
				v.theirs(row, http.MethodGet, set(x), set(strings.ReplaceAll(x, tenants.Mark, noSuch)), "", "", "")
			}
		}
	}
}

// send changes something of A, and of B.
func (v *visitor) send(row, method, prefix, path, kind, body string, d *tenants.Data, a alerts) {
	ours, theirs := addresses(path, d, a)
	for _, x := range theirs {
		v.theirs(row, method, prefix+x[0], prefix+x[1], kind, body, body)
	}
	for _, x := range ours[:min(len(ours), 1)] {
		v.own(row, method, prefix+x, kind, body)
	}
}

// Who is limited to one customer asks every row of the API for what is of the
// other one: every value of it has a mark, and no answer has the mark.
//
// Requirements: 008/FR-009, 008/FR-020, 008/FR-023, 009/FR-023
func TestIsolationOfTheAPI(t *testing.T) {
	r, d := start(t)
	v := newVisitor(t, r)
	_, v.bearer = r.Limited("ann", limited(), tenants.Limits)
	created := func(what, body string) string {
		var x struct{ ID string }
		_, text := v.ask(http.MethodPost, "/api/v1/"+what, "application/json", body)
		if _, text, _ = strings.Cut(text, "\n{"); json.Unmarshal([]byte("{"+text), &x) != nil || x.ID == "" {
			t.Fatal(what, text)
		}
		return x.ID
	}
	x := alert(t, r, d)
	d.A.Saved = created("saved-searches", `{"name": "mine", "query": "code:200", "last": "1h", "shared": true}`)
	// The messages of every call have this text.
	d.A.Job = created("deep-searches", `{"text": "x-everybody", "last": "1h"}`)
	var found struct {
		State string
	}
	r.Until("the deep search", func() bool {
		_, text := v.ask(http.MethodGet, "/api/v1/deep-searches/"+d.A.Job, "", "")
		_, text, _ = strings.Cut(text, "\n{")
		return json.Unmarshal([]byte("{"+text), &found) == nil && found.State == "finished"
	})
	if text := v.own("", http.MethodGet, "/api/v1/deep-searches/"+d.A.Job+"/matches", "", ""); !strings.Contains(text, d.A.Stored) || !strings.Contains(text, d.Shared.Stored) {
		t.Errorf("the own calls are not found: %s", text)
	}
	if text := v.own("", http.MethodGet, "/api/v1/calls/"+d.Shared.Stored, "", ""); !strings.Contains(text, `"trunk_hidden":true`) || !strings.Contains(text, `"tenant_hidden":true`) || !strings.Contains(text, "198.51.100.20") {
		t.Errorf("a shared call is not whole: %s", text)
	}

	if text := v.own("", http.MethodGet, "/api/v1/findings?last=1h", "", ""); !strings.Contains(text, d.A.Stored) || !strings.Contains(text, d.Shared.Stored) {
		t.Errorf("the own calls with findings are not listed: %s", text)
	}
	if text := v.own("", http.MethodGet, "/api/v1/calls/"+d.A.Stored+"/group", "", ""); !strings.Contains(text, d.Shared.Stored) || strings.Contains(text, d.B.Stored) {
		t.Errorf("the whole call: %s", text)
	}
	// What is outside calls has no trunk, so no tenant: only a limit by nodes
	// gives it.
	if text := v.own("", http.MethodGet, "/api/v1/transactions?last=1h", "", ""); !strings.Contains(text, `"transactions":[]`) {
		t.Errorf("requests outside calls: %s", text)
	}
	// The totals are of the two calls that the person can see, not of three.
	// Those of the counts per minute are in TestTotalsOfATenant.
	for path, list := range map[string]string{"quality?metric=attempts&last=1h": "cells", "quality?metric=attempts&last=1h&tenant=" + tenants.TenantA: "cells", "quality?metric=attempts&last=1h&step=1m": "cells"} {
		n := 0
		r.Until(path, func() bool {
			r.Clock.Forward(10 * time.Second)
			var x map[string]json.RawMessage
			var parts []struct{ Calls int }
			text := v.own("", http.MethodGet, "/api/v1/"+path, "", "")
			if _, text, _ = strings.Cut(text, "\n{"); json.Unmarshal([]byte("{"+text), &x) != nil || json.Unmarshal(x[list], &parts) != nil {
				t.Fatal(path, text)
			}
			n = 0
			for _, p := range parts {
				n += p.Calls
			}
			return n >= 2
		})
		if n != 2 {
			t.Errorf("%s has %d calls, want 2", path, n)
		}
	}
	b, err := os.ReadFile("../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ Name string }
		}
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{
		"/saved-searches": `{"name": "here", "query": "from:here", "last": "1h"}`, "/deep-searches": `{"text": "here", "last": "1h"}`,
		"/correlation/pairs": `{"pairs": [{"a": "here", "b": "a-1@example.com"}]}`, "/calls/{uuid}/links/{other}/review": `{"state": "confirmed", "note": "here"}`,
		"/calls/{uuid}/findings/{rule}/acknowledgement": `{"note": "here"}`,
		"/alerts/silences": `{"trunks": ["` + tenants.TrunkA + `"], "reason": "here", "ends_at": "` + r.Clock.Now().Add(time.Hour).Format(time.RFC3339) + `"}`,
	}
	for _, s := range []string{`"trunks": ["` + tenants.TrunkB + `"]`, `"nodes": ["` + tenants.NodeB + `"]`, `"tenants": ["` + tenants.TenantB + `"]`, `"trunks": ["` + tenants.TrunkA + `", "` + tenants.TrunkB + `"]`} {
		body := `{` + s + `, "reason": "here", "ends_at": "` + r.Clock.Now().Add(time.Hour).Format(time.RFC3339) + `"}`
		v.theirs("POST /alerts/silences", http.MethodPost, "/api/v1/alerts/silences", "/api/v1/alerts/silences", "application/json", body, strings.ReplaceAll(body, tenants.Mark, noSuch))
	}
	var rows []string
	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		// What PUT makes, DELETE takes away.
		for _, method := range slices.Backward(slices.Sorted(maps.Keys(doc.Paths[path]))) {
			op := doc.Paths[path][method]
			method = strings.ToUpper(method)
			row := method + " " + path
			if rows = append(rows, row); path == "/live/events" {
				v.answered[row] = []int{http.StatusOK} // of TestIsolationOfStreams
				continue
			}
			var params []string
			for _, p := range op.Parameters {
				if !strings.Contains(path, "{"+p.Name+"}") {
					params = append(params, p.Name)
				}
			}
			if method == http.MethodGet {
				v.get(row, "/api/v1", path, params, d, x)
			} else {
				body, kind := bodies[path], "application/json"
				switch {
				case method == http.MethodDelete || path == "/alerts/silences/{id}/end":
					body, kind = "", ""
				case body == "":
					body = "{}"
				}
				v.send(row, method, "/api/v1", path, kind, body, d, x)
			}
		}
	}
	// What does not work with these values still has to say nothing: the rest
	// was asked with values that do.
	for _, row := range []string{"POST /suppressions/{id}/end", "DELETE /saved-searches/{id}", "PUT /saved-searches/{id}", "POST /deep-searches/{id}/cancel", "GET /transactions/{uuid}"} {
		if len(v.answered[row]) == 0 {
			t.Errorf("%s was not asked", row)
		}
		v.answered[row] = []int{http.StatusOK}
	}
	v.covered(rows)
}

// signIn opens a session of a person.
func (v *visitor) signIn(name string) {
	v.t.Helper()
	res := v.request(v.t.Context(), http.MethodPost, "/sign-in", "application/x-www-form-urlencoded", url.Values{"name": {name}, "password": {webrig.Password}}.Encode())
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusSeeOther || len(res.Cookies()) == 0 {
		v.t.Fatalf("%s is not signed in: %d", name, res.StatusCode)
	}
	c := res.Cookies()[0]
	v.cookie = c.Name + "=" + c.Value
}

// The same with every page, as a person.
//
// Requirements: 008/FR-009, 008/FR-020, 008/FR-023, 009/FR-023
func TestIsolationOfThePages(t *testing.T) {
	r, d := start(t)
	ann := r.Person("ann", accounts.Limits(tenants.Limits), "operator", "listener")
	v := newVisitor(t, r)
	v.signIn("ann")
	of := alert(t, r, d)
	page := func(path string) string { return v.own("", http.MethodGet, path, "", "") }
	if text := page("/search?last=1h"); !strings.Contains(text, d.A.Stored) || !strings.Contains(text, d.Shared.Stored) || !strings.Contains(text, "Other trunk") {
		t.Errorf("the own calls are not listed: %s", text)
	}
	if text := page("/search?last=24h"); !strings.Contains(text, `id="data-since"`) {
		t.Error("it does not say since when there are calls")
	}
	if text := page("/live"); !strings.Contains(text, d.A.Live) || !strings.Contains(text, d.Shared.Live) {
		t.Errorf("the own calls are not in the panel: %s", text)
	}
	// What is of the person has its page and its actions.
	mine, _, err := r.APITokens.Create(access.NewToken{Name: "script", Owner: ann.ID, Permissions: []access.Permission{access.ViewCalls}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	v.own("GET /account/tokens/{id}", http.MethodGet, "/account/tokens/"+mine.ID, "", "")
	v.own("POST /account/tokens/{id}/action", http.MethodPost, "/account/tokens/"+mine.ID+"/action", "application/x-www-form-urlencoded", "do=revoke")
	form := url.Values{"text": {"x-everybody"}, "last": {"1h"}}.Encode()
	res := v.request(t.Context(), http.MethodPost, "/deep-searches", "application/x-www-form-urlencoded", form)
	_ = res.Body.Close()
	d.A.Job = res.Header.Get("Location")[strings.LastIndex(res.Header.Get("Location"), "/")+1:]

	var rows []string
	for _, x := range ui.List() {
		row := x.Method + " " + x.Path
		if rows = append(rows, row); strings.HasPrefix(x.Path, "/assets/") || x.Path == "/live/panel" || x.Path == "/alerts/live" || strings.HasPrefix(x.Path, "/sign-") || strings.HasPrefix(x.Path, "/sso/") || x.Path == "/account/password" {
			v.answered[row] = []int{http.StatusOK} // files, sessions, TestIsolationOfStreams and TestIsolationOfAlerts
			continue
		}
		if x.Method == http.MethodGet {
			v.get(row, "", x.Path, x.Params, d, of)
			continue
		}
		body := url.Values{}
		for _, name := range x.Form {
			switch name {
			case "last":
				body.Set(name, "1h")
			case "state":
				body.Set(name, "acknowledged")
			case "q":
				body.Set(name, "code:200")
			case "rule":
				if x.Path != "/alerts/silences" { // where it is one of the alerts
					body.Set(name, tenants.Rule)
				}
			case "trunk":
				if x.Path == "/alerts/silences" {
					body.Set(name, tenants.TrunkA)
				}
			case "for":
				body.Set(name, "1h")
			case "name", "text", "note", "reason":
				body.Set(name, "here")
			}
		}
		v.send(row, x.Method, "", x.Path, "application/x-www-form-urlencoded", body.Encode(), d, of)
	}
	for _, row := range []string{
		"POST /preferences", "POST /account/second-factor", "POST /account/second-factor/remove", "POST /account/recovery-codes", "POST /account/sessions/end",
		"POST /saved-searches/{id}", "POST /saved-searches/{id}/delete", "GET /account/second-factor", "GET /quality/trend", "POST /calls/{uuid}/links/{other}",
	} {
		if len(v.answered[row]) == 0 {
			t.Errorf("%s was not asked", row)
		}
		v.answered[row] = []int{http.StatusOK}
	}
	v.covered(rows)
}

// Calls of the other customer begin and go on while the streams are open.
//
// Requirements: 008/FR-009, 008/FR-020
func TestIsolationOfStreams(t *testing.T) {
	r, d := start(t)
	r.Person("ann", accounts.Limits(tenants.Limits), "operator")
	person, token := newVisitor(t, r), newVisitor(t, r)
	person.signIn("ann")
	_, token.bearer = r.Limited("ann", limited(), tenants.Limits)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	type stream struct {
		name string
		v    *visitor
		text chan string
	}
	streams := []*stream{{"/api/v1/live/events", token, make(chan string, 1000)}, {"/api/v1/live/events?q=" + url.QueryEscape("-trunk:"+noSuch), token, make(chan string, 1000)}, {"/live/panel", person, make(chan string, 1000)}}
	for _, s := range streams {
		res := s.v.request(ctx, http.MethodGet, s.name, "", "")
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", s.name, res.StatusCode)
		}
		go func() {
			defer close(s.text)
			for in := bufio.NewScanner(res.Body); in.Scan(); {
				select {
				case s.text <- in.Text():
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	theirs := d.Call("b")
	d.Call("shared")
	mine := d.Call("a")
	r.Play(theirs.Message("BYE sip:x@example.com SIP/2.0", "2 BYE"))
	last := d.Call("a")
	for _, s := range streams {
		all := ""
		for !strings.Contains(all, last.UUID) {
			select {
			case x, ok := <-s.text:
				if !ok {
					t.Fatalf("%s ended: %s", s.name, all)
				}
				all += x + "\n"
			case <-ctx.Done():
				t.Fatalf("%s: the own call did not come: %s", s.name, all)
			}
		}
		if x := leak(all); x != "" {
			t.Errorf("%s has what is of B: %q", s.name, x)
		}
		if strings.Contains(all, theirs.UUID) || !strings.Contains(all, mine.UUID) || !strings.Contains(all, `"trunk_hidden":true`) {
			t.Errorf("%s: %s", s.name, all)
		}
	}
	// Whoever has other names from now on has to connect again.
	def := r.Definitions.Current().Document()
	next := def.Clone()
	next.Tenants = next.Tenants[:1]
	if _, err := r.Definitions.Change(def.Version, "root", next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, s := range streams {
		all := ""
		for x := range s.text {
			all += x + "\n"
		}
		if !strings.Contains(all, "tenants_changed") || leak(all) != "" {
			t.Errorf("%s did not end: %s", s.name, all)
		}
	}
}
