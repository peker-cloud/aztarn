// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

func suppressions(t *testing.T, dir string, clk clock.Clock) *Suppressions {
	t.Helper()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return OpenSuppressions(st, clk)
}

func audited(*Suppression) error { return nil }

func anyone(*Suppression) bool { return true }

// Requirements: 006/FR-015, 006/FR-016
func TestSuppressionInItsTime(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	clk, dir := clock.NewFake(now), t.TempDir()
	s, set := suppressions(t, dir, clk), Compile(&Document{Format: Format, Trunks: []Trunk{{Name: "carrier-a"}}})
	var records []Suppression
	record := func(x *Suppression) error { records = append(records, *x); return nil }
	create := func(x Suppression) *Suppression {
		t.Helper()
		x.ByID, x.ByName = "t1", "ana"
		out, err := s.Create(x, set, record)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	all := create(Suppression{Rule: "media.loss", Until: now.Add(time.Hour), Reason: "  works on a link "})
	if all.State(now) != SuppressionActive || !all.From.Equal(now) || all.Reason != "works on a link" || len(all.ID) != 32 || !all.CreatedAt.Equal(now) {
		t.Errorf("%+v", all)
	}
	past := create(Suppression{Rule: "media.jitter", Scope: Scope{Node: "edge-a"}, From: now.Add(-time.Hour), Until: now.Add(time.Hour)})
	if !past.From.Equal(now) {
		t.Errorf("one from the past begins at %v", past.From)
	}
	later := create(Suppression{Rule: "media.one-way", Scope: Scope{Trunk: "carrier-a"}, From: now.Add(time.Hour), Until: now.Add(2 * time.Hour)})
	if later.State(now) != SuppressionPlanned {
		t.Errorf("%+v", later)
	}

	by := func(rule, node, in, out string, at time.Duration) string {
		return s.Current().By(rule, node, in, out, now.Add(at))
	}
	for name, x := range map[string]struct{ got, want string }{
		"everywhere":              {by("media.loss", "edge-b", "", "", 0), all.ID},
		"another rule":            {by("media.mos", "edge-b", "", "", 0), ""},
		"before it":               {by("media.loss", "edge-b", "", "", -1), ""},
		"at its end":              {by("media.loss", "edge-b", "", "", time.Hour), ""},
		"just before its end":     {by("media.loss", "edge-b", "", "", time.Hour-1), all.ID},
		"its node":                {by("media.jitter", "edge-a", "", "", 0), past.ID},
		"another node":            {by("media.jitter", "edge-b", "", "", 0), ""},
		"planned":                 {by("media.one-way", "edge-a", "carrier-a", "", 0), ""},
		"by the trunk it came":    {by("media.one-way", "edge-a", "carrier-a", "", time.Hour), later.ID},
		"by the trunk it went to": {by("media.one-way", "edge-a", "", "carrier-a", time.Hour), later.ID},
		"by no trunk":             {by("media.one-way", "edge-a", "", "", time.Hour), ""},
	} {
		if x.got != x.want {
			t.Errorf("%s: %q", name, x.got)
		}
	}

	// Ending one that is planned, and one that is active.
	clk.Advance(10 * time.Minute)
	for _, id := range []string{later.ID, all.ID} {
		x, err := s.End(id, anyone, record)
		if err != nil || x.State(clk.Now()) != SuppressionEnded || !x.EndedAt.Equal(clk.Now()) {
			t.Errorf("%+v %v", x, err)
		}
		if _, err := s.End(id, anyone, record); !errcode.Is(err, errcode.DefinitionNotFound) {
			t.Errorf("ended twice: %v", err)
		}
	}
	if by("media.loss", "edge-b", "", "", 5*time.Minute) != all.ID || by("media.loss", "edge-b", "", "", 10*time.Minute) != "" {
		t.Error("it applies until it was ended")
	}
	if _, err := s.End(past.ID, func(*Suppression) bool { return false }, record); !errcode.Is(err, errcode.DefinitionNotFound) {
		t.Errorf("of another node: %v", err)
	}
	if len(records) != 5 || records[4].EndedAt == nil {
		t.Errorf("%d audit records", len(records))
	}
	clk.Advance(time.Hour)
	if s.Current()[1].State(clk.Now()) != SuppressionExpired {
		t.Error("it has not expired")
	}

	// They are the same after a restart, and leave 30 days after their end.
	if again := suppressions(t, dir, clk); len(again.Current()) != 3 || again.Current()[0].ID != all.ID || !again.Current()[0].EndedAt.Equal(*s.Current()[0].EndedAt) {
		t.Errorf("%+v", again.Current())
	}
	clk.Advance(30*24*time.Hour - 55*time.Minute)
	last := create(Suppression{Rule: "media.loss", Until: clk.Now().Add(time.Hour)})
	if got := s.Current(); len(got) != 2 || got[0].ID != past.ID || got.Newest()[0].ID != last.ID {
		t.Errorf("%+v", got)
	}
}

// Requirements: 006/FR-015
func TestSuppressionThatIsNotAccepted(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(now)
	s, set := suppressions(t, t.TempDir(), clk), Compile(&Document{Format: Format})
	hour := now.Add(time.Hour)
	for path, x := range map[string]Suppression{
		"rule":    {Rule: "media.nothing", Until: hour},
		"scope":   {Rule: "media.loss", Until: hour, Scope: Scope{Node: "edge-a", Trunk: "carrier-a"}},
		"node":    {Rule: "media.loss", Until: hour, Scope: Scope{Node: "a\nb"}},
		"trunk":   {Rule: "media.loss", Until: hour, Scope: Scope{Trunk: "carrier-b"}},
		"until":   {Rule: "media.loss"},
		"until ":  {Rule: "media.loss", Until: now},
		"until  ": {Rule: "media.loss", Until: now.AddDate(1, 0, 0).Add(time.Millisecond)},
		"reason":  {Rule: "media.loss", Until: hour, Reason: strings.Repeat("ñ", MaxReason+1)},
	} {
		_, err := s.Create(x, set, audited)
		var list Errors
		if !errcode.Is(err, errcode.DefinitionsInvalid) || !errors.As(err, &list) || len(list) != 1 || list[0].Path != strings.TrimSpace(path) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if _, err := s.Create(Suppression{Rule: "media.loss", Until: now.AddDate(1, 0, 0), Reason: strings.Repeat("ñ", MaxReason)}, set, audited); err != nil {
		t.Errorf("a year and the longest reason: %v", err)
	}
	// Without its audit record nothing changes.
	full := errors.New("audit")
	if _, err := s.Create(Suppression{Rule: "media.loss", Until: hour}, set, func(*Suppression) error { return full }); !errors.Is(err, full) || len(s.Current()) != 1 {
		t.Errorf("%v, %d", err, len(s.Current()))
	}
	if _, err := s.End(s.Current()[0].ID, anyone, func(*Suppression) error { return full }); !errors.Is(err, full) || s.Current()[0].EndedAt != nil {
		t.Errorf("%v, %+v", err, s.Current()[0])
	}
}

// Requirements: 006/FR-015
func TestSuppressionsAreBounded(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	dir := t.TempDir()
	list := make([]string, MaxSuppressions)
	for i := range list {
		until := clk.Now().Add(time.Hour)
		if i == 7 || i == 9 {
			until = clk.Now().Add(-time.Duration(i) * time.Minute)
		}
		list[i] = fmt.Sprintf(`{"id":"s%d","rule":"media.loss","scope":{},"from":"2026-12-01T00:00:00Z","until":%q,"by_id":"","by_name":"","created_at":"2026-12-01T00:00:00Z"}`, i, until.Format(time.RFC3339))
	}
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, state.FileSuppressions), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"format":1,"suppressions":[` + strings.Join(list, ",") + `]}`)
	s, set := suppressions(t, dir, clk), Compile(&Document{Format: Format})
	if s.Unreadable() != nil || len(s.Current()) != MaxSuppressions {
		t.Fatal(s.Unreadable(), len(s.Current()))
	}
	next := Suppression{Rule: "media.loss", Until: clk.Now().Add(time.Hour)}
	for _, gone := range []string{"s9", "s7"} {
		if _, err := s.Create(next, set, audited); err != nil || len(s.Current()) != MaxSuppressions || slices.ContainsFunc(s.Current(), func(x Suppression) bool { return x.ID == gone }) {
			t.Errorf("%s: %v, %d", gone, err, len(s.Current()))
		}
	}
	if _, err := s.Create(next, set, audited); !errcode.Is(err, errcode.DefinitionsLimit) {
		t.Errorf("over the limit: %v", err)
	}

	// A file that cannot be read suppresses nothing, and stays.
	write("{")
	s = suppressions(t, dir, clk)
	if s.Unreadable() == nil || len(s.Current()) != 0 {
		t.Fatal("it was read")
	}
	if _, err := s.Create(next, set, audited); err != nil || s.Unreadable() != nil {
		t.Fatal(err, s.Unreadable())
	}
	if b, err := os.ReadFile(filepath.Join(dir, state.FileSuppressions+".unreadable-20261220T120000Z")); err != nil || string(b) != "{" {
		t.Errorf("%q %v", b, err)
	}
	if again := suppressions(t, dir, clk); len(again.Current()) != 1 {
		t.Errorf("%d", len(again.Current()))
	}
}

func FuzzSuppressions(f *testing.F) {
	f.Add([]byte(`{"format":1,"suppressions":[{"id":"a","rule":"media.loss","scope":{"node":"edge-a"},"from":"2026-12-01T00:00:00Z","until":"2026-12-02T00:00:00Z"}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		list, err := parseSuppressions(b)
		if err != nil && list != nil || len(list) > MaxSuppressions {
			t.Fatal(err, len(list))
		}
		list.By("media.loss", "edge-a", "", "", time.Now())
	})
}
