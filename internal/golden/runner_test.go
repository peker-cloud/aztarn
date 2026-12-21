// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"os"
	"strings"
	"testing"
)

func writeFile(path, body string) error { return os.WriteFile(path, []byte(body), 0o644) }

func init() {
	// Test stages; names start with "zz" so they cannot clash with real ones.
	Register(Stage{Name: "zzladder", Run: func(Input) (Node, error) {
		hop := func(t int64, msg string) Node {
			return NewMap().Set("t_us", Int(t)).Set("src", Str("192.0.2.10:5060")).Set("dst", Str("192.0.2.20:5060")).Set("message", Str(msg))
		}
		return NewMap().Set("calls", List{NewMap().Set("call_key", Str("c1")).Set("hops", List{hop(0, "INVITE"), hop(412, "100 Trying")})}), nil
	}, Render: Ladder})
	Register(Stage{Name: "zzprofile", PerProfile: true, Run: func(in Input) (Node, error) {
		return NewMap().Set("profile", Str(in.Profile)), nil
	}})
}

func byStage(rs []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range rs {
		m[r.Stage] = r
	}
	return m
}

// Requirements: 012/FR-002
func TestRunnerResults(t *testing.T) {
	goodLadder := "calls:\n  - call_key: c1\n    hops:\n      - t_us: 0\n        src: 192.0.2.10:5060\n        dst: 192.0.2.20:5060\n        message: INVITE\n      - t_us: 412\n        src: 192.0.2.10:5060\n        dst: 192.0.2.20:5060\n        message: 100 Trying\n"
	badLadder := strings.Replace(goodLadder, "412", "400", 1)
	if _, err := PacketsResult(""); err == nil {
		t.Fatal("PacketsResult on a missing file did not fail")
	}
	c := writeCase(t, "runner-case", validCaseYAML("runner-case"), twoFrames(t), map[string]string{
		"zzladder.yaml":           badLadder,
		"zzprofile.standard.yaml": "profile: standard\n",
		"zzprofile.strict.yaml":   "profile: strict\n",
		"zzprofile.yaml":          "profile: x\n",
		"unbuilt.yaml":            "a: 1\n",
	})
	gen, err := Generate(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(c.ExpectedDir()+"/packets.yaml", string(gen["packets.yaml"])); err != nil {
		t.Fatal(err)
	}
	r := byStage(Run(c))
	if got := r["packets"].Status; got != Passed {
		t.Errorf("packets: %s %s", got, r["packets"].Detail)
	}
	if got := r["unbuilt"]; got.Status != Pending || !strings.Contains(got.Detail, "stage not implemented") {
		t.Errorf("unbuilt: %+v", got)
	}
	if got := r["zzprofile.standard"].Status; got != Passed {
		t.Errorf("profile stage: %s %s", got, r["zzprofile.standard"].Detail)
	}
	if got := r["zzprofile.strict"]; got.Status != Failed || !strings.Contains(got.Detail, "does not list") {
		t.Errorf("unlisted profile: %+v", got)
	}
	if got := r["zzprofile"]; got.Status != Failed || !strings.Contains(got.Detail, "per_profile") {
		t.Errorf("profile stage without profile: %+v", got)
	}
	ladder := r["zzladder"]
	if ladder.Status != Failed {
		t.Fatalf("ladder: %+v", ladder)
	}
	for _, want := range []string{"--- expected/zzladder.yaml", "-      - t_us: 400", "+      - t_us: 412", "!        400  192.0.2.10:5060 -> 192.0.2.20:5060  100 Trying", "INVITE"} {
		if !strings.Contains(ladder.Detail, want) {
			t.Errorf("ladder detail lacks %q:\n%s", want, ladder.Detail)
		}
	}
	if gen["zzprofile.standard.yaml"] == nil || gen["zzprofile.strict.yaml"] != nil {
		t.Errorf("Generate produced %v", keys(gen))
	}
}

// Requirements: 012/FR-002
func TestUnreviewedCaseFails(t *testing.T) {
	y := strings.Replace(validCaseYAML("unrev-case"), "reviewed: true", "reviewed: false", 1)
	c := writeCase(t, "unrev-case", y, twoFrames(t), map[string]string{"unbuilt.yaml": "a: 1\n"})
	gen, _ := Generate(c)
	_ = writeFile(c.ExpectedDir()+"/packets.yaml", string(gen["packets.yaml"]))
	r := byStage(Run(c))
	if r["packets"].Status != Unreviewed || !strings.Contains(r["packets"].Detail, "golden: unreviewed") {
		t.Errorf("packets: %+v", r["packets"])
	}
	if r["unbuilt"].Status != Pending {
		t.Errorf("pending stage of an unreviewed case: %+v", r["unbuilt"])
	}
}

func TestPacketsStageCountsFlows(t *testing.T) {
	c := writeCase(t, "pk-case", validCaseYAML("pk-case"), twoFrames(t), nil)
	n, err := PacketsResult(c.CapturePath())
	if err != nil {
		t.Fatal(err)
	}
	want := `flows:
  - transport: udp
    src: 192.0.2.10:5060
    dst: 192.0.2.20:5060
    packets: 1
    payload_bytes: 35
    first_t_us: 0
    last_t_us: 0
  - transport: udp
    src: 192.0.2.20:5060
    dst: 192.0.2.10:5060
    packets: 1
    payload_bytes: 18
    first_t_us: 1500
    last_t_us: 1500
undecoded: 0
incomplete_fragments: 0
`
	if got := string(Marshal(n)); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
