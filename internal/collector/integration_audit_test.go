// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/receivers"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// acts does what leaves a record, by the API, the pages and the commands.
type acts struct {
	*webrig.Rig
	t          *testing.T
	dora, emma webrig.Person
	key        string // token of the API
	cookie     string
	reader     *audit.Reader
	seen       map[string]bool
	unwritable bool // nothing may take place
}

func newActs(t *testing.T) *acts {
	providers := webrig.NewSSO(t)
	providers.LDAP.Person("carla", "noc")
	secret := strings.Repeat("s", 32)
	hook := receivers.NewWebhook(secret, false)
	t.Cleanup(hook.Close)
	file := filepath.Join(t.TempDir(), "webhook.secret")
	if err := os.WriteFile(file, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	r := webrig.Start(t, "../../testdata/golden", func(c *config.Config) {
		providers.Config(c)
		c.Alerts.Destinations = []config.AlertDestination{{Name: "chat", Kind: "webhook", URL: hook.URL, SecretFile: file, AllowUnencrypted: true}}
	})
	a := &acts{Rig: r, t: t, seen: map[string]bool{}, reader: audit.NewReader(r.Config().State.Dir, r.Clock)}
	_, a.key = r.Token("admin", nil)
	for _, n := range []string{"edge-1", "edge-2", "edge-3"} {
		a.enroll(n)
	}
	a.dora = r.Person("dora", accounts.Limits{}, accounts.RoleAdmin)
	a.emma = r.Person("emma", accounts.Limits{}, accounts.RoleViewer)
	r.Enrol(&a.emma)
	if err := r.Accounts.SetTokenSignIn(accounts.Always, func(_, _ accounts.TokenSignIn) error { return nil }); err != nil {
		t.Fatal(err)
	}
	a.signIn()
	return a
}

func (a *acts) signIn() {
	a.t.Helper()
	resp := a.send(http.MethodPost, "/sign-in", url.Values{"token": {a.key}}, nil, nil)
	if len(resp.Cookies()) != 1 {
		a.t.Fatalf("not signed in: %d", resp.StatusCode)
	}
	a.cookie = resp.Cookies()[0].Name + "=" + resp.Cookies()[0].Value
}

// lock makes somebody wait after passwords that are not theirs.
func (a *acts) lock(name string) {
	a.t.Helper()
	for range 20 {
		if u, err := a.Accounts.Named(name); err != nil || u.LockedUntil != nil {
			return
		}
		a.send(http.MethodPost, "/sign-in", url.Values{"name": {name}, "password": {"not the one of " + name}}, nil, nil)
	}
	a.t.Fatal(name + " does not have to wait")
}

func (a *acts) send(method, path string, form url.Values, body any, into any) *http.Response {
	a.t.Helper()
	a.Clock.Forward(2 * time.Second) // below the rate, and so that each record has its time
	var sent io.Reader
	kind := ""
	if form != nil {
		sent, kind = strings.NewReader(form.Encode()), "application/x-www-form-urlencoded"
	} else if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		sent, kind = bytes.NewReader(b), "application/json"
	}
	req, err := http.NewRequestWithContext(a.t.Context(), method, a.URL+path, sent)
	if err != nil {
		a.t.Fatal(err)
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if strings.HasPrefix(path, "/api/") {
		req.Header.Set("Authorization", "Bearer "+a.key)
		req.Header.Set("If-Match", `"`+a.version()+`"`)
	} else if a.cookie != "" {
		req.Header.Set("Cookie", a.cookie)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	if into != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(b, into); err != nil {
			a.t.Fatalf("%s %s: %v\n%s", method, path, err, b)
		}
	}
	return resp
}

func (a *acts) version() string {
	return strconv.FormatInt(a.Definitions.Current().Document().Version, 10)
}

// records are all of both, the oldest first.
func (a *acts) records() (out []audit.Entry) {
	a.t.Helper()
	f := &audit.Filter{From: time.Unix(0, 0), To: a.Clock.Now().Add(24 * time.Hour)}
	for cursor := ""; ; {
		p, err := a.reader.Read(a.t.Context(), "test", f, cursor, 1000)
		if err != nil {
			a.t.Fatal(err)
		}
		out = append(out, p.Entries...)
		if cursor = p.Next; cursor == "" {
			slices.Reverse(out)
			return out
		}
	}
}

// kept is what the state directory says, without what is not a decision of
// somebody.
func (a *acts) kept() string {
	a.t.Helper()
	files, err := filepath.Glob(filepath.Join(a.Config().State.Dir, "*.json"))
	if err != nil {
		a.t.Fatal(err)
	}
	out := ""
	for _, f := range files {
		if name := filepath.Base(f); !strings.Contains(name, "session") && !strings.Contains(name, "use") {
			b, err := os.ReadFile(f)
			if err != nil {
				a.t.Fatal(err)
			}
			out += name + "\n" + string(b)
		}
	}
	return out
}

// one does something and wants exactly one record of it, or nothing of it
// while records cannot be written.
func (a *acts) one(how, action, who string, do func() (done bool)) {
	a.t.Helper()
	if a.unwritable {
		before := a.kept()
		if do() {
			a.t.Errorf("%s by %s was accepted without its record", action, how)
		}
		if a.kept() != before {
			a.t.Errorf("%s by %s took place without its record", action, how)
		}
		return
	}
	before := map[string]bool{}
	name := func(e audit.Entry) string { return e.At.String() + e.Record + e.Action }
	for _, e := range a.records() {
		before[name(e)] = true
	}
	if !do() {
		a.t.Errorf("%s by %s was refused", action, how)
	}
	// The sessions that it ended have records of their own, and refused
	// sign-ins are summarized a minute later.
	got := slices.DeleteFunc(a.records(), func(e audit.Entry) bool {
		return before[name(e)] || e.Action == string(accesslog.SessionEnd) || e.Action == string(accesslog.AccessDenied)
	})
	if len(got) != 1 || got[0].Action != action || got[0].Result != "ok" || got[0].Who == nil || got[0].Who.Kind != who || got[0].Who.Name == "" {
		a.t.Errorf("%s by %s left %+v", action, how, got)
		return
	}
	if who != "process" && (got[0].From == "" || got[0].At.IsZero()) {
		a.t.Errorf("%s by %s does not say from where: %+v", action, how, got[0])
	}
	a.seen[action] = true
}

func (a *acts) api(action, method, path string, body, into any) {
	a.t.Helper()
	a.one("API", action, "token", func() bool { return a.send(method, "/api/v1"+path, nil, body, into).StatusCode < 300 })
}

func (a *acts) page(action, path string, form url.Values) {
	a.t.Helper()
	a.one("page", action, "token", func() bool { return a.send(http.MethodPost, path, form, nil, nil).StatusCode < 400 })
}

func (a *acts) command(action string, request map[string]any) (reply map[string]any) {
	a.t.Helper()
	a.one("command", action, "process", func() bool {
		a.Clock.Forward(2 * time.Second)
		line, err := json.Marshal(request)
		if err != nil {
			a.t.Fatal(err)
		}
		out := a.Admin.Handle(admin.Peer{Root: true, User: "root"}, line)
		b, err := json.Marshal(out)
		if err != nil {
			a.t.Fatal(err)
		}
		_ = json.Unmarshal(b, &reply) // checked by its error
		return reply["error"] == nil
	})
	return reply
}

func (a *acts) enroll(id string) {
	a.t.Helper()
	if err := a.NodeStore.Enroll(id, state.Cert{Serial: "0" + id[len(id)-1:], NotAfter: a.Clock.Now().Add(time.Hour)}, a.Clock.Now()); err != nil {
		a.t.Fatal(err)
	}
}

// administrative does every action of the administrative record that needs
// no database or other machine.
func (a *acts) administrative(node string) {
	who := a.dora
	type user struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	version := func(id string) int {
		u, err := a.Accounts.User(id)
		if err != nil {
			a.t.Fatal(err)
		}
		return u.Version
	}
	roles := []string{accounts.RoleViewer}

	// By the API.
	created := struct{ User user }{User: user{ID: who.ID}}
	a.api(admin.ActionUserCreate, "POST", "/users", map[string]any{"name": "bea", "roles": roles}, &created)
	id := created.User.ID
	change := func(name, state string) map[string]any {
		return map[string]any{"name": name, "roles": roles, "state": state, "version": version(id)}
	}
	a.api(admin.ActionUserChange, "PUT", "/users/"+id, change("beatrice", "active"), nil)
	a.api(admin.ActionUserDisable, "PUT", "/users/"+id, change("beatrice", "disabled"), nil)
	if !a.unwritable {
		a.api(admin.ActionUserEnable, "PUT", "/users/"+id, change("beatrice", "active"), nil)
	}
	a.api(admin.ActionUserPassword, "POST", "/users/"+id+"/reset-password", nil, nil)
	a.lock(map[bool]string{false: "beatrice", true: who.Name}[a.unwritable])
	a.api(admin.ActionUserUnlock, "POST", "/users/"+id+"/unlock", nil, nil)
	a.api(admin.ActionUserSessionsEnd, "POST", "/users/"+id+"/end-sessions", nil, nil)
	a.api(admin.ActionUserSecondFactor, "POST", "/users/"+a.emma.ID+"/remove-second-factor", nil, nil)
	role := struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}{ID: "custom"}
	a.api(admin.ActionRoleCreate, "POST", "/roles", map[string]any{"name": "Night shift", "permissions": []string{"calls.view"}}, &role)
	if !a.unwritable {
		a.api(admin.ActionRoleChange, "PUT", "/roles/"+role.ID, map[string]any{"name": "Day shift", "permissions": []string{"calls.view"}, "version": role.Version}, nil)
		a.api(admin.ActionRoleDelete, "DELETE", "/roles/"+role.ID, nil, nil)
	}
	made := struct {
		APIToken struct {
			ID string `json:"id"`
		} `json:"api_token"`
	}{}
	made.APIToken.ID = a.APITokens.List(true)[0].ID
	a.api(admin.ActionAPITokenCreate, "POST", "/tokens", map[string]any{"name": "wall", "permissions": []string{"calls.view"}}, &made)
	token := made.APIToken.ID
	a.api(admin.ActionAPITokenOwner, "PUT", "/tokens/"+token+"/owner", map[string]any{"user": id}, nil)
	a.api(admin.ActionAPITokenRenew, "POST", "/tokens/"+token+"/renew", map[string]any{}, nil)
	a.api(admin.ActionAPITokenRevoke, "DELETE", "/tokens/"+token, nil, nil)
	a.api(admin.ActionTokenCreate, "POST", "/enrollment-tokens", map[string]any{"node": "edge-z", "address": "collector.example.com:9060"}, nil)
	a.api(admin.ActionAgentRevoke, "POST", "/nodes/"+node+"1/revoke", nil, nil)
	d := a.Definitions.Current().Document().Clone()
	d.Trunks = append(d.Trunks, definitions.Trunk{Name: "carrier-" + node, Matches: []definitions.Match{{Network: "203.0.113.0/24"}}})
	if a.unwritable {
		d.Trunks[len(d.Trunks)-1].Matches[0].Network = "192.0.2.0/28"
	}
	a.api(admin.ActionDefinitionsChange, "PUT", "/definitions", d, nil)
	n, _ := strconv.Atoi(a.version())
	a.api(admin.ActionDefinitionsConfirm, "POST", "/definitions/confirm", map[string]any{"version": n, "rule": "media.jitter"}, nil)
	quiet := struct {
		ID string `json:"id"`
	}{}
	a.api(admin.ActionSuppressionCreate, "POST", "/suppressions", map[string]any{"rule": "media.loss", "node": "edge-b", "until": a.Clock.Now().Add(time.Hour).UTC()}, &quiet)
	if !a.unwritable {
		a.api(admin.ActionSuppressionEnd, "POST", "/suppressions/"+quiet.ID+"/end", nil, nil)
	}
	trunk := map[bool]string{false: "carrier-" + node, true: "carrier-a"}[a.unwritable]
	silence := struct {
		ID string `json:"id"`
	}{}
	a.api(admin.ActionSilenceCreate, "POST", "/alerts/silences", map[string]any{"trunks": []string{trunk}, "ends_at": a.Clock.Now().Add(time.Hour).UTC(), "reason": "a new link"}, &silence)
	if !a.unwritable {
		a.api(admin.ActionSilenceEnd, "POST", "/alerts/silences/"+silence.ID+"/end", nil, nil)
	}
	a.api(admin.ActionDestinationTest, "POST", "/alerts/destinations/chat/test", nil, nil)
	since := a.Clock.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	a.one("API", admin.ActionAuditExport, "token", func() bool {
		return a.send("GET", "/api/v1/audit/export?format=json&from="+since, nil, nil, nil).StatusCode < 300
	})

	mapping := struct {
		ID string `json:"id"`
	}{ID: "0011223344556677"}
	a.api(admin.ActionMappingCreate, "POST", "/sso/mappings", map[string]any{"provider": webrig.LDAP, "group": "ops", "roles": roles}, &mapping)
	if !a.unwritable {
		a.api(admin.ActionMappingChange, "PUT", "/sso/mappings/"+mapping.ID, map[string]any{"roles": []string{accounts.RoleOperator}, "version": 1}, nil)
		a.api(admin.ActionMappingDelete, "DELETE", "/sso/mappings/"+mapping.ID, nil, nil)
	}

	// By the pages.
	a.page(admin.ActionMappingCreate, "/sso-mappings", url.Values{"provider": {webrig.OIDC}, "group": {"ops"}, "role": roles})
	if !a.unwritable {
		mapping.ID = a.Accounts.Mappings()[0].ID
		a.page(admin.ActionMappingChange, "/sso-mappings/"+mapping.ID, url.Values{"role": {accounts.RoleOperator}, "version": {"1"}})
		a.page(admin.ActionMappingDelete, "/sso-mappings/"+mapping.ID+"/delete", url.Values{})
		a.page(admin.ActionMappingCreate, "/sso-mappings", url.Values{"provider": {webrig.OIDC}, "group": {"ops"}, "role": roles}) // for what cannot be recorded
	} else {
		mapping.ID = a.Accounts.Mappings()[0].ID
		a.page(admin.ActionMappingChange, "/sso-mappings/"+mapping.ID, url.Values{"role": {accounts.RoleOperator}, "version": {"1"}})
		a.page(admin.ActionMappingDelete, "/sso-mappings/"+mapping.ID+"/delete", url.Values{})
	}
	a.page(admin.ActionAPITokenCreate, "/tokens", url.Values{"name": {"wall"}, "permission": {"calls.view"}, "ttl": {"30d"}})
	if !a.unwritable {
		for _, x := range a.APITokens.List(false) {
			if x.Name == "wall" {
				token = x.ID
			}
		}
	}
	a.page(admin.ActionAPITokenOwner, "/tokens/"+token+"/owner", url.Values{"user": {id}})
	a.page(admin.ActionAPITokenRenew, "/tokens/"+token+"/action", url.Values{"do": {"renew"}, "ttl": {"30d"}})
	a.page(admin.ActionAPITokenRevoke, "/tokens/"+token+"/action", url.Values{"do": {"revoke"}})
	a.page(admin.ActionUserCreate, "/users", url.Values{"name": {"carl"}, "role": roles})
	a.page(admin.ActionUserChange, "/users/"+id, url.Values{"name": {"bea"}, "role": roles, "version": {strconv.Itoa(version(id))}})
	do := func(action, what string) { a.page(action, "/users/"+id+"/action", url.Values{"do": {what}}) }
	do(admin.ActionUserPassword, "reset-password")
	a.lock(map[bool]string{false: "bea", true: who.Name}[a.unwritable])
	do(admin.ActionUserUnlock, "unlock")
	do(admin.ActionUserSessionsEnd, "end-sessions")
	do(admin.ActionUserDisable, "disable")
	if !a.unwritable {
		do(admin.ActionUserEnable, "enable")
		do(admin.ActionUserDisable, "disable")
		a.page(admin.ActionUserDelete, "/users/"+id+"/delete", url.Values{})
	}
	a.page(admin.ActionRoleCreate, "/roles", url.Values{"name": {"Weekend"}, "permission": {"calls.view"}})
	a.page(admin.ActionTokenCreate, "/nodes/enroll", url.Values{"node": {"edge-y"}, "address": {"collector.example.com:9060"}, "ttl": {"1h"}})
	a.page(admin.ActionAgentRevoke, "/nodes/"+node+"2/revoke", url.Values{})
	a.page(admin.ActionDefinitionsChange, "/tenants", url.Values{"version": {a.version()}, "name": {"north" + node}, "node": {"edge-" + node}})
	a.page(admin.ActionDefinitionsConfirm, "/rules/confirm", url.Values{"version": {a.version()}, "rule": {"media.loss"}})
	a.page(admin.ActionSuppressionCreate, "/suppressions", url.Values{"rule": {"media.jitter"}, "scope": {"node:edge-b"}, "for": {"1d"}, "reason": {"a new link"}})
	a.page(admin.ActionSilenceCreate, "/alerts/silences", url.Values{"trunk": {trunk}, "for": {"1h"}, "reason": {"a new link"}})
	a.page(admin.ActionDestinationTest, "/alerts/destinations/chat/test", url.Values{})
	a.one("page", admin.ActionAuditExport, "token", func() bool { return a.send("GET", "/audit/export?from="+since, nil, nil, nil).StatusCode < 300 })

	a.page(admin.ActionSignInTokens, "/users/sign-in-tokens", url.Values{"state": {"monitoring"}})
	a.api(admin.ActionSignInTokens, "PUT", "/sign-in/tokens", map[string]any{"state": "until_first_admin"}, nil)

	// By the commands.
	k := a.command(admin.ActionAPITokenCreate, map[string]any{"cmd": admin.CmdAPITokenCreate, "name": "dashboard", "permissions": []string{"calls.view"}})
	tokenID, _ := k["id"].(string)
	if a.unwritable {
		tokenID = a.APITokens.List(true)[0].ID
	}
	a.command(admin.ActionAPITokenPermissions, map[string]any{"cmd": admin.CmdAPITokenPermissions, "id": tokenID, "permissions": []string{"calls.view", "calls.view_raw"}})
	renewed := a.command(admin.ActionAPITokenRenew, map[string]any{"cmd": admin.CmdAPITokenRenew, "id": tokenID})
	if x, ok := renewed["id"].(string); ok {
		tokenID = x
	}
	a.command(admin.ActionAPITokenRevoke, map[string]any{"cmd": admin.CmdAPITokenRevoke, "id": tokenID})
	a.command(admin.ActionTokenCreate, map[string]any{"cmd": admin.CmdTokenCreate, "node": "edge-x"})
	a.command(admin.ActionAgentRevoke, map[string]any{"cmd": admin.CmdAgentRevoke, "node": node + "3"})
	a.command(admin.ActionUserCreate, map[string]any{"cmd": admin.CmdUserCreateAdmin, "name": "root-" + node})
	a.lock(who.Name)
	a.command(admin.ActionUserUnlock, map[string]any{"cmd": admin.CmdUserUnlock, "name": who.Name})
	a.command(admin.ActionUserPassword, map[string]any{"cmd": admin.CmdUserRecover, "name": who.Name})
	a.command(admin.ActionUserDisable, map[string]any{"cmd": admin.CmdUserDisable, "name": who.Name})
	if !a.unwritable {
		a.command(admin.ActionUserEnable, map[string]any{"cmd": admin.CmdUserEnable, "name": who.Name})
	}
	a.command(admin.ActionSignInTokens, map[string]any{"cmd": admin.CmdSignInTokens, "to": map[bool]string{false: "always", true: "monitoring"}[a.unwritable]})
	a.command(admin.ActionDefinitionsReset, map[string]any{"cmd": admin.CmdDefinitionsReset, "version": a.Definitions.Current().Document().Version})
}

