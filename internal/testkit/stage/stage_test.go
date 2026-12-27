// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

// A failure stops the rest, and what was started is still cleaned up, the
// last one first.
//
// Requirements: 012/FR-012
func TestRun(t *testing.T) {
	var out bytes.Buffer
	var dir string
	order := ""
	err := Run(context.Background(), &out, func(s testing.TB) {
		dir = s.TempDir()
		s.Cleanup(func() { order += "a" })
		s.Cleanup(func() { order += "b"; s.Fatal("again") })
		s.Fatalf("no %s", "page")
		order += "never"
	})
	if err == nil || order != "ba" || out.String() != "no page\nagain\n" {
		t.Errorf("%v, %q, %q", err, order, out.String())
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s stays: %v", dir, err)
	}
	if err := Run(context.Background(), &out, func(testing.TB) {}); err != nil {
		t.Error(err)
	}
}
