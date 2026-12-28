// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/pcapio"
	"go.yaml.in/yaml/v3"
)

// MaxCaptureSize is the largest capture a case may hold (FR-002).
const MaxCaptureSize = 2 << 20

// Origins of a golden case.
const (
	OriginFieldAnonymized = "field-anonymized"
	OriginSynthetic       = "synthetic"
	OriginLab             = "lab"
)

// Tags is the fixed tag vocabulary (data-model.md, Golden case.tags).
var Tags = []string{
	"b2bua", "clock-skew", "forked", "fragmented", "hep", "ipv6", "legs", "multi-node",
	"one-way-media", "registration", "rtcp", "scanner", "srtp", "tcp", "tls",
	"transfer", "vlan",
}

// Profiles is the set of analysis profiles (data-model.md, Golden case.profiles).
var Profiles = []string{"conservative", "standard", "strict"}

// Anonymized records how a field capture was anonymized.
type Anonymized struct {
	ToolVersion string            `yaml:"tool_version"`
	Options     map[string]string `yaml:"options"`
	Verified    bool              `yaml:"verified"`
}

// ClockPoint is one measured offset of a node clock, at a time relative
// to the start of the capture (Golden case.clock_offsets).
type ClockPoint struct {
	TUS      int64 `yaml:"t_us"`
	OffsetUS int64 `yaml:"offset_us"`
}

// OffsetAt returns a node's injected offset in microseconds at t_us after
// the capture start: the clock_offsets series when the node has one
// (linear between points, constant outside them), else its clock_skews
// value, else 0.
func (c *Case) OffsetAt(node string, tUS int64) int64 {
	pts := c.ClockOffsets[node]
	switch {
	case len(pts) == 0:
		return c.ClockSkews[node]
	case tUS <= pts[0].TUS:
		return pts[0].OffsetUS
	}
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if tUS < b.TUS {
			return a.OffsetUS + (b.OffsetUS-a.OffsetUS)*(tUS-a.TUS)/(b.TUS-a.TUS)
		}
	}
	return pts[len(pts)-1].OffsetUS
}

// DropSpan is a time in which a node dropped data.
type DropSpan struct {
	FromUS int64 `yaml:"from_us"`
	ToUS   int64 `yaml:"to_us"`
}

// Case is one golden case: case.yaml plus its directory.
type Case struct {
	ID           string      `yaml:"id"`
	Description  string      `yaml:"description"`
	Tags         []string    `yaml:"tags"`
	Origin       string      `yaml:"origin"`
	Anonymized   *Anonymized `yaml:"anonymized"`
	Requirements []string    `yaml:"requirements"`
	// NodeDrops are the times in which a node dropped data, from the first
	// packet of the case.
	NodeDrops    map[string][]DropSpan   `yaml:"node_drops"`
	Profiles     []string                `yaml:"profiles"`
	ClockSkews   map[string]int64        `yaml:"clock_skews"`
	ClockOffsets map[string][]ClockPoint `yaml:"clock_offsets"`
	Reviewed     bool                    `yaml:"reviewed"`
	ReviewedBy   string                  `yaml:"reviewed_by"`

	Dir string `yaml:"-"` // case directory
}

// CapturePath returns the path of the case's capture.
func (c *Case) CapturePath() string { return filepath.Join(c.Dir, "capture.pcapng") }

// ExpectedDir returns the directory of the expected files.
func (c *Case) ExpectedDir() string { return filepath.Join(c.Dir, "expected") }

