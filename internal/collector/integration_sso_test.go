// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/ldap"
	"github.com/peker-cloud/aztarn/internal/testkit/oidc"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// org is a collector with the providers of an organization.
type org struct {
	*webrig.Rig
	*webrig.SSO
	t *testing.T
}

func newOrg(t *testing.T, change ...func(*config.Config)) *org {
	x := webrig.NewSSO(t)
	// Only the provider ends a session in these tests.
	long := func(c *config.Config) {
		c.UI.SessionIdle, c.UI.SessionMax = config.Duration(24*time.Hour), config.Duration(30*24*time.Hour)
	}
	r := webrig.Start(t, "", append(change, long, x.Config)...)
	x.Join(r)
	return &org{Rig: r, SSO: x, t: t}
}

// browser follows the links of the pages, and keeps the cookies.
type browser struct {
	*http.Client
	o *org
}

func (o *org) browser() *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		o.t.Fatal(err)
	}
	return &browser{&http.Client{Jar: jar}, o}
}

func (b *browser) read(resp *http.Response, err error) (int, string) {
	b.o.t.Helper()
	if err != nil {
		b.o.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		b.o.t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func (b *browser) open(path string) (int, string) {
	b.o.t.Helper()
	return b.read(b.Get(b.o.URL + path))
}

func (b *browser) post(path string, form url.Values) (int, string) {
	b.o.t.Helper()
	return b.read(b.PostForm(b.o.URL+path, form))
}

func (b *browser) in() bool {
	b.o.t.Helper()
	b.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer func() { b.CheckRedirect = nil }()
	b.o.Clock.Forward(time.Second) // below the rate
	status, _ := b.open("/account")
	if status != http.StatusOK && status != http.StatusSeeOther {
		b.o.t.Fatalf("/account: %d", status)
	}
	return status == http.StatusOK
}

// ends waits until the next check of the groups took a session.
func (b *browser) ends(what, why string) {
	b.o.t.Helper()
	b.o.Until(what+": the end of the session", func() bool { return !b.in() })
	b.o.Until(what+": its record", func() bool {
		l := b.o.said("session.end")
		return len(l) > 0 && strings.Contains(object(l[0]), `"reason":"`+why+`"`)
	})
}

func (o *org) named(name string) accounts.Entry {
	o.t.Helper()
	for _, u := range o.Accounts.Users() {
		if u.Kind == accounts.Provider && u.Name == name {
			return u
		}
	}
	o.t.Fatalf("%s has no account", name)
	return accounts.Entry{}
}

func (o *org) token(owner string) string {
	o.t.Helper()
	t, _, err := o.APITokens.Create(access.NewToken{Name: "script", Owner: owner, Permissions: []access.Permission{access.ViewCalls}}, nil)
	if err != nil {
		o.t.Fatal(err)
	}
	return t.ID
}

func (o *org) works(token string) bool { _, ok := o.APITokens.Identity(token); return ok }

// object is what a record is about, as it is in the file.
func object(e audit.Entry) string {
	b, _ := json.Marshal(e.Object)
	return string(b)
}

func (o *org) said(action string) (out []audit.Entry) {
	o.t.Helper()
	p, err := audit.NewReader(o.Runtime.Config().State.Dir, o.Clock).Read(o.t.Context(), "test", &audit.Filter{From: time.Unix(0, 0), To: o.Clock.Now().Add(time.Hour), Action: action}, "", 1000)
	if err != nil {
		o.t.Fatal(err)
	}
	return p.Entries
}

// Requirements: 008/FR-003, 008/FR-012, 008/FR-017, 008/FR-018
func TestSignInWithOIDC(t *testing.T) {
	o := newOrg(t)
	o.Map(webrig.OIDC, "ops", accounts.Limits{}, accounts.RoleOperator)
	b := o.browser()
	if status, page := b.open("/sign-in"); status != 200 || !strings.Contains(page, "Sign in with Example ID") {
		// Without local accounts the page says how to make the first one.
		if !strings.Contains(page, "create-admin") {
			t.Fatalf("%d %s", status, page)
		}
	}
	o.Person("local", accounts.Limits{}, accounts.RoleViewer)

	o.OIDC.Person("nadia", []string{"sales"})
	status, page := b.open("/sso/" + webrig.OIDC)
	if status != http.StatusForbidden || !strings.Contains(page, "AZ-1713") || len(o.Accounts.Users()) != 1 {
		t.Errorf("without a mapping: %d, %d accounts\n%s", status, len(o.Accounts.Users()), page)
	}
	o.OIDC.Person("maria", []string{"ops", "sales"})
	status, page = b.open("/sso/" + webrig.OIDC + "?next=%2Fsearch&zone=Europe%2FMadrid")
	if status != 200 || !strings.Contains(page, `http-equiv="refresh" content="0;url=/search"`) || !b.in() {
		t.Fatalf("%d %s", status, page)
	}
	m := o.named("maria")
	if !slices.Equal(m.Roles, []string{accounts.RoleOperator}) || o.Sessions.List(access.Ref{Kind: access.KindUser, ID: m.ID})[0].Zone != "Europe/Madrid" {
		t.Errorf("%+v", m)
	}
	if got := o.said("session.begin"); len(got) != 1 || !strings.Contains(object(got[0]), `"groups":["ops","sales"],"method":"oidc","provider":"corp","roles":["operator"]`) {
		t.Errorf("%+v", got)
	}
	if got := o.said("user.create"); len(got) != 1 || got[0].Who.Name != "maria" || got[0].From == "" {
		t.Errorf("%+v", got)
	}

	// Another browser cannot finish what this one began.
	stop := o.browser()
	stop.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if strings.HasSuffix(r.URL.Path, "/callback") {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := stop.Get(o.URL + "/sso/" + webrig.OIDC)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	other := o.browser()
	if status, page := other.read(other.Get(resp.Header.Get("Location"))); status != http.StatusConflict || !strings.Contains(page, "AZ-1718") || other.in() {
		t.Errorf("another browser: %d", status)
	}

	// The next check of the groups takes a role, and then the access.
	id := o.token(m.ID)
	o.Map(webrig.OIDC, "night", accounts.Limits{}, accounts.RoleViewer)
	o.OIDC.Person("maria", []string{"night"})
	o.Clock.Forward(time.Hour)
	o.Until("the other role", func() bool {
		u, _ := o.Accounts.User(m.ID)
		return slices.Equal(u.Roles, []string{accounts.RoleViewer})
	})
	if !b.in() || !o.works(id) {
		t.Error("the session or the token ended with a change of roles")
	}
	o.OIDC.Person("maria", []string{"sales"})
	o.Clock.Forward(time.Hour)
	b.ends("no group", "account")
	if o.works(id) {
		t.Error("the token of who has no access works")
	}
	if got := o.said("user.change"); len(got) != 2 || got[0].Who.Kind != "process" || !strings.Contains(strings.Join(got[0].Changes, "\n"), "access: confirmed -> withdrawn") {
		t.Errorf("%+v", got)
	}
}

// Requirements: 008/FR-017, 008/FR-018
func TestProviderThatStops(t *testing.T) {
	o := newOrg(t, func(c *config.Config) { c.SSO.SessionMax = config.Duration(2 * time.Hour) })
	o.Map(webrig.OIDC, "ops", accounts.Limits{}, accounts.RoleViewer)
	local := o.Person("local", accounts.Limits{}, accounts.RoleViewer)
	o.OIDC.Person("maria", []string{"ops"})
	b := o.browser()
	b.open("/sso/" + webrig.OIDC)
	m := o.named("maria")
	id := o.token(m.ID)

	// With an answer each hour a session goes on past the limit.
	for range 3 {
		o.Clock.Forward(time.Hour)
		at := o.Clock.Now()
		o.Until("a check", func() bool { u, _ := o.Accounts.User(m.ID); return !u.GroupsCheckedAt.Before(at.Add(-time.Minute)) })
	}
	if !b.in() {
		t.Fatal("the session ended while the provider confirms it")
	}
	// The provider ends the sign-in: only the session, not the tokens.
	o.OIDC.Set(oidc.Faults{Refused: true})
	o.Clock.Forward(time.Hour)
	b.ends("signed out there", "provider")
	if !o.works(id) {
		t.Error("the token ended with the sign-in")
	}

	// It does not answer: what there is goes on until the limit.
	o.OIDC.Set(oidc.Faults{})
	b.open("/sso/" + webrig.OIDC)
	o.OIDC.Stop()
	o.Clock.Forward(time.Hour)
	o.Until("its state", func() bool { return o.SignOn.Providers()[0].State == "silent" })
	if !b.in() {
		t.Error("the session ended because the provider does not answer")
	}
	if p := o.SignOn.Providers()[0]; p.Error == nil || strings.Contains(*p.Error, oidc.Secret) {
		t.Errorf("%+v", p)
	}
	if n := o.Metrics.Counter("collector_events_total", "provider_state").Value(); n != 1 {
		t.Errorf("%v events", n)
	}
	c := o.browser()
	if c.post("/sign-in", url.Values{"name": {local.Name}, "password": {webrig.Password}}); !c.in() {
		t.Error("a local account cannot sign in")
	}
	o.Clock.Forward(time.Hour)
	b.ends("2 hours without an answer", "provider")
	if !o.works(id) {
		t.Error("the token stopped before its 30 days")
	}
	o.Clock.Forward(30 * 24 * time.Hour)
	if o.works(id) {
		t.Error("the token works 30 days after")
	}
}

// Requirements: 008/FR-003, 008/FR-012, 008/FR-017, 008/FR-018, 008/FR-028
func TestSignInWithLDAP(t *testing.T) {
	o := newOrg(t)
	o.Map(webrig.LDAP, ldap.Group("noc"), accounts.Limits{Trunks: []string{"carrier-1"}}, accounts.RoleViewer)
	local := o.Person("maria", accounts.Limits{}, accounts.RoleViewer)
	o.LDAP.Person("maria", "noc")
	o.LDAP.Person("pedro")
	enter := func(name, password string) (*browser, int, string) {
		b := o.browser()
		status, page := b.post("/sign-in", url.Values{"with": {webrig.LDAP}, "name": {name}, "password": {password}})
		return b, status, page
	}
	b, _, page := enter("maria", ldap.Password)
	if !b.in() {
		t.Fatal(page)
	}
	m := o.named("maria")
	if m.ID == local.ID || !slices.Equal(m.Limits.Trunks, []string{"carrier-1"}) {
		t.Errorf("%+v", m)
	}
	for _, c := range [][3]string{{"maria", webrig.Password, "AZ-1701"}, {"nobody", ldap.Password, "AZ-1701"}, {"*", ldap.Password, "AZ-1701"}, {"pedro", ldap.Password, "AZ-1713"}} {
		if b, status, page := enter(c[0], c[1]); b.in() || status != map[string]int{"AZ-1701": 401, "AZ-1713": 403}[c[2]] || !strings.Contains(page, c[2]) || strings.Contains(page, c[1]) {
			t.Errorf("%q: %d", c, status)
		}
	}

	// Who left the directory loses the session and the tokens; somebody
	// without a session, the tokens.
	id := o.token(m.ID)
	d, _, _ := enter("maria", ldap.Password)
	d.post("/sign-out", nil)
	o.LDAP.Remove("uid=maria," + ldap.Base)
	o.Clock.Forward(time.Hour)
	b.ends("left the directory", "account")
	if o.works(id) {
		t.Error("the token works")
	}
	o.LDAP.Person("maria", "noc")
	b, _, _ = enter("maria", ldap.Password)
	if !b.in() || !o.works(id) {
		t.Error("back in the directory, the token does not work")
	}
	b.post("/sign-out", nil)
	o.LDAP.Remove("uid=maria," + ldap.Base)
	o.Clock.Forward(time.Hour)
	o.Until("the token of who has no session", func() bool { return !o.works(id) })

	// Nothing that identifies a person or proves something leaves.
	o.LDAP.Stop()
	if _, status, page := enter("maria", ldap.Password); status != http.StatusBadGateway || !strings.Contains(page, "AZ-1714") || !strings.Contains(page, "Example directory does not answer now") {
		t.Errorf("%d %s", status, page)
	}
	o.OIDC.Person("nadia", []string{"secret-group"})
	o.browser().open("/sso/" + webrig.OIDC)
	var text strings.Builder
	if err := o.Metrics.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	for where, s := range map[string]string{"the log": o.Logs(), "the metrics": text.String()} {
		for _, secret := range []string{ldap.Password, ldap.ReaderSecret, oidc.Secret, "nadia", "pedro", "secret-group", "noc", "uuid-of", "code-", "refresh-"} {
			if strings.Contains(s, secret) {
				t.Errorf("%s has %q", where, secret)
			}
		}
	}
	for _, want := range []string{`collector_sso_up{provider="directory"} 0`, `collector_sso_up{provider="corp"} 1`, `collector_sso_requests_total{provider="directory",result="refused"}`, `collector_sign_ins_total{method="ldap",result="ok"}`} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("no metric %s", want)
		}
	}
}

// What identifies a person or proves something is only in the records and in
// the accounts: not in the log, the metrics, the state, the events nor the
// diagnostic bundle.
//
// Requirements: 008/FR-018, 008/FR-027, 008/FR-028
func TestNothingPrivateLeaves(t *testing.T) {
	o := newOrg(t)
	o.Map(webrig.OIDC, "group-alpha", accounts.Limits{}, accounts.RoleViewer)
	o.Map(webrig.LDAP, ldap.Group("group-beta"), accounts.Limits{}, accounts.RoleViewer)
	admin := o.Person("wilhelmina", accounts.Limits{}, accounts.RoleAdmin)
	second := o.Person("reginald", accounts.Limits{}, accounts.RoleAdmin) // whose password is reset
	enter := func(form url.Values) *browser {
		b := o.browser()
		b.post("/sign-in", form)
		return b
	}
	code := ""
	b := enter(url.Values{"name": {admin.Name}, "password": {webrig.Password}})
	b.post("/sign-in/code", url.Values{"code": {"000000"}})
	code = o.Next(admin.Key)
	b.post("/sign-in/code", url.Values{"code": {code}})
	if !b.in() {
		t.Fatal("not signed in")
	}
	enter(url.Values{"name": {"nobody-of-here"}, "password": {"a password of nobody"}})
	enter(url.Values{"token": {"aztarn_not-a-token-of-here"}})
	o.OIDC.Person("ermintrude", []string{"group-alpha", "group-gamma"})
	o.browser().open("/sso/" + webrig.OIDC)
	o.LDAP.Person("bartholomew", "group-beta")
	enter(url.Values{"with": {webrig.LDAP}, "name": {"bartholomew"}, "password": {ldap.Password}})
	o.OIDC.Set(oidc.Faults{Claims: func(m map[string]any) { m["iss"] = "https://id.example.net" }})
	o.browser().open("/sso/" + webrig.OIDC)
	id, secret := o.Token("a token of here", nil)
	o.LDAP.Stop()
	enter(url.Values{"with": {webrig.LDAP}, "name": {"bartholomew"}, "password": {ldap.Password}})
	u, err := o.Accounts.User(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	one, _, err := o.Accounts.ResetPassword(t.Context(), accounts.By{Actor: state.Actor{User: "root"}}, second.ID, func(accounts.Changed) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	var text strings.Builder
	if err := o.Metrics.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{"the log": o.Logs(), "the metrics": text.String()}
	for name, v := range map[string]any{"the state": o.StatusView(), "the diagnostic bundle": o.DiagView(), "the events": o.Events.Recent(200)} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(b)
	}
	stored, err := os.ReadFile(filepath.Join(o.Runtime.Config().State.Dir, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	hashes := regexp.MustCompile(`"[^"]*(?:argon2|[0-9a-f]{64})[^"]*"`).FindAllString(string(stored), -1)
	if len(hashes) == 0 {
		t.Fatalf("no hash is in the accounts: %.300s", stored)
	}
	private := []string{
		u.Name, second.Name, second.Key, "nobody-of-here", "ermintrude", "bartholomew", "group-alpha", "group-beta", "group-gamma", "a token of here",
		webrig.Password, "a password of nobody", "not-a-token-of-here", ldap.Password, ldap.ReaderSecret, oidc.Secret, admin.Key, secret, one,
	}
	for _, h := range hashes {
		private = append(private, strings.Trim(h, `"`))
	}
	for where, s := range out {
		for _, p := range private {
			if strings.Contains(s, p) {
				t.Errorf("%s has %q", where, p)
			}
		}
	}
	if !strings.Contains(out["the diagnostic bundle"], webrig.OIDC) || id == "" {
		t.Error("the bundle does not say which providers there are")
	}
}

// Requirements: 008/FR-018
func TestTrialSignIn(t *testing.T) {
	o := newOrg(t)
	o.Map(webrig.OIDC, "ops", accounts.Limits{Trunks: []string{"carrier-1"}}, accounts.RoleViewer)
	boss, viewer := o.Person("boss", accounts.Limits{}, accounts.RoleAdmin), o.Person("viewer", accounts.Limits{}, accounts.RoleViewer)
	in := func(p webrig.Person) *browser {
		b := o.browser()
		b.post("/sign-in", url.Values{"name": {p.Name}, "password": {webrig.Password}})
		if p.Key != "" {
			b.post("/sign-in/code", url.Values{"code": {o.Next(p.Key)}})
		}
		if !b.in() {
			t.Fatal(p.Name + " is not signed in")
		}
		return b
	}
	b := in(boss)
	o.OIDC.Person("maria", []string{"ops", "sales"})
	trial := func() string {
		status, page := b.open("/sso/" + webrig.OIDC + "?trial=1")
		found := regexp.MustCompile(`content="0;url=(/sso\?trial=[^"]+)"`).FindStringSubmatch(page)
		if status != 200 || found == nil {
			t.Fatalf("%d %s", status, page)
		}
		return found[1]
	}
	at := trial()
	if _, page := in(viewer).open(at); strings.Contains(page, "maria") {
		t.Error("somebody else sees the result")
	}
	status, page := b.open(at)
	for _, want := range []string{"maria", "carrier-1", "sales", "group=sales", "neither an account nor a session"} {
		if status != 200 || !strings.Contains(page, want) {
			t.Errorf("%d, no %q in\n%s", status, want, page)
		}
	}
	if len(o.Accounts.Users()) != 2 || !b.in() {
		t.Error("the trial made an account, or ended the session")
	}
	if got := o.said("sso.test"); len(got) != 1 || got[0].Who.Name != "boss" || !strings.Contains(object(got[0]), `"groups":["ops","sales"]`) {
		t.Errorf("%+v", got)
	}
	if _, page := b.open(at); strings.Contains(page, "maria") {
		t.Error("the result is shown twice")
	}
	if status, _ := in(viewer).open("/sso/" + webrig.OIDC + "?trial=1"); status != http.StatusForbidden {
		t.Errorf("a trial of who cannot: %d", status)
	}
	if status, _ := o.browser().open("/sso/" + webrig.OIDC + "?trial=1"); status == 200 {
		t.Log("nobody is led to the sign-in page")
	}
}
