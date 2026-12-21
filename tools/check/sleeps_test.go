// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
)

// Requirements: 012/FR-001
func TestSleepsInTestsAreRejected(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a/a_test.go": `package a
import "time"
func TestA() {
	time.Sleep(time.Second)
	time.Sleep(time.Millisecond) //aztarn:allow-sleep measures real scheduler latency
	time.Sleep(1) //aztarn:allow-sleep
}
`,
		"b/b_test.go": `package b
import tm "time"
func TestB() { tm.Sleep(1) }
`,
		"c/c.go":      "package c\nimport \"time\"\nfunc f() { time.Sleep(1) }\n",
		"d/d_test.go": "package d\nfunc TestD() { time := fake{}; time.Sleep(1) }\n",
	})
	r := checkSleeps(root)
	if r.OK {
		t.Fatal("sleeps passed")
	}
	got := strings.Join(r.Lines, "\n")
	for _, want := range []string{"a/a_test.go:4:", "a/a_test.go:6:", "b/b_test.go:3:"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"a/a_test.go:5:", "c/c.go", "d/d_test.go"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %s in:\n%s", unwanted, got)
		}
	}
}
