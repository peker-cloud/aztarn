// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage || (linux && integration)

package collector

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

const goodPassword = "a sentence that is long"

// visitor is a browser: its cookie, and nothing followed.
type visitor struct {
	rt     *Runtime
	cookie string
}

// do asks for a page, or sends a form when there is one. It returns the
// status, where it leads, and the text.
func (v *visitor) do(ctx context.Context, path string, form url.Values) (int, string, string, error) {
	base, method := "http://"+v.rt.API.Addr().String(), http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, "", "", err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", base)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if v.cookie != "" {
		req.Header.Set("Cookie", v.cookie)
	}
	c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	for _, k := range r.Cookies() {
		v.cookie = k.Name + "=" + k.Value
	}
	return r.StatusCode, r.Header.Get("Location"), string(b), err
}

// goes fails unless a form leads to a page.
func (v *visitor) goes(t *testing.T, path string, form url.Values, to string) {
	t.Helper()
	if status, where, text, err := v.do(t.Context(), path, form); err != nil || status != http.StatusSeeOther || where != to {
		t.Fatalf("%s: %d to %q, want %q: %v\n%s", path, status, where, to, err, text[:min(len(text), 2000)])
	}
}

func credentials(name, password string) url.Values {
	return url.Values{"name": {name}, "password": {password}}
}

// runLine runs a command of the collector on its socket.
func runLine(t *testing.T, cfg *config.Config, line string) string {
	t.Helper()
	var out, errOut strings.Builder
	args := append(strings.Fields(line), "--socket", cfg.Admin.Socket)
	if code := cli.Main(t.Context(), &cli.Env{Stdout: &out, Stderr: &errOut, Loc: i18n.For("en")}, args); code != 0 {
		t.Fatalf("%s: %d\n%s%s", line, code, out.String(), errOut.String())
	}
	return out.String()
}

// shown is the secret that a command shows once, on a line of its own.
func shown(t *testing.T, out string) string {
	t.Helper()
	for l := range strings.Lines(out) {
		if s, ok := strings.CutPrefix(l, "  "); ok && !strings.HasPrefix(s, " ") && len(strings.Fields(s)) == 1 {
			return strings.TrimSpace(s)
		}
	}
	t.Fatalf("no secret in:\n%s", out)
	return ""
}

func apiAsk(t *testing.T, rt *Runtime, token, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+rt.API.Addr().String()+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, string(b)
}

// accountsWork goes through what has to work without the database of calls:
// the commands, the administration of accounts, and signing in.
func accountsWork(t *testing.T, rt *Runtime, cfg *config.Config) {
	t.Helper()
	one := shown(t, runLine(t, cfg, "collector user create-admin root"))
	root := &visitor{rt: rt}
	root.goes(t, "/sign-in", credentials("root", one), "/sign-in/password")
	root.goes(t, "/sign-in/password", url.Values{"new": {goodPassword}, "again": {goodPassword}}, "/sign-in/enroll")

	token := shown(t, runLine(t, cfg, "collector api-token create --name accounts --permission calls.view --permission users.manage"))
	status, b := apiAsk(t, rt, token, http.MethodPost, "/users", `{"name":"bob","roles":["viewer"]}`)
	var made struct {
		OneTimePassword string `json:"one_time_password"`
		User            struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := jsonOf(b, &made); err != nil || status != http.StatusCreated {
		t.Fatalf("%d %s", status, b)
	}
	bob := &visitor{rt: rt}
	bob.goes(t, "/sign-in", credentials("bob", made.OneTimePassword), "/sign-in/password")
	bob.goes(t, "/sign-in/password", url.Values{"new": {goodPassword}, "again": {goodPassword}}, "/")
	opens := func(path string) bool {
		status, _, _, err := bob.do(t.Context(), path, nil)
		return err == nil && status == http.StatusOK
	}
	if !opens("/account") || !opens("/live") {
		t.Error("bob is not signed in")
	}
	if l := runLine(t, cfg, "collector user list"); !strings.Contains(l, "bob") || !strings.Contains(l, "root") {
		t.Errorf("list:\n%s", l)
	}
	runLine(t, cfg, "collector user disable bob")
	if opens("/account") {
		t.Error("a disabled account goes on")
	}
	runLine(t, cfg, "collector user enable bob")
	bob.cookie = ""
	bob.goes(t, "/sign-in", credentials("bob", goodPassword), "/")
	if status, b := apiAsk(t, rt, token, http.MethodPost, fmt.Sprintf("/users/%s/end-sessions", made.User.ID), ""); status != http.StatusOK || opens("/account") {
		t.Errorf("%d %s", status, b)
	}
	runLine(t, cfg, "collector user unlock bob")
	runLine(t, cfg, "collector user recover root")
}
