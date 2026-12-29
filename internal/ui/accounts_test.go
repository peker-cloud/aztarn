// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

var root = accounts.By{Actor: state.Actor{User: "root"}}

func nothing(accounts.Changed) error { return nil }

func (s *site) post(path, cookie string, form url.Values) *http.Response {
	s.t.Helper()
	if form == nil {
		form = url.Values{}
	}
	return s.do(asked{method: "POST", path: path, cookie: cookie, form: form})
}

// cookieOf is the one that an answer sets.
func (s *site) cookieOf(r *http.Response) string {
	s.t.Helper()
	if len(r.Cookies()) != 1 {
		s.t.Fatalf("%d, cookies %v\n%s", r.StatusCode, r.Cookies(), text(r))
	}
	return r.Cookies()[0].Name + "=" + r.Cookies()[0].Value
}

// enter signs somebody in, with their code when they have a second factor.
func (s *site) enter(p webrig.Person) string {
	s.t.Helper()
	r := s.post("/sign-in", "", url.Values{"name": {p.Name}, "password": {webrig.Password}})
	cookie := s.cookieOf(r)
	if p.Key == "" {
		return cookie
	}
	if to := r.Header.Get("Location"); to != "/sign-in/code" {
		s.t.Fatalf("to %q", to)
	}
	return s.cookieOf(s.post("/sign-in/code", cookie, url.Values{"code": {s.Next(p.Key)}}))
}

