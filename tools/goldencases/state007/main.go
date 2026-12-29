// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command state007 wrote testdata/collector/state-007: the state directory of
// a collector of specification 007, before there were users, with invented
// data. It ran with the code of that version, so the directory is kept as it
// is and never written again: the program refuses to. What the tokens could
// do then is in answers.json, for the test of the upgrade (008 FR-024).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search/saved"
	"github.com/peker-cloud/aztarn/internal/session"
)

// Answers is what the version that wrote the directory decided for a token.
type Answers struct {
	Token       string              `json:"token"`
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Valid       bool                `json:"valid"`
	Permissions []access.Permission `json:"permissions,omitempty"`
	Nodes       []string            `json:"nodes,omitempty"`
	// Decisions has the code of a refusal, or ok, for each permission, and
	// with /whole for what is about the whole installation.
	Decisions map[string]string `json:"decisions,omitempty"`
	Cookie    string            `json:"cookie,omitempty"` // of its session
}

func main() {
	if err := run(filepath.Join("testdata", "collector", "state-007")); err != nil {
		fmt.Fprintln(os.Stderr, "state007:", err)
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
	clk, reg := clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)), metrics.New()
	log, root := slog.New(slog.NewTextHandler(io.Discard, nil)), state.Actor{UID: 0, User: "root"}
	record, err := admin.OpenAudit(dir)
	if err != nil {
		return err
	}
	write := func(action, target string, token *admin.AuditedToken, changes ...string) error {
		return record.Write(admin.Record{At: clk.Now(), Actor: root, Action: action, Target: target, Result: admin.ResultOK, Changes: changes, APIToken: token})
	}
	audited := func(action string) func(access.Token) error {
		return func(t access.Token) error {
			return write(action, t.ID, &admin.AuditedToken{Name: t.Name, Permissions: t.Permissions, Nodes: t.Nodes, ExpiresAt: t.ExpiresAt})
		}
	}
	tokens, err := access.OpenTokens(st, func() int { return 200 }, clk, reg)
	if err != nil {
		return err
	}
	var all []Answers
	for _, n := range []access.NewToken{
		{Name: "everything", Permissions: access.Permissions, TTL: access.MaxTokenTTL},
		{Name: "support", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch, access.Acknowledge}, TTL: access.MaxTokenTTL},
		{Name: "wall display", TTL: access.MaxTokenTTL},
		{Name: "one node", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw}, Nodes: []string{"edge-1"}, TTL: access.MaxTokenTTL},
		{Name: "settings of one node", Permissions: []access.Permission{access.ViewCalls, access.ManageSettings, access.ManageRules}, Nodes: []string{"edge-1", "edge-2"}, TTL: access.MaxTokenTTL},
		{Name: "pairs", Permissions: []access.Permission{access.SendPairs}, TTL: access.MaxTokenTTL},
		{Name: "short", TTL: access.MinTokenTTL},
		{Name: "revoked", TTL: access.MaxTokenTTL},
		{Name: "renewed", TTL: access.MaxTokenTTL},
	} {
		n.By = root
		t, text, err := tokens.Create(n, audited(admin.ActionAPITokenCreate))
		if err != nil {
			return err
		}
		all = append(all, Answers{Token: text, ID: t.ID, Name: t.Name})
		clk.Advance(time.Minute)
	}
	if _, _, err := tokens.Revoke(all[7].ID, root, audited(admin.ActionAPITokenRevoke)); err != nil {
		return err
	}
	before := all[8]
	if _, all[8].Token, _, err = tokens.Renew(before.ID, access.MaxTokenTTL, root, audited(admin.ActionAPITokenRenew)); err != nil {
		return err
	}
	before.Name = "renewed, with its first secret"
	all = append(all, before)
	clk.Advance(2 * time.Hour)

	accesses, err := accesslog.Open(accesslog.Options{
		StateDir: dir, Clock: clk, Metrics: reg, Event: func(observe.Event) {},
		Retention: func() time.Duration { return 90 * 24 * time.Hour }, MaxBytes: func() int64 { return 1 << 28 },
	})
	if err != nil {
		return err
	}
	from := netip.MustParseAddr("192.0.2.10")
	identity := func(who access.Ref) (*access.Identity, bool) { return tokens.Identity(who.ID) }
	gone := func(who access.Ref) bool { return tokens.Gone(who.ID) }
	ofSession := func(who access.Ref, _ session.Kind) (*access.Identity, bool) { return tokens.Used(who.ID) }
	sessions, err := session.Open(session.Options{State: st, Config: func() config.UI { return config.Defaults().UI }, Identity: ofSession, Used: ofSession, Clock: clk, Metrics: reg, Log: log})
	if err != nil {
		return err
	}
	searches, err := saved.Open(saved.Options{State: st, MaxPerOwner: func() int { return 100 }, MaxRange: func() time.Duration { return 31 * 24 * time.Hour }, Current: identity, Gone: gone, Clock: clk})
	if err != nil {
		return err
	}
	choices, err := session.OpenPreferences(session.PreferenceOptions{State: st, Current: identity, Gone: gone, Expired: func() map[string]time.Time { return nil }, Log: log})
	if err != nil {
		return err
	}
	for i := range all {
		a := &all[i]
		who, ok := tokens.Authenticate(a.Token)
		if a.Valid = ok; !ok {
			if err := accesses.Failure(from, accesslog.Record{Code: "AZ-1320"}); err != nil {
				return err
			}
			continue
		}
		a.Permissions, a.Nodes, a.Decisions = who.Permissions, nodesOf(who.Scope), map[string]string{}
		for _, p := range access.Permissions {
			for _, whole := range []bool{false, true} {
				name, answer := string(p), "ok"
				if whole {
					name += "/whole"
				}
				if _, err := access.Decide(who, access.Rule{Permission: p, Whole: whole}); err != nil {
					e, _ := errors.AsType[*errcode.Error](err)
					answer = e.Code.ID()
				}
				a.Decisions[name] = answer
			}
		}
		if i > 3 {
			continue
		}
		kind := session.Normal
		if a.Name == "wall display" {
			kind = session.Monitoring
		}
		if _, a.Cookie, err = sessions.Begin(who, kind, from, "America/Buenos_Aires", func(session.Session) error {
			return accesses.Write(accesslog.Record{Who: accesslog.WhoIs(who), From: from.String(), Action: accesslog.SessionBegin, Object: &accesslog.Object{Session: string(kind)}, Result: accesslog.OK})
		}); err != nil {
			return err
		}
		for _, shared := range []bool{false, true} {
			name := "failed calls"
			if shared {
				name += ", for all"
			}
			if _, err := searches.Create(who, saved.Values{Name: name, Query: "code:503", Range: query.RangeText{Last: "24h"}, Shared: shared}); err != nil {
				return err
			}
		}
		c := session.DefaultChoice
		c.Theme, c.PageSize = "dark", 50
		if err := choices.Set(who, c); err != nil {
			return err
		}
		q := "code:503"
		if err := accesses.Write(accesslog.Record{Who: accesslog.WhoIs(who), From: from.String(), Action: accesslog.Search, Object: &accesslog.Object{Query: &q}, Result: accesslog.OK, Calls: new(3)}); err != nil {
			return err
		}
	}
	defs := definitions.Open(st, clk)
	next := *defs.Current().Document()
	next.Trunks = []definitions.Trunk{{Name: "carrier-a", Matches: []definitions.Match{{Network: "198.51.100.0/24"}}}, {Name: "customer-b", Matches: []definitions.Match{{Network: "203.0.113.0/24"}}}}
	if _, err := defs.Change(next.Version, "everything", &next, func(_, after *definitions.Document) error {
		return write(admin.ActionDefinitionsChange, "definitions", nil, "trunks: 0 -> 2")
	}); err != nil {
		return err
	}
	// The end of Run writes the times of use, and closes the access record.
	over, cancel := context.WithCancel(context.Background())
	cancel()
	tokens.Run(over)
	sessions.Run(over)
	accesses.Run(over)
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(dir), "state-007-answers.json"), append(b, '\n'), 0o644)
}

func nodesOf(s access.Scope) []string {
	names, _ := s.OnlyNodes()
	return names
}
