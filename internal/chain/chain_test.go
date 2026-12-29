// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package chain

import (
	"strings"
	"testing"
)

// Requirements: 004/FR-030
func TestChain(t *testing.T) {
	if _, ok := Last([]byte("\n")); ok {
		t.Error("an empty file has a last line")
	}
	first := strings.Repeat("0", 64) + " a"
	second := Of([]byte(first)).String() + " b"
	if l, ok := Last([]byte(first + "\n" + second + "\n")); !ok || l != Of([]byte(second)) {
		t.Error("another last line")
	}
	decode := func(line []byte) (string, error) { return strings.Fields(string(line))[0], nil }
	for text, want := range map[string]string{
		first + "\n" + second + "\n": "",
		second + "\n":                "f:1: chain broken",
		first + "\n" + first + "\n":  "f:2: chain broken",
	} {
		w := Begin(t.TempDir())
		if got := Verify(strings.NewReader(text), "f", 1000, decode, w); !strings.HasPrefix(got, want) || (want == "") != (got == "") || want == "" && w.Records != 2 {
			t.Errorf("%q: %q after %d records", text, got, w.Records)
		}
	}
}