// setup is the session of somebody whose password has to change. The account
// is made once.
func (s *site) setup(name string) string {
	s.t.Helper()
	u, err := s.Accounts.Named(name)
	password := ""
	if err != nil {
		u, password, err = s.Accounts.CreateUser(s.t.Context(), root, accounts.UserValues{Name: name, Roles: []string{accounts.RoleViewer}}, nothing)
	} else {
		password, _, err = s.Accounts.ResetPassword(s.t.Context(), root, u.ID, nothing)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return s.cookieOf(s.post("/sign-in", "", url.Values{"name": {name}, "password": {password}}))
}

// audit is the administrative record until now.
func (s *site) audit() (out string) {
	s.t.Helper()
	files, _ := filepath.Glob(filepath.Join(s.Config().State.Dir, "audit", "*.jsonl"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			s.t.Fatal(err)
		}
		out += string(b)
	}
	return out
}

var keyOf = regexp.MustCompile(`id="factor-key">([A-Z2-7 -]+)<`)

// The first administrator, from the command to the live panel.
//
// Requirements: 008/FR-002, 008/FR-004, 008/FR-006, 008/FR-016
func TestFirstAdministrator(t *testing.T) {
	s := open(t)
	_, token := s.Token("wall", nil)
	was := s.signIn(token, false)
	page := text(s.do(asked{path: "/sign-in"}))
	if !strings.Contains(page, "aztarn collector user create-admin") || strings.Contains(page, `id="password"`) {
		t.Errorf("without accounts: %s", page)
	}
	_, one, err := s.Accounts.CreateAdmin(t.Context(), root, "ann", nothing)
	if err != nil {
		t.Fatal(err)
	}
	page = text(s.do(asked{path: "/sign-in?next=%2Fsearch"}))
	if strings.Contains(page, "create-admin") || !strings.Contains(page, `autocomplete="current-password"`) || !strings.Contains(page, `id="use-token"`) {
		t.Errorf("with one: %s", page)
	}
	n := len(s.records())
	r := s.post("/sign-in", "", url.Values{"name": {" Ann"}, "password": {one}, "next": {"/search"}, "zone": {"Europe/Madrid"}})
	setup := s.cookieOf(r)
	if to := r.Header.Get("Location"); r.StatusCode != http.StatusSeeOther || to != "/sign-in/password?next=%2Fsearch" {
		t.Fatalf("%d to %q", r.StatusCode, to)
	}
	// Nothing else opens, and no step can be skipped.
	for _, path := range []string{"/", "/live", "/users", "/account", "/sign-in/enroll", "/sign-in/code"} {
		if r := s.do(asked{path: path, cookie: setup}); r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(r.Header.Get("Location"), "/sign-in/password") {
			t.Errorf("%s: %d to %q", path, r.StatusCode, r.Header.Get("Location"))
		}
	}
	if r := s.post("/sign-in/enroll", setup, url.Values{"code": {"000000"}}); r.Header.Get("Location") != "/sign-in/password" {
		t.Errorf("a step was skipped: %d", r.StatusCode)
	}
	choose := func(p, again string) *http.Response {
		return s.post("/sign-in/password", setup, url.Values{"username": {"ann"}, "new": {p}, "again": {again}, "next": {"/search"}})
	}
	for _, x := range [][2]string{{"short", "short"}, {webrig.Password, "another one here"}, {one, one}, {"ann ann ann ann", "ann ann ann ann"}} {
		r := choose(x[0], x[1])
		body := text(r)
		if r.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "AZ-1703") || strings.Contains(body, x[0]+`"`) {
			t.Errorf("%q: %d", x[0], r.StatusCode)
		}
	}
	if r := choose(webrig.Password, webrig.Password); r.Header.Get("Location") != "/sign-in/enroll?next=%2Fsearch" || len(r.Cookies()) != 0 {
		t.Fatalf("%d to %q", r.StatusCode, r.Header.Get("Location"))
	}
	page = text(s.do(asked{path: "/sign-in/enroll?next=%2Fsearch", cookie: setup}))
	key := keyOf.FindStringSubmatch(page)
	if key == nil || !strings.Contains(page, `class="qr"`) || strings.Contains(page, "<img class=\"qr") {
		t.Fatalf("%s", page)
	}
	if again := keyOf.FindStringSubmatch(text(s.do(asked{path: "/sign-in/enroll", cookie: setup}))); again == nil || again[1] != key[1] {
		t.Error("opening it again changed the key")
	}
	if r := s.post("/sign-in/enroll", setup, url.Values{"code": {"12345"}}); r.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text(r), "AZ-1704") {
		t.Errorf("a wrong code: %d", r.StatusCode)
	}
	if s.do(asked{path: "/search", cookie: was}).StatusCode != http.StatusOK {
		t.Error("the token stopped before the first administrator is ready")
	}
	r = s.post("/sign-in/enroll", setup, url.Values{"code": {s.Next(key[1])}, "next": {"/search"}})
	cookie := s.cookieOf(r)
	page = text(r)
	if r.StatusCode != http.StatusOK || cookie == setup || !strings.Contains(page, `href="/search"`) || !strings.Contains(page, "data-once") {
		t.Fatalf("%d %s", r.StatusCode, page)
	}
	codes := regexp.MustCompile(`(?m)^([a-z0-9]{4,}-[a-z0-9-]+)`).FindAllString(page[strings.Index(page, `id="codes"`):], -1)
	if r := s.do(asked{path: "/search", cookie: cookie}); r.StatusCode != http.StatusOK || !strings.Contains(text(r), "ann") {
		t.Errorf("signed in: %d", r.StatusCode)
	}
	if r := s.do(asked{path: "/live", cookie: setup}); r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(r.Header.Get("Location"), "/sign-in?") {
		t.Errorf("the session of the setup goes on: %d %s", r.StatusCode, r.Header.Get("Location"))
	}

	// From here on a token opens only the monitoring screen.
	if r := s.do(asked{path: "/search", cookie: was}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("the session of the token goes on: %d", r.StatusCode)
	}
	r = s.post("/sign-in", "", url.Values{"token": {token}})
	if page := text(r); r.StatusCode != http.StatusForbidden || !strings.Contains(page, "AZ-1712") || !strings.Contains(page, `id="token-opens"`) || strings.Contains(page, token) {
		t.Errorf("a token: %d %s", r.StatusCode, page)
	}
	screen := s.signIn(token, true)
	if r := s.do(asked{path: "/live", cookie: screen}); r.StatusCode != http.StatusOK {
		t.Errorf("the monitoring screen: %d", r.StatusCode)
	}

	want := []string{"session.begin setup", "session.end setup finished", "session.begin normal", "session.end normal token", "access.denied AZ-1712", "session.begin monitoring"}
	got := slices.DeleteFunc(s.actions(n), func(x string) bool { return strings.HasPrefix(x, "search") || strings.HasPrefix(x, "live") })
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("records %q", got)
	}
	kept := s.Logs()
	for _, r := range s.records() {
		b, _ := json.Marshal(r)
		kept += string(b)
	}
	for _, x := range append(codes, one, webrig.Password, key[1], strings.NewReplacer(" ", "", "-", "").Replace(key[1]), cookie[strings.Index(cookie, ".")+1:]) {
		if strings.Contains(kept, x) {
			t.Errorf("%q is in the log or the access record", x)
		}
	}
	if len(codes) != 10 {
		t.Errorf("%d recovery codes in %s", len(codes), page)
	}

	// The next time it asks for the code. A recovery code works once.
	r = s.post("/sign-in", "", url.Values{"name": {"ann"}, "password": {webrig.Password}})
	if setup = s.cookieOf(r); r.Header.Get("Location") != "/sign-in/code" {
		t.Fatalf("to %q", r.Header.Get("Location"))
	}
	if r := s.post("/sign-in/code", setup, url.Values{"code": {codes[0]}}); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/" || s.cookieOf(r) == setup {
		t.Errorf("a recovery code: %d %s", r.StatusCode, text(r))
	}
	setup = s.cookieOf(s.post("/sign-in", "", url.Values{"name": {"ann"}, "password": {webrig.Password}}))
	if r := s.post("/sign-in/code", setup, url.Values{"code": {codes[0]}}); r.StatusCode != http.StatusUnauthorized || !strings.Contains(text(r), "AZ-1701") {
		t.Errorf("a recovery code twice: %d", r.StatusCode)
	}
	if r := s.post("/sign-in/cancel", setup, nil); r.Header.Get("Location") != "/sign-in" {
		t.Errorf("cancelled: %d", r.StatusCode)
	}
	if r := s.do(asked{path: "/sign-in/code", cookie: setup}); r.Header.Get("Location") != "/sign-in" {
		t.Errorf("after cancelling: %q", r.Header.Get("Location"))
	}
}