// accesses does those of the access record.
func (a *acts) accesses(call string) {
	last := "last=24h"
	a.api(string(accesslog.Search), "GET", "/calls?"+last, nil, nil)
	a.api(string(accesslog.CallReadRaw), "GET", "/calls/"+call, nil, nil)
	a.api(string(accesslog.CallOpen), "GET", "/calls/"+call+"?raw=false", nil, nil)
	a.api(string(accesslog.LiveSearch), "GET", "/live/calls", nil, nil)
	a.api(string(accesslog.TransactionsSearch), "GET", "/transactions?"+last, nil, nil)
	a.api(string(accesslog.AuditSearch), "GET", "/audit?"+last, nil, nil)
	a.api(string(accesslog.AlertView), "GET", "/alerts/history?"+last, nil, nil)
	job := struct {
		ID string `json:"id"`
	}{}
	a.api(string(accesslog.DeepSearchCreate), "POST", "/deep-searches", map[string]any{"text": "INVITE", "last": "24h"}, &job)
	a.api(string(accesslog.DeepSearchMatches), "GET", "/deep-searches/"+job.ID+"/matches", nil, nil)
	a.api(string(accesslog.CorrelationPairs), "POST", "/correlation/pairs", map[string]any{"pairs": []any{map[string]any{"a": "x1@example.com", "b": "x2@example.com"}}}, nil)

	a.api(string(accesslog.SSOTest), "POST", "/sso/providers/"+webrig.LDAP+"/test", map[string]any{"name": "carla"}, nil)
	a.page(string(accesslog.SSOTest), "/sso-providers/"+webrig.LDAP+"/test", url.Values{"name": {"nobody"}})

	since := url.QueryEscape(a.Clock.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano))
	to := url.QueryEscape(a.Clock.Now().UTC().Format(time.RFC3339Nano))
	see := func(action accesslog.Action, path string) {
		a.t.Helper()
		a.one("page", string(action), "token", func() bool { return a.send("GET", path, nil, nil, nil).StatusCode == 200 })
	}
	see(accesslog.Search, "/search?from="+since+"&to="+to)
	see(accesslog.AuditSearch, "/audit?from="+since+"&to="+to)
	see(accesslog.AlertView, "/alerts/history?from="+since+"&to="+to)
	see(accesslog.CallReadRaw, "/calls/"+call+"/messages/1")
	see(accesslog.CallReadRaw, "/calls/"+call+"/raw?visit=00112233445566778899aabbccddeeff")
}

