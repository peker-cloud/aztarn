// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
)

func hasCode(err error, want errcode.Code) bool {
	if q, ok := errors.AsType[*query.Error](err); ok {
		return q.Code == want
	}
	e, ok := errors.AsType[*errcode.Error](err)
	return ok && e.Code == want
}

// Requirements: 004/FR-007
func TestCreateRefuses(t *testing.T) {
	r := newRig(t)
	for _, tc := range []struct {
		name string
		q    Request
		code errcode.Code
	}{
		{"nothing to look for", Request{Query: "to:5550002"}, errcode.APIRequestInvalid},
		{"long text", Request{Text: strings.Repeat("x", MaxText+1)}, errcode.APIRequestInvalid},
		{"options without a text", Request{Header: "X-A", Regex: true}, errcode.APIRequestInvalid},
		{"header", Request{Header: "X A"}, errcode.APIRequestInvalid},
		{"method", Request{Text: "a", Method: "IN VITE"}, errcode.APIRequestInvalid},
		{"code", Request{Text: "a", Code: 99}, errcode.APIRequestInvalid},
		{"range", Request{Text: "a", Range: query.RangeText{Last: "8d"}}, errcode.SearchRangeTooLong},
		{"expression", Request{Text: "ab[z-a]", Regex: true}, errcode.DeepSearchExpression},
	} {
		if _, err := r.Create(token("a"), tc.q, nil); !hasCode(err, tc.code) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	_, err := r.Create(token("a"), Request{Text: "ab[z-a]", Regex: true}, nil)
	if e, ok := errors.AsType[*query.Error](err); !ok || e.Position != 3 || e.Length != 3 {
		t.Errorf("%+v", err)
	}
	// Without its record a job does not exist.
	full := errors.New("no record")
	if _, err := r.Create(token("a"), lastDay("a"), func(Job) error { return full }); !errors.Is(err, full) {
		t.Error(err)
	}
	if entries, _ := os.ReadDir(r.dir); len(r.List(token("a"))) != 0 || len(entries) != 0 {
		t.Error("something stays of a job that was refused")
	}
	r.cfg.Enabled = false
	if _, err := r.Create(token("a"), lastDay("a"), nil); !hasCode(err, errcode.DeepSearchDisabled) {
		t.Error(err)
	}
}

// Requirements: 004/FR-007
func TestQueue(t *testing.T) {
	r := newRig(t)
	r.cfg.MaxQueued = 3
	r.db.add(t, 1, start.Add(-time.Minute), "edge-a", "7731")
	a1, a2 := r.create(token("a"), lastDay("1")), r.create(token("a"), lastDay("2"))
	b1 := r.create(token("b"), lastDay("3"))
	c1, a3 := r.create(token("c"), lastDay("4")), r.create(token("a"), lastDay("5"))
	for i, want := range []struct {
		j        Job
		state    State
		position int
	}{{a1, Running, 0}, {a2, Queued, 1}, {b1, Running, 0}, {c1, Queued, 2}, {a3, Queued, 3}} {
		if want.j.State != want.state || want.j.Position != want.position {
			t.Errorf("%d: %s, position %d", i, want.j.State, want.j.Position)
		}
	}
	if _, err := r.Create(token("d"), lastDay("6"), nil); !hasCode(err, errcode.DeepSearchQueueFull) {
		t.Error(err)
	}
	// b ends: its place goes to c, because a has one already.
	if _, err := r.Cancel(token("b"), b1.ID); err != nil {
		t.Fatal(err)
	}
	if r.job(c1.ID).State != Running || r.job(a2.ID).State != Queued {
		t.Errorf("c %s, a %s", r.job(c1.ID).State, r.job(a2.ID).State)
	}
	if j, _ := r.Get(token("a"), a3.ID); j.Position != 2 {
		t.Errorf("position %d", j.Position)
	}
	if j, err := r.Cancel(token("a"), a3.ID); err != nil || j.State != Cancelled || j.StartedAt != nil {
		t.Errorf("%+v %v", j, err)
	}
	r.finish(a2.ID)
	if j, err := r.Cancel(token("a"), a2.ID); err != nil || j.State != Finished {
		t.Errorf("a job that ended is cancelled: %+v %v", j, err)
	}
}

// Requirements: 004/FR-007
func TestDisabled(t *testing.T) {
	r := newRig(t)
	a, b := r.create(token("a"), lastDay("1")), r.create(token("a"), lastDay("2"))
	r.cfg.Enabled = false
	r.turn()
	for _, id := range []string{a.ID, b.ID} {
		if j := r.job(id); j.State != Stopped || j.Reason != ReasonDisabled {
			t.Errorf("%s %s", j.State, j.Reason)
		}
	}
	r.cfg.Enabled = true
	if j := r.create(token("a"), lastDay("3")); j.State != Running {
		t.Errorf("%s", j.State)
	}
}

// Requirements: 004/FR-024
func TestRestart(t *testing.T) {
	r := newRig(t)
	r.db.perCall = 50 * time.Millisecond
	for i := range 300 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "7731")
	}
	ended := r.finish(r.create(token("b"), Request{Text: "7731", Range: query.RangeText{Last: "3m"}}).ID)
	running, queued := r.create(token("a"), lastDay("7731")), r.create(token("a"), lastDay("7731"))
	for r.job(running.ID).Matches < 10 {
		r.turn()
	}
	before := r.job(running.ID).Matches
	// A line that was being written.
	f, err := os.OpenFile(filepath.Join(r.dir, running.ID, fileMatches), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"call_uuid":"`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(r.dir, callID(9).String())
	if err := os.Mkdir(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	for id, want := range map[string]State{ended.ID: Finished, running.ID: Interrupted, queued.ID: Interrupted} {
		if j := r.job(id); j.State != want || j.ExpiresAt == nil {
			t.Errorf("%s, want %s", j.State, want)
		}
	}
	if got := len(r.matches(token("a"), running.ID)); got != before {
		t.Errorf("%d matches, want %d", got, before)
	}
	if r.turn() {
		t.Error("an interrupted job goes on")
	}
	if _, err := os.Stat(broken); err == nil {
		t.Error("a directory without a job stays")
	}
}

// Requirements: 004/FR-008
func TestExpiry(t *testing.T) {
	r := newRig(t)
	j := r.finish(r.create(token("a"), lastDay("7731")).ID)
	r.clk.Advance(24*time.Hour - time.Second)
	r.clean()
	if len(r.jobs) != 1 {
		t.Fatal("it expired early")
	}
	r.clk.Advance(time.Second)
	r.clean()
	if _, err := os.Stat(filepath.Join(r.dir, j.ID)); len(r.jobs) != 0 || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%d jobs, %v", len(r.jobs), err)
	}
	if _, err := r.Get(token("a"), j.ID); !hasCode(err, errcode.APINotFound) {
		t.Error(err)
	}
	// Not more than a number of jobs, and not more than a size.
	var ids []string
	for range maxJobs + 3 {
		r.clk.Advance(time.Second)
		ids = append(ids, r.finish(r.create(token("a"), lastDay("7731")).ID).ID)
	}
	r.clean()
	if len(r.jobs) != maxJobs || r.jobs[0].ID != ids[3] {
		t.Errorf("%d jobs", len(r.jobs))
	}
	r.jobs[50].size = maxBytes + 1 // the ones before it do not help
	if !r.clean() || len(r.jobs) != maxJobs-51 || r.jobs[0].ID != ids[3+51] {
		t.Errorf("%d jobs", len(r.jobs))
	}
}