// Requirements: 008/FR-001, 008/FR-005, 008/FR-012
func TestSignInOfAPersonRefused(t *testing.T) {
	s := open(t)
	ann, off := s.Person("ann", accounts.Limits{}, accounts.RoleViewer), s.Person("off", accounts.Limits{}, accounts.RoleViewer)
	if _, _, err := s.Accounts.SetState(root, off.ID, accounts.Disabled, nothing); err != nil {
		t.Fatal(err)
	}
	first := ""
	for _, x := range [][2]string{{"ann", "wrong"}, {"nobody", webrig.Password}, {"off", webrig.Password}, {"my secret password!", "x"}, {"", ""}} {
		n := len(s.records())
		r := s.post("/sign-in", "", url.Values{"name": {x[0]}, "password": {x[1]}})
		body := requestID.ReplaceAllString(text(r), "ID")
		if first == "" {
			first = body
		}
		if r.StatusCode != http.StatusUnauthorized || len(r.Cookies()) != 0 || body != first || !strings.Contains(body, "AZ-1701") {
			t.Errorf("%q: %d, or another answer", x[0], r.StatusCode)
		}
		all := s.records()
		if len(all) == n {
			continue // several failures of one address are one record
		}
		last := all[len(all)-1]
		if known := x[0] == "ann" || x[0] == "off"; (last.Who != nil) != known || last.Object == nil || last.Object.Method != "password" {
			t.Errorf("%q: record %+v", x[0], last)
		}
		s.Clock.Forward(2 * time.Minute)
	}
	b, _ := json.Marshal(s.records())
	if kept := s.Logs() + string(b); strings.Contains(kept, "nobody") || strings.Contains(kept, "my secret") {
		t.Error("a name that nobody has was kept")
	}
	if s.enter(ann) == "" {
		t.Error("ann cannot sign in")
	}
}