// elsewhere are the actions that other tests look at, by the file of the
// test and what it looks for.
var elsewhere = map[string][2]string{
	admin.ActionConfigReload:             {"agents_test.go", `"config_reload"`},
	admin.ActionStorageRehydrate:         {"../cli/storage_rehydrate_test.go", "storage_rehydrate"},
	admin.ActionStorageRestore:           {"../storage/backup/restore_test.go", "ActionStorageRestore"},
	admin.ActionLinkReview:               {"../api/review_test.go", "ActionLinkReview"},
	admin.ActionStatisticsRecompute:      {"../cli/collector_statistics_test.go", "statistics.recompute"},
	admin.ActionAuditExpired:             {"admin/audit_test.go", "ActionAuditExpired"},
	string(accesslog.RecordsExpired):     {"../accesslog/accesslog_test.go", "records.expired"},
	string(accesslog.DeepSearchCancel):   {"../ui/deep_test.go", "deep_search.cancel"},
	string(accesslog.LiveSubscribe):      {"../api/live_test.go", "live.subscribe"},
	string(accesslog.LiveEnd):            {"../api/live_test.go", "live.end"},
	string(accesslog.AccessDenied):       {"../ui/access_test.go", "AccessDenied"},
	string(accesslog.SessionBegin):       {"../ui/signin_test.go", "session.begin"},
	string(accesslog.SessionEnd):         {"../ui/signin_test.go", "session.end"},
	string(accesslog.FindingAcknowledge): {"../api/findings_test.go", "FindingAcknowledge"},
	string(accesslog.FindingUndo):        {"../api/findings_test.go", "FindingUndo"},
}

