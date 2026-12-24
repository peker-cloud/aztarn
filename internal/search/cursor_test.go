// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func somePosition() position {
	at := time.Date(2026, 12, 22, 15, 0, 0, 123_000, time.UTC)
	return position{Range: query.Range{From: at.Add(-time.Hour), To: at}, Upper: at.Add(-time.Minute), Step: 7 * time.Minute}
}

// Requirements: 004/FR-014
func TestCursorBelongsToItsRequest(t *testing.T) {
	k := Key{1, 2, 3}
	req := request{endpoint: "calls", identity: "token:1", query: "code:486", rng: query.RangeText{Last: "1h", Zone: "UTC"}}
	for _, after := range []bool{false, true} {
		p := somePosition()
		if after {
			p.After = &storage.Cursor{Start: p.Upper.Add(-time.Microsecond), UUID: [16]byte{9}}
		}
		text := k.sign(&p, &req)
		got, err := k.open(text, &req)
		if err != nil {
			t.Fatal(err)
		}
		if (got.After == nil) == after || after && *got.After != *p.After {
			t.Errorf("after %+v, want %+v", got.After, p.After)
		}
		if got.After, p.After = nil, nil; *got != p {
			t.Errorf("%+v, want %+v", got, p)
		}
		for name, change := range map[string]func(r *request){
			"endpoint":    func(r *request) { r.endpoint = "transactions" },
			"token":       func(r *request) { r.identity = "token:2" },
			"query":       func(r *request) { r.query = "code:487" },
			"no query":    func(r *request) { r.query = "" },
			"range":       func(r *request) { r.rng.Last = "2h" },
			"other range": func(r *request) { r.rng = query.RangeText{From: "1h", Zone: "UTC"} },
			"zone":        func(r *request) { r.rng.Zone = "" },
			"moved text":  func(r *request) { r.endpoint, r.identity = "callst", "oken:1" },
		} {
			o := req
			change(&o)
			if _, err := k.open(text, &o); !errcode.Is(err, errcode.SearchCursorInvalid) {
				t.Errorf("%s: %v", name, err)
			}
		}
		other := Key{1, 2, 4}
		if _, err := other.open(text, &req); !errcode.Is(err, errcode.SearchCursorInvalid) {
			t.Errorf("another key: %v", err)
		}
		// Every changed character, and texts that are not a cursor.
		for i := range text {
			c := byte('A')
			if text[i] == c {
				c = 'B'
			}
			if _, err := k.open(text[:i]+string(c)+text[i+1:], &req); !errcode.Is(err, errcode.SearchCursorInvalid) {
				t.Fatalf("changed at %d: %v", i, err)
			}
		}
		for _, s := range []string{"x", text + "A", text[1:], text + "=", strings.Repeat("A", len(text)), strings.Repeat("\n", len(text))} {
			if _, err := k.open(s, &req); !errcode.Is(err, errcode.SearchCursorInvalid) {
				t.Errorf("%q: %v", s, err)
			}
		}
		// A later format version, signed with the key.
		b, _ := base64.RawURLEncoding.DecodeString(text)
		b[0]++
		if _, err := k.open(base64.RawURLEncoding.EncodeToString(k.mac(b[:cursorBody:cursorBody])), &req); !errcode.Is(err, errcode.SearchCursorInvalid) {
			t.Errorf("another version: %v", err)
		}
	}
}

// Requirements: 004/FR-014
func TestKeySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	load := func() Key {
		t.Helper()
		s, err := state.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		k, err := LoadKey(s)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	a := load()
	if a == (Key{}) || load() != a {
		t.Error("the key is empty or did not survive")
	}
	s, _ := state.Open(dir)
	if err := s.WriteSecret(state.FileCursorKey, []byte("cut")); err != nil {
		t.Fatal(err)
	}
	if b := load(); b == a || b == (Key{}) || load() != b {
		t.Error("a file that cannot be used was not replaced")
	}
}

// Requirements: 004/FR-014
func FuzzCursor(f *testing.F) {
	k := Key{1}
	req := request{endpoint: "calls", identity: "token:1"}
	p := somePosition()
	valid := k.sign(&p, &req)
	f.Add(valid)
	f.Add("")
	f.Add(valid[:40])
	f.Fuzz(func(t *testing.T, s string) {
		got, err := k.open(s, &req)
		if err == nil && s != valid {
			t.Fatalf("%q was accepted: %+v", s, got)
		}
	})
}