// Requirements: 008/FR-002, 008/FR-004, 008/FR-016
func TestMyAccount(t *testing.T) {
	s := open(t)
	ann := s.Person("ann", accounts.Limits{Nodes: []string{"edge-a"}}, accounts.RoleViewer)
	here, there := s.enter(ann), s.enter(ann)
	opens := func(cookie string) bool {
		return s.do(asked{path: "/account", cookie: cookie}).StatusCode == http.StatusOK
	}
	page := text(s.do(asked{path: "/account", cookie: here}))
	for _, x := range []string{"Viewer", "nodes: edge-a", "192.0.2.1", `id="end-others"`, `id="open-account"`, "It is off"} {
		if !strings.Contains(page, x) {
			t.Errorf("no %q in %s", x, page)
		}
	}
	change := func(current, p string) *http.Response {
		return s.post("/account/password", here, url.Values{"username": {"ann"}, "current": {current}, "new": {p}, "again": {p}})
	}
	if r := change("wrong", "another good sentence"); r.StatusCode != http.StatusUnauthorized || !strings.Contains(text(r), "AZ-1701") || !opens(here) {
		t.Errorf("a wrong password: %d", r.StatusCode)
	}
	if r := change(webrig.Password, "another good sentence"); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d %s", r.StatusCode, text(r))
	}
	if !opens(here) || opens(there) {
		t.Error("the other sessions have to end, and this one to go on")
	}
	if r := change("another good sentence", webrig.Password); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("back: %d", r.StatusCode)
	}

	// The second factor.
	key := keyOf.FindStringSubmatch(text(s.do(asked{path: "/account/second-factor", cookie: here})))
	if key == nil {
		t.Fatal("no key")
	}
	if r := s.post("/account/second-factor", here, url.Values{"current": {"wrong"}, "code": {s.Next(key[1])}}); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("without the password: %d", r.StatusCode)
	}
	r := s.post("/account/second-factor", here, url.Values{"current": {webrig.Password}, "code": {s.Next(key[1])}})
	if page := text(r); r.StatusCode != http.StatusOK || !strings.Contains(page, `id="codes"`) || !opens(here) {
		t.Fatalf("%d %s", r.StatusCode, page)
	}
	ann.Key = key[1]
	there = s.enter(ann)
	if r := s.post("/account/recovery-codes", here, url.Values{"current": {webrig.Password}}); r.StatusCode != http.StatusOK || !strings.Contains(text(r), `id="codes"`) {
		t.Errorf("new codes: %d", r.StatusCode)
	}
	if r := s.post("/account/sessions/end", here, nil); r.StatusCode != http.StatusSeeOther || !opens(here) || opens(there) {
		t.Errorf("end the others: %d", r.StatusCode)
	}
	if r := s.post("/account/second-factor/remove", here, url.Values{"current": {webrig.Password}}); r.StatusCode != http.StatusSeeOther || !opens(here) {
		t.Errorf("removed: %d %s", r.StatusCode, text(r))
	}
	ann.Key = ""
	there = s.enter(ann)
	list := regexp.MustCompile(`name="id" value="([0-9a-f]+)"`).FindStringSubmatch(text(s.do(asked{path: "/account", cookie: here})))
	if list == nil {
		t.Fatal("no session to end")
	}
	if r := s.post("/account/sessions/end", here, url.Values{"id": {list[1]}}); r.StatusCode != http.StatusSeeOther || opens(there) {
		t.Errorf("end one: %d", r.StatusCode)
	}
	bob := s.enter(s.Person("bob", accounts.Limits{}, accounts.RoleViewer))
	mine := strings.TrimPrefix(here, "aztarn-local=")
	if r := s.post("/account/sessions/end", bob, url.Values{"id": {mine[:strings.Index(mine, ".")]}}); r.StatusCode != http.StatusNotFound || !opens(here) {
		t.Errorf("the session of another person: %d", r.StatusCode)
	}

	// More permissions give the session another secret (FR-004). What the
	// page asks for by itself still works for a moment.
	u, _ := s.Accounts.User(ann.ID)
	if _, _, err := s.Accounts.ChangeUser(root, ann.ID, u.Version, accounts.UserValues{Name: "ann", Roles: []string{accounts.RoleOperator}, Limits: u.Limits}, accounts.Active, nothing); err != nil {
		t.Fatal(err)
	}
	r = s.do(asked{path: "/account", cookie: here})
	if now := s.cookieOf(r); now == here || !opens(now) || !opens(here) {
		t.Error("the secret did not change, or too soon")
	} else if s.Clock.Forward(2 * time.Minute); opens(here) || !opens(now) {
		t.Error("the former secret goes on")
	}
}