// Every action leaves exactly one record, whoever does it, and the actions
// of the code are those that a test looks at.
//
// Requirements: 008/FR-012, 008/FR-013
func TestEveryActionLeavesOneRecord(t *testing.T) {
	a := newActs(t)
	var call string
	for _, l := range a.Calls {
		call = l[0].String()
		break
	}
	a.administrative("edge-")
	a.signIn()
	a.accesses(call)

	for _, x := range constants(t, "admin/audit.go", func(name, _ string) bool { return strings.HasPrefix(name, "Action") }) {
		known(t, a, x)
	}
	for _, x := range constants(t, "../accesslog/accesslog.go", func(_, kind string) bool { return kind == "Action" }) {
		known(t, a, x)
	}
	if v := admin.VerifyAudit(a.Config().State.Dir); !v.Verified {
		t.Errorf("%+v", v)
	}
	if v := accesslog.Verify(a.Config().State.Dir); !v.Verified {
		t.Errorf("%+v", v)
	}
}

func known(t *testing.T, a *acts, action string) {
	t.Helper()
	if b, err := os.ReadFile("../ui/audit.go"); err != nil || !strings.Contains(string(b), `{"`+action+`", i18n.Key("ui.audit.does.`+action+`")}`) {
		t.Errorf("the page has no text for %s: %v", action, err)
	}
	if a.seen[action] {
		return
	}
	at, ok := elsewhere[action]
	if !ok {
		t.Errorf("no test looks at the record of %s", action)
		return
	}
	if b, err := os.ReadFile(at[0]); err != nil || !strings.Contains(string(b), at[1]) {
		t.Errorf("%s has no %s any more: %v", at[0], at[1], err)
	}
}

