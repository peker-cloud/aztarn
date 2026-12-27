// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/ui"
)

// reads are the readings of captured text since there were n records, each
// with its call.
func (s *site) reads(n int) (out []string) {
	for _, r := range s.records()[n:] {
		if r.Action == "call.read_raw" {
			out = append(out, r.Object.Call)
		}
	}
	return out
}

// Requirements: 005/FR-011, 005/FR-022
func TestVisits(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	busy, basic := s.Calls["busy"][0].String(), s.Calls["basic-call"][0].String()
	visit := func(uuid string) string {
		t.Helper()
		x := s.see("/calls/"+uuid, cookie)
		n := all(x.Node, "id", "call")
		if len(n) != 1 {
			t.Fatalf("no call: %d %s", x.status, words(x.Node))
		}
		raw, _ := attr(n[0], "data-raw")
		return raw
	}
	get := func(path, cookie string) (int, string) {
		t.Helper()
		s.Clock.Forward(time.Second)
		r := s.do(asked{path: path, cookie: cookie})
		return r.StatusCode, text(r)
	}
	expect := func(what string, n int, want ...string) {
		t.Helper()
		if got := s.reads(n); !slices.Equal(got, want) {
			t.Errorf("%s: readings of %q, want %q", what, got, want)
		}
	}

	n := len(s.records())
	first, second := visit(busy), visit(busy)
	if first == second || !strings.HasPrefix(first, "/calls/"+busy+"/raw?visit=") {
		t.Fatalf("visits %q and %q", first, second)
	}
	s.see("/calls/"+busy+"?m=1", cookie)
	if status, _ := get("/calls/"+busy+"/state", cookie); status != http.StatusOK {
		t.Errorf("state: %d", status)
	}
	expect("opening", n)

	status, body := get(first, cookie)
	if status != http.StatusOK || !strings.Contains(body, "INVITE sip:") {
		t.Fatalf("%d %.200s", status, body)
	}
	// It is what the API answers, byte for byte.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/api/v1/calls/"+busy, nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if text(resp) != body {
		t.Error("not the answer of the API")
	}
	n = len(s.records())
	get(first, cookie)
	get(first, cookie)
	expect("the same visit", n)
	get(second, cookie)
	expect("another visit", n, busy)

	// Many at the same time are one.
	n = len(s.records())
	third := visit(busy)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { s.do(asked{path: third, cookie: cookie}) })
	}
	wg.Wait()
	expect("at the same time", n, busy)

	// A visit belongs to its call and session.
	n = len(s.records())
	get(strings.Replace(third, busy, basic, 1), cookie)
	expect("the visit of another call", n, basic)
	n = len(s.records())
	other := s.signIn(secret, false)
	get(third, other)
	expect("the visit of another session", n, busy)

	n = len(s.records())
	s.Clock.Forward(time.Hour)
	get(third, cookie)
	expect("an hour later", n, busy)

	n = len(s.records())
	for _, bad := range []string{"", "?visit=", "?visit=1", "?visit=" + strings.Repeat("G", 32)} {
		if status, body := get("/calls/"+busy+"/raw"+bad, cookie); status != http.StatusBadRequest || !strings.Contains(body, "AZ-1308") {
			t.Errorf("%q: %d %s", bad, status, body)
		}
	}
	// The page of one message is a reading each time, unless there is none.
	page := "/calls/" + busy + "/messages/"
	for range 2 {
		if status, body := get(page+"1", cookie); status != http.StatusOK || !strings.Contains(body, "INVITE sip:") || strings.Contains(body, "␍") {
			t.Errorf("a message: %d", status)
		}
	}
	for _, x := range []string{"0", "-1", "99999", "x"} {
		if status, _ := get(page+x, cookie); status != http.StatusNotFound {
			t.Errorf("message %s: %d", x, status)
		}
	}
	expect("one message", n, busy, busy)

	// Without the permission there is a notice, and no text.
	_, limited := s.Token("no raw", []access.Permission{access.ViewCalls})
	person := s.signIn(limited, false)
	n = len(s.records())
	x := s.see("/calls/"+busy, person)
	if _, ok := attr(all(x.Node, "id", "call")[0], "data-raw"); ok || len(all(x.Node, "id", "raw")) != 0 || !strings.Contains(x.body, "does not have the permission to read raw SIP") || strings.Contains(x.body, "INVITE sip:") {
		t.Error("without the permission: the page")
	}
	for _, path := range []string{first, page + "1"} {
		if status, body := get(path, person); status != http.StatusForbidden || strings.Contains(body, "INVITE sip:") {
			t.Errorf("without the permission: %s: %d", path, status)
		}
	}
	expect("without the permission", n)

	if known, again := ui.Remembers(10_001, time.Now()); known != 10_000 || !again {
		t.Errorf("%d visits are known, the oldest forgotten: %v", known, again)
	}
}
