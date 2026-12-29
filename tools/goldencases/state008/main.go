// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command state008 wrote testdata/collector/state-008: the state directory of
// a collector of specification 008, before there were alerts, with invented
// data. It ran with the code of that version, so the directory is kept as it
// is and never written again: the program refuses to. What each token and
// account could do then is in state-008-answers.json, for the test of the
// upgrade (009 FR-001a, FR-028).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Answers is what the version that wrote the directory knew of a token or of
// an account.
type Answers struct {
	Token       string              `json:"token,omitempty"`
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	BuiltIn     bool                `json:"built_in,omitempty"` // it has a role of the product
	Permissions []access.Permission `json:"permissions,omitempty"`
	Limits      []access.Limits     `json:"limits,omitempty"`
}

func main() {
	if err := run(filepath.Join("testdata", "collector", "state-008")); err != nil {
		fmt.Fprintln(os.Stderr, "state008:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return errors.New(dir + " exists: it is what a former version wrote")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := state.Open(dir)
	if err != nil {
		return err
	}
	ctx := context.Background()
	clk, reg := clock.NewFake(time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)), metrics.New()
	root := state.Actor{UID: 0, User: "root"}
	record, err := admin.OpenAudit(dir)
	if err != nil {
		return err
	}
	write := func(action, target string, changes []string) error {
		return record.Write(admin.Record{At: clk.Now(), Actor: root, Action: action, Target: target, Result: admin.ResultOK, Changes: changes})
	}

	defs := definitions.Open(st, clk)
	next := *defs.Current().Document()
	next.Trunks = []definitions.Trunk{{Name: "carrier-a", Matches: []definitions.Match{{Network: "198.51.100.0/24"}}}, {Name: "customer-b", Matches: []definitions.Match{{Network: "203.0.113.0/24"}}}}
	next.Destinations = []definitions.Destination{{Name: "mobile", Prefixes: []string{"549"}}}
	next.Tenants = []definitions.Tenant{{Name: "customer-b", Label: "Customer B", Trunks: []string{"customer-b"}}}
	if _, err := defs.Change(next.Version, "root", &next, func(_, _ *definitions.Document) error {
		return write(admin.ActionDefinitionsChange, "definitions", []string{"trunks: 0 -> 2", "tenants: 0 -> 1"})
	}); err != nil {
		return err
	}

	users := accounts.Open(accounts.Options{
		State: st, Config: func() config.SignIn { return config.Defaults().SignIn }, Clock: clk, Metrics: reg,
		FirstAdmin: func(accounts.User) error { return nil }, MaxUnchecked: func() time.Duration { return 24 * time.Hour },
	})
	by := accounts.By{}
	custom, err := users.CreateRole(by, accounts.RoleValues{Name: "Night shift", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw}}, func(c accounts.ChangedRole) error {
		return write("role.create", "Night shift", c.Lines())
	})
	if err != nil {
		return err
	}
	var all []Answers
	add := func(e accounts.Entry, once string) error {
		clk.Advance(time.Minute)
		s, err := users.SignIn(ctx, e.Name, once)
		if err != nil {
			return fmt.Errorf("%s: %w (%v)", e.Name, err, s)
		}
		return users.ChoosePassword(ctx, e.ID, "an invented phrase for "+e.Name, func() error { return write("password.change", e.Name, nil) })
	}
	audited := func(action string) accounts.Recorder {
		return func(c accounts.Changed) error { return write(action, "account", c.Lines()) }
	}
	e, once, err := users.CreateAdmin(ctx, by, "first", audited("user.create"))
	if err == nil {
		err = add(e, once)
	}
	if err != nil {
		return err
	}
	for _, v := range []accounts.UserValues{
		{Name: "on-duty", Roles: []string{accounts.RoleOperator}},
		{Name: "night", Roles: []string{custom.ID}},
		{Name: "customer", Roles: []string{accounts.RoleViewer}, Limits: accounts.Limits{Tenants: []string{"customer-b"}}},
		{Name: "of-one-node", Roles: []string{accounts.RoleOperator}, Limits: accounts.Limits{Nodes: []string{"edge-1"}}},
	} {
		e, once, err := users.CreateUser(ctx, by, v, audited("user.create"))
		if err == nil {
			err = add(e, once)
		}
		if err != nil {
			return err
		}
		who, ok := users.Identity(e.ID)
		if !ok {
			return errors.New(e.Name + " cannot enter")
		}
		all = append(all, Answers{ID: e.ID, Name: e.Name, BuiltIn: v.Roles[0] != custom.ID, Permissions: who.Permissions, Limits: who.Scope.Limits()})
	}

	tokens, err := access.OpenTokens(st, func() int { return 200 }, clk, reg)
	if err != nil {
		return err
	}
	for _, n := range []access.NewToken{
		{Name: "everything", Permissions: access.Permissions, TTL: access.MaxTokenTTL},
		{Name: "monitoring", Permissions: []access.Permission{access.ViewCalls}, TTL: access.MaxTokenTTL},
		{Name: "one node", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw}, Nodes: []string{"edge-1"}, TTL: access.MaxTokenTTL},
	} {
		n.By = root
		t, text, err := tokens.Create(n, func(t access.Token) error { return write(admin.ActionAPITokenCreate, t.ID, nil) })
		if err != nil {
			return err
		}
		who, _ := tokens.Authenticate(text)
		all = append(all, Answers{Token: text, ID: t.ID, Name: t.Name, Permissions: who.Permissions, Limits: who.Scope.Limits()})
	}

	accesses, err := accesslog.Open(accesslog.Options{
		StateDir: dir, Clock: clk, Metrics: reg, Event: func(observe.Event) {},
		Retention: func() time.Duration { return 90 * 24 * time.Hour }, MaxBytes: func() int64 { return 1 << 28 },
	})
	if err != nil {
		return err
	}
	who, _ := users.Identity(all[0].ID)
	q := "code:503"
	if err := accesses.Write(accesslog.Record{Who: accesslog.WhoIs(who), From: netip.MustParseAddr("192.0.2.10").String(), Action: accesslog.Search, Object: &accesslog.Object{Query: &q}, Result: accesslog.OK, Calls: new(3)}); err != nil {
		return err
	}
	over, cancel := context.WithCancel(ctx)
	cancel()
	tokens.Run(over)
	accesses.Run(over)
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(dir), "state-008-answers.json"), append(b, '\n'), 0o644)
}