// Requirements: 004/FR-008
func TestSpace(t *testing.T) {
	r := newRig(t)
	r.db.add(t, 1, start.Add(-time.Minute), "edge-a", "7731")
	id := r.create(token("a"), lastDay("7731")).ID
	r.job(id).size = maxBytes
	if j := r.finish(id); j.State != Stopped || j.Reason != ReasonSpace {
		t.Errorf("%s %s", j.State, j.Reason)
	}
	// The file cannot be written.
	id = r.create(token("a"), lastDay("7731")).ID
	if err := os.Mkdir(filepath.Join(r.dir, id, fileMatches), 0o700); err != nil {
		t.Fatal(err)
	}
	if j := r.finish(id); j.State != Failed || j.Reason != ReasonDisk || j.Matches != 0 {
		t.Errorf("%s %s", j.State, j.Reason)
	}
}

// Requirements: 004/FR-036, 005/FR-032
func TestTokenEnds(t *testing.T) {
	r := newRig(t)
	a1, a2, b := r.create(token("a"), lastDay("1")), r.create(token("a"), lastDay("2")), r.create(token("b"), lastDay("3"))
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRenewed) + r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenForgotten); n != 0 {
		t.Errorf("a renewal ended %d jobs", n)
	}
	if n := r.EndOf(access.Ref{Kind: access.KindToken, ID: "a"}, access.TokenRevoked); n != 2 {
		t.Errorf("%d jobs", n)
	}
	for _, id := range []string{a1.ID, a2.ID} {
		if j := r.job(id); j.State != Cancelled || j.Reason != "token_revoked" {
			t.Errorf("%s %s", j.State, j.Reason)
		}
	}
	if r.job(b.ID).State != Running {
		t.Error("the job of another token ended")
	}
}

