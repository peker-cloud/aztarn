// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Result values of one case and stage (contracts/reports.md, golden[]).
const (
	Passed     = "passed"
	Failed     = "failed"
	Pending    = "pending"
	Unreviewed = "unreviewed"
)

// Result is the outcome of comparing one expected file.
type Result struct {
	Case   string
	Stage  string // expected file stem, e.g. "assembly" or "findings.strict"
	Status string
	// Detail explains a non-passing result: the unified diff and, when the
	// stage renders, the expected and actual renderings side by side.
	Detail string
}

// splitStem maps an expected file stem to the stage and profile:
// "findings.strict" → ("findings", "strict").
func splitStem(stem string) (stage, profile string) {
	stage, profile, _ = strings.Cut(stem, ".")
	return stage, profile
}

// Run compares every expected file of c with the output of its registered
// stage. An expected file without a stage is pending; every result of an
// unreviewed case that is equal is unreviewed (a failure too).
func Run(c *Case) []Result {
	files, err := c.ExpectedFiles()
	if err != nil {
		return []Result{{Case: c.ID, Stage: "expected", Status: Failed, Detail: err.Error()}}
	}
	var out []Result
	for _, f := range files {
		stem := strings.TrimSuffix(f, ".yaml")
		res := Result{Case: c.ID, Stage: stem}
		name, profile := splitStem(stem)
		st, ok := Lookup(name)
		switch {
		case !ok:
			res.Status = Pending
			res.Detail = "pending (stage not implemented)"
		case st.PerProfile != (profile != ""):
			res.Status = Failed
			res.Detail = fmt.Sprintf("expected/%s does not match stage %q (per_profile=%v)", f, name, st.PerProfile)
		case profile != "" && !slices.Contains(c.Profiles, profile):
			res.Status = Failed
			res.Detail = fmt.Sprintf("expected/%s is for profile %q, which case.yaml does not list", f, profile)
		default:
			res.Status, res.Detail = compare(c, st, profile, f)
		}
		if !c.Reviewed && res.Status == Passed {
			res.Status = Unreviewed
			res.Detail = "golden: unreviewed: set reviewed: true and reviewed_by in case.yaml after reading expected/" + f
		}
		out = append(out, res)
	}
	return out
}

func compare(c *Case, st Stage, profile, file string) (string, string) {
	want, err := os.ReadFile(filepath.Join(c.ExpectedDir(), file))
	if err != nil {
		return Failed, err.Error()
	}
	got, err := Actual(c, st, profile)
	if err != nil {
		return Failed, fmt.Sprintf("stage %s: %v", st.Name, err)
	}
	if string(got) == string(want) {
		return Passed, ""
	}
	var b strings.Builder
	b.WriteString(Diff("expected/"+file, "actual", string(want), string(got)))
	if st.Render != nil {
		if wn, err := Parse(want); err == nil {
			gn, _ := Parse(got)
			b.WriteString("\n")
			b.WriteString(SideBySide("expected", st.Render(wn), "actual", st.Render(gn)))
		}
	}
	return Failed, b.String()
}

// Actual runs a stage on a case and returns its canonical bytes.
func Actual(c *Case, st Stage, profile string) ([]byte, error) {
	n, err := st.Run(Input{Case: c, Profile: profile})
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, fmt.Errorf("stage %s: nothing to compare in this case", st.Name)
	}
	return Marshal(n), nil
}

// Generate runs the stages with the given names, or every registered one
// without names, on c and returns the expected files
// it produces, by file name. Per-profile stages run once per profile of the
// case. Used by `make golden-add`.
func Generate(c *Case, only ...string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(only) == 0 {
		only = Stages()
	}
	for _, name := range only {
		st, ok := Lookup(name)
		if !ok {
			return nil, fmt.Errorf("no stage %q", name)
		}
		profiles := []string{""}
		if st.PerProfile {
			profiles = c.Profiles
		}
		for _, p := range profiles {
			n, err := st.Run(Input{Case: c, Profile: p})
			if err != nil {
				return nil, fmt.Errorf("stage %s: %w", name, err)
			}
			if n == nil {
				continue // it has nothing to say of the case
			}
			file := name + ".yaml"
			if p != "" {
				file = name + "." + p + ".yaml"
			}
			out[file] = Marshal(n)
		}
	}
	return out, nil
}
