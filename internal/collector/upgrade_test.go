// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// The state directory of testdata was written by the version of 007
// (tools/goldencases/state007), with what it answered for each token.
//
// Requirements: 008/FR-010, 008/FR-016, 008/FR-024
func TestStateOfTheVersionBefore(t *testing.T) {
	cfg, path := testConfig(t, "")
	from := filepath.Join("..", "..", "testdata", "collector", "state-007")
	was := map[string][]byte{}
	if err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(from, p)
		to := filepath.Join(cfg.State.Dir, name)
		if d.IsDir() {
			return os.MkdirAll(to, 0o700)
		}
		b, err := os.ReadFile(p)
		was[name] = b
		if err == nil {
			err = os.WriteFile(to, b, 0o600)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rt, err := New(cfg, path, io.Discard, clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	stop, err := rt.openAPI(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	var answers []struct {
		Token, ID, Name, Cookie string
		Valid                   bool
		Permissions             []access.Permission
		Nodes                   []string
		Decisions               map[string]string
	}
	b, err := os.ReadFile(from + "-answers.json")
	if err == nil {
		err = json.Unmarshal(b, &answers)
	}
	if err != nil || len(answers) < 10 {
		t.Fatal(len(answers), err)
	}
	cookies := 0
	for _, a := range answers {
		who, ok := rt.APITokens.Authenticate(a.Token)
		if ok != a.Valid {
			t.Errorf("%s: valid %t, and it was %t", a.Name, ok, a.Valid)
			continue
		}
		if !ok {
			continue
		}
		if who.ID != a.ID || !slices.Equal(who.Permissions, a.Permissions) || !sameNodes(who.Scope, a.Nodes) || who.Scope.All() != (len(a.Nodes) == 0) {
			t.Errorf("%s: %+v", a.Name, who)
		}
		for name, want := range a.Decisions {
			p, whole := name, false
			if n := len(name) - len("/whole"); n > 0 && name[n:] == "/whole" {
				p, whole = name[:n], true
			}
			_, err := access.Decide(who, access.Rule{Permission: access.Permission(p), Whole: whole})
			got := "ok"
			if e, ok := errors.AsType[*errcode.Error](err); ok {
				got = e.Code.ID()
			}
			if got != want {
				t.Errorf("%s, %s: %s, and it was %s", a.Name, name, got, want)
			}
		}
		if a.Cookie != "" {
			cookies++
			if _, _, ok := rt.Sessions.Find(a.Cookie, false); !ok {
				t.Errorf("the session of %s is over", a.Name)
			}
		}
	}
	if cookies == 0 {
		t.Error("no session was looked at")
	}
	if v := admin.VerifyAudit(cfg.State.Dir); !v.Verified || v.Records == 0 {
		t.Errorf("administrative record: %+v", v)
	}
	if v := accesslog.Verify(cfg.State.Dir); !v.Verified || v.Records == 0 {
		t.Errorf("access record: %+v", v)
	}
	if d := rt.Definitions.Current().Document(); len(d.Trunks) != 2 {
		t.Errorf("%d trunks", len(d.Trunks))
	}
	if !rt.Accounts.TokensOpenAll() || rt.Accounts.Unreadable() != nil || rt.Accounts.Count() != 0 {
		t.Error("the accounts are not those of an installation without them")
	}
	// Nothing of it was written again.
	for name, b := range was {
		if now, err := os.ReadFile(filepath.Join(cfg.State.Dir, name)); err != nil || string(now) != string(b) {
			t.Errorf("%s changed: %v", name, err)
		}
	}
}

func sameNodes(s access.Scope, names []string) bool {
	have, _ := s.OnlyNodes()
	return slices.Equal(have, names)
}
