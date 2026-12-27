// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

const okExpected = "flows: []\nundecoded: 0\nincomplete_fragments: 0\n"

func errText(errs []error) string {
	var b strings.Builder
	for _, e := range errs {
		fmt.Fprintln(&b, e)
	}
	return b.String()
}

// Requirements: 012/FR-002
func TestValidCasePasses(t *testing.T) {
	c := writeCase(t, "two-frames", validCaseYAML("two-frames"), twoFrames(t), map[string]string{"packets.yaml": okExpected})
	known := func(id string) bool { return id == "012/FR-002" }
	if errs := c.Validate(ValidateOptions{KnownRequirement: known}); len(errs) != 0 {
		t.Fatal(errText(errs))
	}
}

// Requirements: 012/FR-002
func TestCaseRulesAreEnforced(t *testing.T) {
	base := validCaseYAML("rule-case")
	cases := []struct {
		name, from, to, want string
	}{
		{"id differs from directory", "id: rule-case", "id: other-case", "differs from the directory"},
		{"id format", "id: rule-case", "id: R", "does not match"},
		{"empty description", "description: Two UDP datagrams between documentation addresses.", "description: \"\"", "1–500 characters"},
		{"long description", "description: Two UDP datagrams between documentation addresses.", "description: " + strings.Repeat("x", 501), "1–500 characters"},
		{"tag vocabulary", "tags: [multi-node]", "tags: [funny]", `tag "funny"`},
		{"origin", "origin: synthetic", "origin: mystery", "origin \"mystery\""},
		{"anonymized required", "origin: synthetic", "origin: field-anonymized", "anonymized.tool_version"},
		{"requirement format", "requirements: [012/FR-002]", "requirements: [FR-002]", "qualified ID"},
		{"requirement unknown", "requirements: [012/FR-002]", "requirements: [012/FR-999]", "does not exist"},
		{"profile", "profiles: [standard]", "profiles: [lenient]", `profile "lenient"`},
		{"email reviewer", "reviewed_by: maintainer", "reviewed_by: someone@example.com", "not an email address"},
		{"reviewed without reviewer", "reviewed_by: maintainer", "reviewed_by: \"\"", "needs reviewed_by"},
	}
	known := func(id string) bool { return id == "012/FR-002" }
	for _, tc := range cases {
		y := strings.Replace(base, tc.from, tc.to, 1)
		c := writeCase(t, "rule-case", y, twoFrames(t), map[string]string{"packets.yaml": okExpected})
		got := errText(c.Validate(ValidateOptions{KnownRequirement: known}))
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: want %q in:\n%s", tc.name, tc.want, got)
		}
	}
}

// Requirements: 012/FR-002
func TestCaseFilesAreRequired(t *testing.T) {
	big := append(twoFrames(t), bytes.Repeat([]byte{0}, MaxCaptureSize)...)
	cases := []struct {
		name     string
		capture  []byte
		expected map[string]string
		want     string
	}{
		{"no expected file", twoFrames(t), nil, "no expected file"},
		{"non-canonical expected", twoFrames(t), map[string]string{"packets.yaml": "flows:   []\n"}, "not canonical"},
		{"no capture", nil, map[string]string{"packets.yaml": okExpected}, "capture.pcapng"},
		{"capture too large", big, map[string]string{"packets.yaml": okExpected}, "over the"},
		{"capture not pcapng", []byte("not a capture at all, just some text bytes"), map[string]string{"packets.yaml": okExpected}, "capture.pcapng"},
	}
	for _, tc := range cases {
		c := writeCase(t, "file-case", validCaseYAML("file-case"), tc.capture, tc.expected)
		if got := errText(c.Validate(ValidateOptions{})); !strings.Contains(got, tc.want) {
			t.Errorf("%s: want %q in:\n%s", tc.name, tc.want, got)
		}
	}
	if _, err := LoadCase(t.TempDir()); err == nil {
		t.Error("a directory without case.yaml loaded")
	}
}

// Requirements: 012/FR-002
func TestDefinitionsOfACase(t *testing.T) {
	c := writeCase(t, "def-case", validCaseYAML("def-case"), twoFrames(t), map[string]string{"packets.yaml": okExpected})
	for text, want := range map[string]string{
		`{"format":1,"profile":"strict"}`: "", `{"format":1,"profile":"gone"}`: "definitions.json", `{"format":1,"more":1}`: "definitions.json",
	} {
		if err := writeFile(c.Dir+"/definitions.json", text); err != nil {
			t.Fatal(err)
		}
		if got := errText(c.Validate(ValidateOptions{})); want == "" && strings.Contains(got, "definitions") || !strings.Contains(got, want) {
			t.Errorf("%s: want %q in:\n%s", text, want, got)
		}
	}
}

func TestUnknownCaseFieldsAreRejected(t *testing.T) {
	dir := writeCase(t, "unk-case", validCaseYAML("unk-case"), nil, nil).Dir
	if err := writeFile(dir+"/case.yaml", validCaseYAML("unk-case")+"colour: red\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCase(dir); err == nil {
		t.Error("unknown field accepted")
	}
}

// Requirements: 012/FR-002
func TestFieldAnonymizedCaptureNeedsTheComment(t *testing.T) {
	y := strings.Replace(validCaseYAML("anon-case"), "origin: synthetic",
		"origin: field-anonymized\nanonymized:\n  tool_version: 0.1.0\n  options: {rtp_payload: zero}\n  verified: true", 1)
	c := writeCase(t, "anon-case", y, twoFrames(t), map[string]string{"packets.yaml": okExpected})
	if got := errText(c.Validate(ValidateOptions{})); !strings.Contains(got, "anonymized by aztarn") {
		t.Errorf("missing comment not reported:\n%s", got)
	}
}

// Requirements: 012/FR-002
func TestClockOffsets(t *testing.T) {
	c := &Case{
		ClockSkews:   map[string]int64{"node-b": 40000},
		ClockOffsets: map[string][]ClockPoint{"node-c": {{TUS: 0, OffsetUS: 0}, {TUS: 1000, OffsetUS: 100}, {TUS: 2000, OffsetUS: 5000}}},
	}
	for _, tc := range []struct {
		node string
		t    int64
		want int64
	}{
		{"node-a", 5, 0}, {"node-b", 5, 40000}, {"node-c", -1, 0}, {"node-c", 500, 50}, {"node-c", 1000, 100}, {"node-c", 9000, 5000},
	} {
		if got := c.OffsetAt(tc.node, tc.t); got != tc.want {
			t.Errorf("%s at %d: %d, want %d", tc.node, tc.t, got, tc.want)
		}
	}
	c.ClockOffsets["node-d"] = []ClockPoint{{TUS: 5}, {TUS: 5}}
	c.Dir, c.ID = t.TempDir(), "x"
	found := false
	for _, err := range c.Validate(ValidateOptions{}) {
		if strings.Contains(err.Error(), "increasing t_us") {
			found = true
		}
	}
	if !found {
		t.Error("non-increasing series accepted")
	}
}
