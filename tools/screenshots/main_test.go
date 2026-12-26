// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// Requirements: 012/FR-012
func TestArguments(t *testing.T) {
	for _, x := range []struct {
		args []string
		want string
	}{
		{[]string{"-size", "1440"}, "want for example 1440x900"},
		{[]string{"-size", "10x10"}, "want for example 1440x900"},
		{[]string{"-only", "sign-in,other"}, `-only "other": the images are sign-in,`},
		{[]string{"-other"}, "not defined"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Run(t.TempDir(), x.args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), x.want) {
			t.Errorf("%q: exit %d, %s", x.args, code, stderr.String())
		}
	}
}

// A failure stops the images, and what was started is still cleaned up, the
// last one first.
//
// Requirements: 012/FR-012
func TestStage(t *testing.T) {
	var out bytes.Buffer
	var dir string
	order := ""
	err := onStage(context.Background(), &out, func(s testing.TB) {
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
	if err := onStage(context.Background(), &out, func(testing.TB) {}); err != nil {
		t.Error(err)
	}
}