// constants are the values of those of a file that pass.
func constants(t *testing.T, path string, keep func(name, kind string) bool) (out []string) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for n := range ast.Preorder(f) {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Values) != 1 {
			continue
		}
		kind := ""
		if id, ok := spec.Type.(*ast.Ident); ok {
			kind = id.Name
		}
		if v, ok := spec.Values[0].(*ast.BasicLit); ok && v.Kind == token.STRING && keep(spec.Names[0].Name, kind) {
			s, _ := strconv.Unquote(v.Value) // it was parsed
			out = append(out, s)
		}
	}
	if len(out) < 10 {
		t.Fatalf("%s: %v", path, out)
	}
	return out
}

// Without its record, no administrative action takes place.
//
// Requirements: 008/FR-012
func TestNothingWithoutItsRecord(t *testing.T) {
	a := newActs(t)
	dir := filepath.Join(a.Config().State.Dir, admin.AuditDir)
	away := func() {
		// The time of a page or a gauge can have a file open.
		for end := time.Now().Add(10 * time.Second); ; {
			err := os.Rename(dir, dir+"-away")
			if err == nil {
				return
			}
			if time.Now().After(end) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond) //aztarn:allow-sleep waits for another goroutine or program
		}
	}
	if err := a.Audit.Write(admin.Record{At: a.Clock.Now(), Action: admin.ActionStorageRestore, Result: admin.ResultOK}); err != nil {
		t.Fatal(err)
	}
	d := a.Definitions.Current().Document().Clone()
	d.Trunks = append(d.Trunks, definitions.Trunk{Name: "carrier-a", Matches: []definitions.Match{{Network: "198.51.100.0/24"}}})
	if _, err := a.Definitions.Change(d.Version, "root", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Accounts.CreateMapping(accounts.By{Actor: state.Actor{User: "root"}}, accounts.MappingValues{Provider: webrig.OIDC, Group: "kept", Roles: []string{accounts.RoleViewer}}, nil); err != nil {
		t.Fatal(err)
	}
	before := len(a.records())
	away()
	a.unwritable = true
	a.administrative("edge-")
	if err := os.Rename(dir+"-away", dir); err != nil {
		t.Fatal(err)
	}
	if v := admin.VerifyAudit(a.Config().State.Dir); !v.Verified {
		t.Errorf("%+v", v)
	}
	for _, e := range a.records()[before:] {
		if e.Record == audit.Administrative {
			t.Errorf("%+v", e)
		}
	}
}