// Requirements: 008/FR-006, 008/FR-008, 008/FR-012, 008/FR-019, 008/FR-029
func TestUsersPages(t *testing.T) {
	s := open(t)
	admin := s.Person("root", accounts.Limits{}, accounts.RoleAdmin)
	cookie := s.enter(admin)
	r := s.post("/users", cookie, url.Values{"name": {"bob"}, "display_name": {"Bob <b>"}, "role": {accounts.RoleViewer, accounts.RoleOperator}, "node": {"edge-a"}})
	page := text(r)
	one := regexp.MustCompile(`data-once="">\s*([^<]+)<`).FindStringSubmatch(page)
	if r.StatusCode != http.StatusOK || one == nil {
		t.Fatalf("%d %s", r.StatusCode, page)
	}
	bob, err := s.Accounts.Named("bob")
	if err != nil || len(bob.Roles) != 2 || !slices.Equal(bob.Limits.Nodes, []string{"edge-a"}) || bob.Generation != 0 {
		t.Fatalf("%+v %v", bob, err)
	}
	at := "/users/" + bob.ID
	page = text(s.do(asked{path: "/users?find=BO&state=active", cookie: cookie}))
	if !strings.Contains(page, at) || !strings.Contains(page, "Bob &lt;b&gt;") || strings.Contains(page, "/users/"+admin.ID) || !strings.Contains(page, "1 of 2 accounts") || !strings.Contains(page, "setup not finished") {
		t.Errorf("the list: %s", page)
	}
	if r := s.post("/users", cookie, url.Values{"name": {"BOB"}}); r.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text(r), "AZ-1715") {
		t.Errorf("the same name: %d", r.StatusCode)
	}
	in := s.post("/sign-in", "", url.Values{"name": {"bob"}, "password": {one[1]}})
	if in.Header.Get("Location") != "/sign-in/password" {
		t.Errorf("the one-time password %q: %d", one, in.StatusCode)
	}

	page = text(s.do(asked{path: at, cookie: cookie}))
	if i, j := strings.Index(page, `id="disable"`), strings.Index(page, `id="change-user"`); i < 0 || j < i || strings.Contains(page, "/delete") {
		t.Errorf("disabling comes first, and deleting only later: %s", page)
	}
	if r := s.post(at, cookie, url.Values{"version": {"1"}, "name": {"bob"}, "role": {accounts.RoleViewer}}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("changed: %d %s", r.StatusCode, text(r))
	}
	if r := s.post(at, cookie, url.Values{"version": {"1"}, "name": {"bobby"}, "role": {accounts.RoleViewer}}); r.StatusCode != http.StatusConflict || !strings.Contains(text(r), "AZ-1705") {
		t.Errorf("two changes from one version: %d", r.StatusCode)
	}
	if err := s.Accounts.ChoosePassword(t.Context(), bob.ID, webrig.Password, nil); err != nil {
		t.Fatal(err)
	}
	his := s.enter(webrig.Person{Name: "bob"})
	act := func(do string) *http.Response { return s.post(at+"/action", cookie, url.Values{"do": {do}}) }
	signedIn := func() bool { return s.do(asked{path: "/account", cookie: his}).StatusCode == http.StatusOK }
	if !strings.Contains(text(s.do(asked{path: at, cookie: cookie})), `id="open-sessions"`) || !signedIn() {
		t.Error("his session is not in the page")
	}
	if r := act("end-sessions"); r.StatusCode != http.StatusSeeOther || signedIn() {
		t.Errorf("end his sessions: %d", r.StatusCode)
	}
	his = s.enter(webrig.Person{Name: "bob"})
	if r := s.do(asked{path: "/users", cookie: his}); r.StatusCode != http.StatusForbidden {
		t.Errorf("he opens the users: %d", r.StatusCode)
	}
	if r := s.do(asked{path: at + "/delete", cookie: cookie}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("deleting an active account: %d", r.StatusCode)
	}
	if r := s.post(at+"/delete", cookie, nil); r.StatusCode != http.StatusConflict || !strings.Contains(text(r), "AZ-1709") {
		t.Errorf("deleting an active account: %d", r.StatusCode)
	}
	if r := act("disable"); r.StatusCode != http.StatusSeeOther || signedIn() {
		t.Errorf("disabled: %d", r.StatusCode)
	}
	if page := text(s.do(asked{path: at, cookie: cookie})); !strings.Contains(page, `id="enable"`) || !strings.Contains(page, at+"/delete") {
		t.Errorf("a disabled account: %s", page)
	}
	if r := act("enable"); r.StatusCode != http.StatusSeeOther {
		t.Errorf("enabled: %d", r.StatusCode)
	}
	if r := act("reset-password"); r.StatusCode != http.StatusOK || !strings.Contains(text(r), "data-once") {
		t.Errorf("reset: %d", r.StatusCode)
	}
	if r := act("explode"); r.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown: %d", r.StatusCode)
	}

	// The last administrator stays one.
	mine := "/users/" + admin.ID
	me, _ := s.Accounts.User(admin.ID)
	for name, r := range map[string]*http.Response{
		"disabled": s.post(mine+"/action", cookie, url.Values{"do": {"disable"}}),
		"no role":  s.post(mine, cookie, url.Values{"version": {strconv.Itoa(me.Version)}, "name": {"root"}}),
	} {
		if body := text(r); r.StatusCode != http.StatusConflict || !strings.Contains(body, "AZ-1706") {
			t.Errorf("%s: %d %s", name, r.StatusCode, body)
		}
	}
	if r := s.post("/users/sign-in-tokens", cookie, url.Values{"state": {"always"}}); r.StatusCode != http.StatusSeeOther || !s.Accounts.TokensOpenAll() {
		t.Errorf("tokens: %d", r.StatusCode)
	}
	act("disable")
	page = text(s.do(asked{path: at + "/delete", cookie: cookie}))
	if !strings.Contains(page, "What is lost") || !strings.Contains(page, "What stays") {
		t.Errorf("%s", page)
	}
	if r := s.post(at+"/delete", cookie, nil); r.StatusCode != http.StatusSeeOther || s.Accounts.Exists(bob.ID) {
		t.Errorf("deleted: %d", r.StatusCode)
	}
	if r := s.do(asked{path: at, cookie: cookie}); r.StatusCode != http.StatusNotFound {
		t.Errorf("after deleting: %d", r.StatusCode)
	}
	audit := s.audit()
	for _, x := range []string{"user.create", "user.change", "user.sessions_end", "user.disable", "user.enable", "user.password", "sign_in.tokens", "user.delete"} {
		if !strings.Contains(audit, `"action":"`+x+`"`) {
			t.Errorf("no record of %s", x)
		}
	}
	if !strings.Contains(audit, `"actor":{"kind":"user","id":"`+admin.ID+`","user":"root","from":"192.0.2.1"`) || strings.Contains(audit, one[1]) {
		t.Errorf("records: %s", audit)
	}
}