// ExpectedFiles returns the expected file names (sorted), e.g. "assembly.yaml".
func (c *Case) ExpectedFiles() ([]string, error) {
	ents, err := os.ReadDir(c.ExpectedDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// LoadCase reads dir/case.yaml. Unknown fields are rejected.
func LoadCase(dir string) (*Case, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "case.yaml"))
	if err != nil {
		return nil, fmt.Errorf("golden: case %s: %w", filepath.Base(dir), err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	c := &Case{}
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("golden: %s/case.yaml: %w", filepath.Base(dir), err)
	}
	c.Dir = dir
	return c, nil
}

// LoadCorpus loads every case directory under root (testdata/golden).
// Subdirectories without case.yaml are returned as errors, never skipped.
func LoadCorpus(root string) ([]*Case, []error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, []error{err}
	}
	var cases []*Case
	var errs []error
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		c, err := LoadCase(filepath.Join(root, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		cases = append(cases, c)
	}
	return cases, errs
}

var (
	idRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,63}$`)
	reqRe   = regexp.MustCompile(`^[0-9]{3}/FR-[0-9]{3}[a-z]?$`)
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

// ValidateOptions configures Validate.
type ValidateOptions struct {
	// KnownRequirement reports whether a qualified requirement ID exists.
	// Nil skips the catalog lookup (the format is still checked).
	KnownRequirement func(id string) bool
}

// Validate checks every rule of the case (data-model.md, Golden case, and
// contracts/golden-case.md, rules 1–3). It does not check the review state,
// which the runner and the golden sub-check report separately.
func (c *Case) Validate(opts ValidateOptions) []error {
	var errs []error
	bad := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("golden: case %s: %s", filepath.Base(c.Dir), fmt.Sprintf(format, args...)))
	}
	if !idRe.MatchString(c.ID) {
		bad("id %q does not match %s", c.ID, idRe)
	}
	if c.ID != filepath.Base(c.Dir) {
		bad("id %q differs from the directory name", c.ID)
	}
	if n := utf8.RuneCountInString(c.Description); n < 1 || n > 500 {
		bad("description must have 1–500 characters (has %d)", n)
	}
	for _, t := range c.Tags {
		if !slices.Contains(Tags, t) {
			bad("tag %q is not in the vocabulary %v", t, Tags)
		}
	}
	switch c.Origin {
	case OriginSynthetic, OriginLab:
	case OriginFieldAnonymized:
		if c.Anonymized == nil || c.Anonymized.ToolVersion == "" || !c.Anonymized.Verified {
			bad("origin field-anonymized needs anonymized.tool_version and anonymized.verified: true")
		}
	default:
		bad("origin %q is not one of %s, %s, %s", c.Origin, OriginFieldAnonymized, OriginSynthetic, OriginLab)
	}
	for _, r := range c.Requirements {
		switch {
		case !reqRe.MatchString(r):
			bad("requirement %q is not a qualified ID like 002/FR-005", r)
		case opts.KnownRequirement != nil && !opts.KnownRequirement(r):
			bad("requirement %q does not exist", r)
		}
	}
	for _, p := range c.Profiles {
		if !slices.Contains(Profiles, p) {
			bad("profile %q is not one of %v", p, Profiles)
		}
	}
	for node, pts := range c.ClockOffsets {
		for i := 1; i < len(pts); i++ {
			if pts[i].TUS <= pts[i-1].TUS {
				bad("clock_offsets of %s must have increasing t_us", node)
				break
			}
		}
	}
	if emailRe.MatchString(c.ReviewedBy) {
		bad("reviewed_by must be a role or handle, not an email address")
	}
	if c.Reviewed && strings.TrimSpace(c.ReviewedBy) == "" {
		bad("reviewed: true needs reviewed_by")
	}
	if _, err := c.Definitions(); err != nil {
		errs = append(errs, fmt.Errorf("golden: case %s: %w", filepath.Base(c.Dir), err))
	}
	errs = append(errs, c.validateCapture()...)
	files, err := c.ExpectedFiles()
	if err != nil {
		bad("%v", err)
	}
	if len(files) == 0 {
		bad("no expected file in expected/")
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(c.ExpectedDir(), f))
		if err != nil {
			bad("%v", err)
			continue
		}
		if !IsCanonical(raw) {
			bad("expected/%s is not canonical YAML (regenerate it with make golden-add)", f)
		}
	}
	return errs
}

// Definitions returns those of definitions.json, or nil without the file.
func (c *Case) Definitions() (*definitions.Document, error) {
	b, err := os.ReadFile(filepath.Join(c.Dir, "definitions.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d, err := definitions.Parse(b)
	if err == nil {
		err = definitions.Validate(d)
	}
	if err != nil {
		return nil, fmt.Errorf("definitions.json: %w", err)
	}
	return d, nil
}

func (c *Case) validateCapture() []error {
	bad := func(format string, args ...any) []error {
		return []error{fmt.Errorf("golden: case %s: %s", filepath.Base(c.Dir), fmt.Sprintf(format, args...))}
	}
	st, err := os.Stat(c.CapturePath())
	if err != nil {
		return bad("capture.pcapng: %v", err)
	}
	if st.Size() > MaxCaptureSize {
		return bad("capture.pcapng has %d bytes, over the %d-byte limit", st.Size(), MaxCaptureSize)
	}
	f, err := os.Open(c.CapturePath())
	if err != nil {
		return bad("%v", err)
	}
	defer f.Close()
	r, err := pcapio.NewReader(f)
	if err != nil {
		return bad("capture.pcapng: %v", err)
	}
	if r.Format() != pcapio.FormatPcapng {
		return bad("capture must be pcapng, not %s", r.Format())
	}
	if c.Origin == OriginFieldAnonymized {
		ok := slices.ContainsFunc(r.SectionComments(), func(s string) bool {
			return strings.HasPrefix(s, "anonymized by aztarn")
		})
		if !ok {
			return bad("field-anonymized capture has no 'anonymized by aztarn' section comment")
		}
	}
	for {
		_, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return bad("capture.pcapng: %v", err)
		}
	}
}
