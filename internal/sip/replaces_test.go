// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sip

import (
	"strings"
	"testing"
)

// Requirements: 007/FR-002
func TestParseReplaces(t *testing.T) {
	for _, c := range []struct {
		in   string
		want Replaces
		ok   bool
	}{
		{"98732@sip.example.com;from-tag=r33th4x0r;to-tag=ff87ff", Replaces{"98732@sip.example.com", "r33th4x0r", "ff87ff", false}, true},
		{" 1 ; To-Tag = b ;early-only; FROM-TAG=a", Replaces{"1", "a", "b", true}, true},
		{"1%40example.com%3Bto-tag%3Db%3bfrom-tag=a", Replaces{"1@example.com", "a", "b", false}, true},
		{"100%;to-tag=b;from-tag=a%2", Replaces{"100%", "a%2", "b", false}, true},
		{"1;to-tag=b", Replaces{}, false},
		{";to-tag=b;from-tag=a", Replaces{}, false},
		{"a b;to-tag=b;from-tag=a", Replaces{}, false},
		{"", Replaces{}, false},
	} {
		got, ok := ParseReplaces([]byte(c.in))
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%q: %+v %v", c.in, got, ok)
		}
	}
}

func FuzzReplaces(f *testing.F) {
	for _, s := range []string{"1;to-tag=b;from-tag=a", "%", "%4", "%zz;=", ";;;", "1%3Bto-tag=a"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, ok := ParseReplaces(b)
		if ok && (r.CallID == "" || r.FromTag == "" || r.ToTag == "" || strings.ContainsAny(r.CallID, " ;")) {
			t.Errorf("%q: %+v", b, r)
		}
	})
}