// What the collector writes goes also to syslog, and its age and size are
// those of the configuration.
//
// Requirements: 008/FR-013
func TestAuditOfARunningCollector(t *testing.T) {
	r := webrig.Start(t, "")
	limit, keep := r.Audit.Limits()
	if limit != 256<<20 || keep != 365*24*time.Hour {
		t.Errorf("%d bytes for %s", limit, keep)
	}
	r.Until("the records are verified", func() bool { return r.Verifier.Last() != nil })
	if c := r.Verifier.Last(); c.Administrative != audit.Unaltered || c.Access != audit.Unaltered {
		t.Errorf("%+v", c)
	}
	old := r.Clock.Now().Add(-400 * 24 * time.Hour)
	if err := r.Audit.Write(admin.Record{At: old, Action: admin.ActionStorageRestore, Result: admin.ResultOK}); err != nil {
		t.Fatal(err)
	}
	if err := r.Audit.Write(admin.Record{At: r.Clock.Now(), Action: admin.ActionStorageRestore, Result: admin.ResultOK}); err != nil {
		t.Fatal(err)
	}
	if err := r.Audit.Write(admin.Record{At: r.Clock.Now(), Action: admin.ActionStorageRestore, Result: admin.ResultOK}); err != nil {
		t.Fatal(err)
	}
	if n := r.Metrics.Counter("collector_events_total", "records_expired").Value(); n != 1 {
		t.Errorf("%d events", n)
	}
	p, err := audit.NewReader(r.Config().State.Dir, r.Clock).Read(context.Background(), "test", &audit.Filter{From: old, To: r.Clock.Now().Add(time.Hour), Action: admin.ActionAuditExpired}, "", 10)
	if err != nil || len(p.Entries) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if x := fmt.Sprint(p.Entries[0].Object["expired"]); !strings.Contains(x, "reason:age") {
		t.Errorf("%s", x)
	}
}