// Requirements: 008/FR-002, 008/FR-007, 008/FR-008, 008/FR-019
func TestRolesPages(t *testing.T) {
	s := open(t)
	cookie := s.enter(s.Person("root", accounts.Limits{}, accounts.RoleAdmin))
	page := text(s.do(asked{path: "/roles", cookie: cookie}))
	for _, x := range []string{"Viewer", "Operator", "Listener", "Administrator", `value="users.manage"`, `aria-current="page"`} {
		if !strings.Contains(page, x) {
			t.Errorf("no %q", x)
		}
	}
	for _, p := range access.Permissions { // each one once, with what it allows
		if n := strings.Count(page, `value="`+string(p)+`"`); n != 1 {
			t.Errorf("%s is %d times in the form", p, n)
		}
	}
	// One of Aztarn is not changed, but another is made like it.
	page = text(s.do(asked{path: "/roles/operator", cookie: cookie}))
	if strings.Contains(page, "change-role") || !strings.Contains(page, "/roles?like=operator") || strings.Contains(page, "rules.manage") {
		t.Errorf("%s", page)
	}
	page = text(s.do(asked{path: "/roles?like=operator", cookie: cookie}))
	if !strings.Contains(page, `value="Operator (copy)"`) || strings.Count(page, " checked") != 5 {
		t.Errorf("a copy: %s", page)
	}
	refused := func(name string, r *http.Response, status int, code string) {
		t.Helper()
		if body := text(r); r.StatusCode != status || !strings.Contains(body, code) {
			t.Errorf("%s: %d %s", name, r.StatusCode, body)
		}
	}
	refused("without what it needs", s.post("/roles", cookie, url.Values{"name": {"rules"}, "permission": {"rules.manage"}}), http.StatusBadRequest, "rules.manage also needs calls.view")
	r := s.post("/roles", cookie, url.Values{"name": {"rules"}, "permission": {"rules.manage", "calls.view"}})
	at, _, _ := strings.Cut(r.Header.Get("Location"), "?")
	if r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(at, "/roles/") {
		t.Fatalf("%d to %q", r.StatusCode, at)
	}
	bob := s.Person("bob", accounts.Limits{}, strings.TrimPrefix(at, "/roles/"))
	his := s.enter(bob)
	opens := func(path string) bool { return s.do(asked{path: path, cookie: his}).StatusCode == http.StatusOK }
	if !opens("/rules/profiles") || opens("/roles") {
		t.Error("the role does not allow what it says")
	}
	page = text(s.do(asked{path: at, cookie: cookie}))
	if !strings.Contains(page, "/users/"+bob.ID) || strings.Contains(page, `id="delete"`) {
		t.Errorf("who has it: %s", page)
	}
	refused("deleted while somebody has it", s.post(at+"/delete", cookie, nil), http.StatusBadRequest, "AZ-13")
	if r := s.post(at, cookie, url.Values{"version": {"1"}, "name": {"rules"}, "permission": {"calls.view"}}); r.StatusCode != http.StatusSeeOther || opens("/rules/profiles") || !opens("/live") {
		t.Errorf("a permission withdrawn: %d", r.StatusCode)
	}
	refused("two changes from one version", s.post(at, cookie, url.Values{"version": {"1"}, "name": {"rules"}, "permission": {"calls.view"}}), http.StatusConflict, "AZ-1705")
	b, _ := s.Accounts.User(bob.ID)
	if r := s.post("/users/"+bob.ID, cookie, url.Values{"version": {strconv.Itoa(b.Version)}, "name": {"bob"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d %s", r.StatusCode, text(r))
	}
	if page := text(s.do(asked{path: at, cookie: cookie})); !strings.Contains(page, `id="nobody"`) || !strings.Contains(page, `id="delete"`) {
		t.Errorf("nobody has it: %s", page)
	}
	if r := s.post(at+"/delete", cookie, nil); r.StatusCode != http.StatusSeeOther || s.do(asked{path: at, cookie: cookie}).StatusCode != http.StatusNotFound {
		t.Errorf("deleted: %d", r.StatusCode)
	}
	audit := s.audit()
	for _, x := range []string{"role.create", "role.change", "role.delete"} {
		if !strings.Contains(audit, `"action":"`+x+`"`) {
			t.Errorf("no record of %s", x)
		}
	}
}

// Requirements: 008/FR-023, 008/FR-026
func TestSearchesOfARole(t *testing.T) {
	s := open(t)
	admin := s.Person("root", accounts.Limits{}, accounts.RoleAdmin)
	ann := s.Person("ann", accounts.Limits{}, accounts.RoleOperator)
	ben := s.Person("ben", accounts.Limits{}, accounts.RoleOperator, accounts.RoleViewer)
	cat := s.Person("cat", accounts.Limits{}, accounts.RoleViewer)
	hers, his, others := s.enter(ann), s.enter(ben), s.enter(cat)
	form := text(s.do(asked{path: "/search?q=code:486&from=" + url.QueryEscape(savedFrom) + "&to=" + url.QueryEscape(savedTo), cookie: hers}))
	if !strings.Contains(form, `name="role" value="operator"`) || strings.Contains(form, `name="role" value="viewer"`) {
		t.Error("the form does not have her roles, and only them")
	}
	r := s.post("/saved-searches", hers, url.Values{"name": {"Busy <ones>"}, "q": {"code:486"}, "last": {"24h"}, "role": {accounts.RoleOperator}})
	all := s.do(asked{path: r.Header.Get("Location"), cookie: hers}).Header.Get("Location")
	if all == "" { // it already has a range
		all = r.Header.Get("Location")
	}
	if r.StatusCode != http.StatusSeeOther || !strings.Contains(all, "saved=") {
		t.Fatalf("%d %s", r.StatusCode, text(r))
	}
	if r := s.post("/saved-searches", hers, url.Values{"name": {"x"}, "q": {""}, "last": {"24h"}, "role": {accounts.RoleAdmin}}); r.StatusCode != http.StatusBadRequest || !strings.Contains(text(r), "roles that you have") {
		t.Errorf("a role of others: %d", r.StatusCode)
	}
	if page := text(s.do(asked{path: all, cookie: his})); !strings.Contains(page, "Busy &lt;ones&gt;") || !strings.Contains(page, "who has the role: operator") || strings.Contains(page, `id="change-saved"`) {
		t.Error("who has the role does not have the search, or can change it")
	}
	if page := text(s.do(asked{path: "/search", cookie: others})); strings.Contains(page, "Busy") {
		t.Error("somebody without the role has it")
	}

	root := s.enter(admin)
	if r := s.post("/users/"+ann.ID+"/action", root, url.Values{"do": {"disable"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatal(r.StatusCode)
	}
	if page := text(s.do(asked{path: all, cookie: his})); !strings.Contains(page, "Busy &lt;ones&gt;") {
		t.Error("a search of a disabled account does not work")
	}
	if r := s.post("/users/"+ann.ID+"/delete", root, nil); r.StatusCode != http.StatusSeeOther {
		t.Fatal(r.StatusCode)
	}
	if page := text(s.do(asked{path: all, cookie: his})); !strings.Contains(page, "by root") {
		t.Error("the search did not pass to who deleted the account")
	}
	if page := text(s.do(asked{path: all, cookie: root})); !strings.Contains(page, `id="change-saved"`) {
		t.Error("its new owner cannot change it")
	}
}
