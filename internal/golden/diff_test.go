// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// Requirements: 012/FR-002
func TestDiffUnifiedFormat(t *testing.T) {
	a := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\nm\nn\n"
	b := "a\nb\nc\nD\ne\nf\ng\nh\ni\nj\nk\nl\nm\nn\nz\n"
	want := "--- expected\n+++ actual\n" +
		"@@ -1,7 +1,7 @@\n a\n b\n c\n-d\n+D\n e\n f\n g\n" +
		"@@ -12,3 +12,4 @@\n l\n m\n n\n+z\n"
	if got := Diff("expected", "actual", a, b); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Changes closer than six lines share one hunk.
	near := Diff("e", "a", "a\nb\nc\nd\ne\n", "A\nb\nc\nd\nE\n")
	if strings.Count(near, "@@ ") != 1 {
		t.Errorf("near changes split into hunks:\n%s", near)
	}
	if Diff("x", "y", a, a) != "" {
		t.Error("equal texts produced a diff")
	}
}

func TestDiffEdgeCases(t *testing.T) {
	if got := Diff("a", "b", "", "x\n"); got != "--- a\n+++ b\n@@ -0,0 +1 @@\n+x\n" {
		t.Errorf("insert into empty:\n%s", got)
	}
	if got := Diff("a", "b", "x\n", ""); got != "--- a\n+++ b\n@@ -1 +0,0 @@\n-x\n" {
		t.Errorf("delete all:\n%s", got)
	}
}

// applying the edit script must turn a into b, for random inputs.
func TestMyersScriptIsCorrect(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		x := randLines(r)
		y := randLines(r)
		var got []string
		for _, o := range myers(x, y) {
			switch o.kind {
			case opEqual:
				if x[o.ai] != y[o.bi] {
					t.Fatalf("equal op on different lines")
				}
				got = append(got, x[o.ai])
			case opInsert:
				got = append(got, y[o.bi])
			}
		}
		if strings.Join(got, "\n") != strings.Join(y, "\n") {
			t.Fatalf("script from %q to %q gives %q", x, y, got)
		}
	}
}

func randLines(r *rand.Rand) []string {
	n := r.IntN(12)
	out := make([]string, n)
	for i := range out {
		out[i] = string(rune('a' + r.IntN(4)))
	}
	return out
}
