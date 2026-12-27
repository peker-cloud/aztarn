// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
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
