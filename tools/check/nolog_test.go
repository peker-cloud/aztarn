// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
)

// Requirements: 001/FR-030
func TestNoLogOnThePacketPath(t *testing.T) {
	root := writeTree(t, map[string]string{
		"internal/agent/pipeline/a.go":     "package pipeline\nimport \"log/slog\"\nvar _ = slog.Info\n",
		"internal/sip/b.go":                "package sip\nimport (\n\t\"fmt\"\n\tl \"log\"\n)\nvar _, _ = fmt.Sprint, l.Print\n",
		"internal/rtp/c.go":                "package rtp\nimport \"fmt\"\nvar _ = fmt.Sprint\n",
		"internal/rtcp/d_test.go":          "package rtcp\nimport \"log/slog\"\nvar _ = slog.Info\n",
		"internal/agent/transport/e.go":    "package transport\nimport \"log/slog\"\nvar _ = slog.Info\n",
		"internal/agent/pipeline/sub/f.go": "package sub\nimport \"log/slog\"\nvar _ = slog.Info\n",
	})
	r := checkNoLog(root)
	if r.OK {
		t.Fatal("nolog passed")
	}
	got := strings.Join(r.Lines, "\n")
	for _, want := range []string{"internal/agent/pipeline/a.go:2: imports log/slog", "internal/sip/b.go:4: imports log", "internal/agent/pipeline/sub/f.go"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"rtp/c.go", "d_test.go", "transport/e.go"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("%s reported:\n%s", unwanted, got)
		}
	}
	if r := checkNoLog(writeTree(t, map[string]string{"internal/sip/ok.go": "package sip\n"})); !r.OK {
		t.Errorf("clean tree: %v", r.Lines)
	}
}
