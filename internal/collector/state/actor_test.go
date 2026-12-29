// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"encoding/json"
	"testing"
)

// Requirements: 008/FR-012
func TestActor(t *testing.T) {
	for text, a := range map[string]Actor{
		`{"kind":"process","uid":0,"user":"root"}`:                                                      {Kind: ActorProcess, User: "root"},
		`{"kind":"token","id":"ab","user":"wall","api_token":"ab","from":"192.0.2.1"}`:                  {Kind: ActorToken, ID: "ab", User: "wall", From: "192.0.2.1"},
		`{"kind":"user","id":"cd","user":"ann","from":"192.0.2.1","client":"Browser/1.0","token":"ab"}`: {Kind: ActorUser, ID: "cd", User: "ann", From: "192.0.2.1", Client: "Browser/1.0", Token: "ab"},
	} {
		b, err := json.Marshal(a)
		if err != nil || string(b) != text {
			t.Errorf("%s %v, want %s", b, err, text)
		}
		var back Actor
		if err := json.Unmarshal(b, &back); err != nil || back != a {
			t.Errorf("%+v %v, want %+v", back, err, a)
		}
	}
	// Those of the versions before 008.
	for text, want := range map[string]Actor{
		`{"uid":1000,"user":"deploy"}`:       {Kind: ActorProcess, UID: 1000, User: "deploy"},
		`{"user":"script","api_token":"ab"}`: {Kind: ActorToken, ID: "ab", User: "script"},
	} {
		var a Actor
		if err := json.Unmarshal([]byte(text), &a); err != nil || a != want {
			t.Errorf("%s: %+v %v", text, a, err)
		}
	}
	if s := (Actor{Kind: ActorUser, ID: "cd", User: "ann", From: "x", Client: "y"}.Bare()); s.From != "" || s.Client != "" || s.String() != "ann" {
		t.Errorf("%+v", s)
	}
}
