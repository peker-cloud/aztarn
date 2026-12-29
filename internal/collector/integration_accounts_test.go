// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

func jsonOf(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// Requirements: 008/FR-006, 008/FR-015
func TestAccountsStandalone(t *testing.T) {
	cfg, path := standaloneConfig(t, filepath.Join(t.TempDir(), "data"))
	rt, _, _ := serve(t, cfg, path)
	accountsWork(t, rt, cfg)
}

// 50 people sign in at once while calls arrive (SC-008): everybody enters,
// and no message is dropped. The benchmark measures it at the sustained load.
//
// Requirements: 008/FR-001
func TestManySignInsWhileCallsArrive(t *testing.T) {
	const people, calls = 50, 3000
	cfg, path := standaloneConfig(t, filepath.Join(t.TempDir(), "data"))
	rt, _, _ := serve(t, cfg, path)
	by := accounts.By{Actor: state.Actor{User: "root"}}
	for i := range people {
		u, _, err := rt.Accounts.CreateUser(t.Context(), by, accounts.UserValues{Name: fmt.Sprintf("person-%d", i), Roles: []string{accounts.RoleViewer}}, nil)
		must(t, err)
		must(t, rt.Accounts.ChoosePassword(t.Context(), u.ID, goodPassword, nil))
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range calls {
			if err := refused(rt, time.Now(), fmt.Sprintf("signing-%d@example.com", i), caller, callee, "486 Busy Here"); err != nil {
				t.Error(err)
				return
			}
		}
	})
	began := time.Now()
	for i := range people {
		wg.Go(func() {
			v := &visitor{rt: rt}
			if status, to, _, err := v.do(t.Context(), "/sign-in", credentials(fmt.Sprintf("person-%d", i), goodPassword)); err != nil || status != http.StatusSeeOther || to != "/" {
				t.Errorf("person-%d: %d to %q, %v", i, status, to, err)
			}
		})
	}
	wg.Wait()
	t.Logf("%d sign-ins and %d calls in %s", people, calls, time.Since(began))
	r := &apiRig{rt: rt}
	eventually(t, "every call is stored", func() bool { return r.counter(t, "collector_active_calls") == 0 && rt.Queue.Len() == 0 })
	if n := r.counter(t, "collector_drops_total"); n != 0 {
		t.Errorf("%v dropped", n)
	}
}

// A permission, a role or an account is withdrawn from somebody with a live
// panel and a deep search open: their next request is refused, and both end
// within 5 seconds (SC-007).
//
// Requirements: 008/FR-008, 008/FR-026
func TestWhatIsWithdrawnEnds(t *testing.T) {
	const limit = 5 * time.Second
	cfg, path := standaloneConfig(t, filepath.Join(t.TempDir(), "data"))
	cfg.DeepSearch.PauseQueuePct = -1 // every deep search waits, so that it is there
	rt, _, _ := serve(t, cfg, path)
	r := &apiRig{rt: rt}
	by := accounts.By{Actor: state.Actor{User: "root"}}
	kept := func(accounts.ChangedRole) error { return nil }
	role, err := rt.Accounts.CreateRole(by, accounts.RoleValues{Name: "watcher", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch}}, kept)
	must(t, err)
	for i, x := range []struct {
		what     string
		withdraw func(id string) error
		page     int // what the next page answers
	}{
		{"a permission", func(string) error {
			_, _, err := rt.Accounts.ChangeRole(by, role.ID, role.Version, accounts.RoleValues{Name: role.Name, Permissions: []access.Permission{access.ManageNodes}}, kept)
			return err
		}, http.StatusForbidden},
		{"a role", func(id string) error {
			u, err := rt.Accounts.User(id)
			if err == nil {
				_, _, err = rt.Accounts.ChangeUser(by, id, u.Version, accounts.UserValues{Name: u.Name}, accounts.Active, nil)
			}
			return err
		}, http.StatusForbidden},
		{"an account", func(id string) error {
			_, _, err := rt.Accounts.SetState(by, id, accounts.Disabled, nil)
			return err
		}, http.StatusSeeOther},
	} {
		name, with := fmt.Sprintf("watcher-%d", i), role.ID
		if i > 0 {
			with = accounts.RoleOperator
		}
		u, _, err := rt.Accounts.CreateUser(t.Context(), by, accounts.UserValues{Name: name, Roles: []string{with}}, nil)
		must(t, err)
		must(t, rt.Accounts.ChoosePassword(t.Context(), u.ID, goodPassword, nil))
		v := &visitor{rt: rt}
		v.goes(t, "/sign-in", credentials(name, goodPassword), "/")
		status, to, text, err := v.do(t.Context(), "/deep-searches", url.Values{"q": {"code:486"}, "text": {"Busy"}, "last": {"1h"}})
		if err != nil || status != http.StatusSeeOther || !strings.HasPrefix(to, "/deep-searches/") {
			t.Fatalf("%s: %d %s %v\n%s", x.what, status, to, err, text[:min(len(text), 3000)])
		}

		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		panel := make(chan time.Time, 1)
		resp, err := r.page(ctx, v.cookie, "/live/panel?size=50")
		must(t, err)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: the panel answers %d", x.what, resp.StatusCode)
		}
		go func() {
			b := make([]byte, 4096)
			for err := error(nil); err == nil; {
				_, err = resp.Body.Read(b)
			}
			panel <- time.Now()
		}()
		open := func() int {
			n := 0
			for s, of := range rt.Deep.Counts() {
				if !s.Final() {
					n += of
				}
			}
			return n
		}
		if open() != 1 {
			t.Fatalf("%s: %d deep searches are open", x.what, open())
		}
		began := time.Now()
		must(t, x.withdraw(u.ID))
		if status, _, _, err := v.do(t.Context(), "/live", nil); err != nil || status != x.page {
			t.Errorf("%s: the next page answers %d %v, want %d", x.what, status, err, x.page)
		}
		if took := (<-panel).Sub(began); took > limit {
			t.Errorf("%s: the panel ended after %s", x.what, took)
		} else {
			t.Logf("%s: the panel ended after %s", x.what, took)
		}
		if n := open(); n != 0 || time.Since(began) > limit {
			t.Errorf("%s: %d deep searches are open after %s", x.what, n, time.Since(began))
		}
		_ = resp.Body.Close()
		cancel()
	}
}
