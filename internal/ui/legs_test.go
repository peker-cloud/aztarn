// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// Requirements: 007/FR-016, 007/FR-024, 007/FR-026, 007/FR-027
func TestLegsOfACall(t *testing.T) {
	s := open(t)
	at := s.Clock.Now()
	legs := webrig.Transferred("moved")
	ids := s.PlayLegs(at, legs)
	_, whole := s.Token("all", nil)
	_, some := s.Token("some", []access.Permission{access.ViewCalls}, "edge-b")
	cookie := s.signIn(whole, false)
	part := s.signIn(some, false)

	for _, state := range []string{"in progress", "stored"} {
		for i, id := range ids {
			x := s.see("/calls/"+id, cookie)
			rows := x.table("legs-title")
			if x.status != http.StatusOK || len(rows) != 3 {
				t.Fatalf("%s, from leg %d: %d %q", state, i+1, x.status, rows)
			}
			if len(all(x.Node, "id", "whole")) != 1 || !strings.Contains(x.body, "/calls/"+id+"/whole") {
				t.Errorf("%s: no way to the whole call", state)
			}
			for n, r := range rows {
				how := r[len(r)-1]
				if r[0] != string(rune('1'+n)) || r[2] != "5550101" || r[3] != legs[n].To || (n == i) != (how == "This call") || n != i && !strings.HasPrefix(how, "Deterministic") {
					t.Errorf("%s, from leg %d: %q", state, i+1, r)
				}
			}
			if !strings.Contains(x.body, "has the header X-CID with the value “moved”") || !strings.Contains(x.body, `/calls/`+ids[0]+`?m=1`) {
				t.Errorf("%s: no evidence", state)
			}
		}
		x := s.see("/calls/"+ids[1]+"/whole", cookie)
		flow := x.table("messages")
		if len(flow) != 11+4*map[string]int{"stored": 1}[state] || flow[0][0] != "1" || flow[2][0] != "2" || !strings.Contains(x.body, "Largest correction: 0 ms") {
			t.Errorf("%s: %q", state, flow)
		}
		if len(x.table("leg-1-media")) != 2 || len(x.table("leg-3-media")) != 2 || strings.Index(x.body, "leg-1-media") > strings.Index(x.body, "leg-3-media") {
			t.Errorf("%s: the media of each leg", state)
		}
		if two := s.see("/calls/"+ids[1]+"/whole?leg="+ids[0]+"&leg="+ids[2], cookie).table("messages"); len(two) != 8+4*map[string]int{"stored": 1}[state] {
			t.Errorf("%s: two legs: %d", state, len(two))
		}
		// Of what is on other nodes there is a number.
		x = s.see("/calls/"+ids[2], part)
		if rows := x.table("legs-title"); len(rows) != 1 || !strings.Contains(x.body, "2 more legs, on nodes that you cannot see") || strings.Contains(x.body, ids[0]) || strings.Contains(x.body, "5550161") {
			t.Errorf("%s: limited: %q", state, rows)
		}
		if state == "in progress" {
			s.EndLegs(at, legs)
		}
	}
	alone := invite(s.Rig, "alone@example.com", "edge-a", "5550109")
	if x := s.see("/calls/"+alone, cookie); !strings.Contains(x.body, "Linked legs: none") || !strings.Contains(x.body, "Compared, without a link") || !strings.Contains(x.body, "Not evaluated: the method is off") {
		t.Error("a call without links does not say what each method observed")
	}
}

// Requirements: 007/FR-002, 007/FR-016
func TestHeaderThatNamesTheOtherLeg(t *testing.T) {
	s := open(t)
	legs := []webrig.Leg{
		{CallID: "first@example.com", Node: "edge-a", Src: "192.0.2.10:5060", Dst: webrig.PBX, From: "5550101", To: "5550160", Status: "200 OK", Last: true},
		{CallID: "second@example.com", Node: "edge-a", Src: webrig.PBX, Dst: "192.0.2.60:5060", From: "5550101", To: "5550161", After: time.Second, More: []string{"X-CID: first@example.com"}, Status: "200 OK", Last: true},
	}
	ids := s.PlayLegs(s.Clock.Now(), legs)
	_, secret := s.Token("all", nil)
	cookie := s.signIn(secret, false)
	for i, id := range ids {
		if x := s.see("/calls/"+id, cookie); len(x.table("legs-title")) != 2 || !strings.Contains(x.body, "The header X-CID of a leg has the Call-ID of the other one: “first@example.com”.") {
			t.Errorf("from leg %d: %q", i+1, x.table("legs-title"))
		}
	}
}