// Requirements: 004/FR-024, 004/FR-035
func TestWhoSees(t *testing.T) {
	r := newRig(t)
	for i := range 6 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), []string{"edge-a", "edge-b"}[i%2], "7731")
	}
	manager := token("m")
	manager.Permissions = append(manager.Permissions, access.ManageSettings)
	limited := token("l", "edge-a")
	limited.Permissions = manager.Permissions
	j := r.finish(r.create(token("a"), lastDay("7731")).ID)
	for name, tc := range map[string]struct {
		who  *access.Identity
		sees bool
	}{"owner": {token("a"), true}, "another": {token("b"), false}, "manager": {manager, true}, "manager of one node": {limited, false}} {
		_, err := r.Get(tc.who, j.ID)
		_, merr := r.Matches(t.Context(), tc.who, j.ID, "", 10)
		if n := len(r.List(tc.who)); (n == 1) != tc.sees || (err == nil) != tc.sees || (merr == nil) != tc.sees || !tc.sees && !hasCode(err, errcode.APINotFound) {
			t.Errorf("%s: %d jobs, %v, %v", name, n, err, merr)
		}
	}
	// A job finds only calls of the nodes of its owner, and shows only those
	// that the owner may see when it reads them.
	if n := len(r.matches(token("a", "edge-a"), j.ID)); n != 3 {
		t.Errorf("%d matches of one node", n)
	}
	k := r.finish(r.create(token("c", "edge-b"), lastDay("7731")).ID)
	if k.Matches != 3 || fmt.Sprint(k.Nodes) != "[edge-b]" {
		t.Errorf("%d matches, nodes %v", k.Matches, k.Nodes)
	}
}

// Requirements: 004/FR-007, 004/FR-004
func TestMatchesWhileItRuns(t *testing.T) {
	r := newRig(t)
	r.db.perCall = 50 * time.Millisecond
	for i := range 300 {
		r.db.add(t, i, start.Add(-time.Duration(i+1)*time.Minute), "edge-a", "7731")
	}
	id := r.create(token("a"), lastDay("7731")).ID
	p, err := r.Matches(t.Context(), token("a"), id, "", 100)
	if err != nil || len(p.Matches) != 0 || p.Next == "" {
		t.Fatalf("before the first match: %+v %v", p, err)
	}
	seen, cursor := 0, p.Next
	for cursor != "" {
		r.turn()
		if p, err = r.Matches(t.Context(), token("a"), id, cursor, 100); err != nil {
			t.Fatal(err)
		}
		for _, m := range p.Matches {
			if m.CallUUID != callID(seen) {
				t.Fatalf("%s at %d", m.CallUUID, seen)
			}
			seen++
		}
		cursor = p.Next
	}
	if seen != 300 || p.Job.State != Finished {
		t.Errorf("%d matches, %s", seen, p.Job.State)
	}
	other := r.create(token("a"), lastDay("7731")).ID
	first, _ := r.Matches(t.Context(), token("a"), id, "", 1)
	for name, c := range map[string]struct{ id, cursor string }{"another job": {other, first.Next}, "no cursor": {id, "abc"}} {
		if _, err := r.Matches(t.Context(), token("a"), c.id, c.cursor, 1); !hasCode(err, errcode.SearchCursorInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
