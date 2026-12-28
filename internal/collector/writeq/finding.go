// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"fmt"
	"slices"
	"time"
)

// Severity of a finding; the zero value is none.
type Severity int

// Severities, from least to most.
const (
	SeverityInfo Severity = iota + 1
	SeverityNotice
	SeverityWarning
	SeverityCritical
)

var severityNames = []string{"info", "notice", "warning", "critical"}

func (s Severity) String() string {
	if s < SeverityInfo || s > SeverityCritical {
		return ""
	}
	return severityNames[s-1]
}

// ParseSeverity reads the name of a severity.
func ParseSeverity(name string) (Severity, bool) {
	i := slices.Index(severityNames, name)
	return Severity(i + 1), i >= 0
}

// MarshalText implements encoding.TextMarshaler.
func (s Severity) MarshalText() ([]byte, error) {
	if s.String() == "" {
		return nil, fmt.Errorf("severity %d", int(s))
	}
	return []byte(s.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (s *Severity) UnmarshalText(b []byte) error {
	v, ok := ParseSeverity(string(b))
	if !ok {
		return fmt.Errorf("unknown severity %q", b)
	}
	*s = v
	return nil
}

// Classes of the media of an answered call (CallRecord.MediaClass).
const (
	MediaBoth   = "both"
	MediaOneWay = "one_way"
	MediaNone   = "no_media"
)

// Directions of a stream.
const (
	FromCaller = "from_caller"
	FromCallee = "from_callee"
)

// Origins of a threshold.
const (
	OriginDefault = "default"
	OriginSet     = "set"
)

// Quantity is a value with its unit.
type Quantity struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	// Origin of a threshold: OriginDefault, or OriginSet once an
	// administrator set or confirmed it.
	Origin string `json:"origin,omitempty"`
}

// Limits of the findings of a call.
const (
	MaxFindings      = 32
	MaxFindingsBytes = 8 << 10
	MaxEvidence      = 8
)

// Finding is a condition of a rule that a call met (data-model.md Finding).
type Finding struct {
	Rule       string         `json:"rule"`
	Version    int            `json:"version"`
	Severity   Severity       `json:"severity"`
	Measured   *Quantity      `json:"measured,omitempty"`
	Threshold  *Quantity      `json:"threshold,omitempty"`
	Parameters map[string]any `json:"parameters,omitempty"`
	Direction  string         `json:"direction,omitempty"`
	Node       string         `json:"node,omitempty"` // absent when several
	From       *time.Time     `json:"from,omitempty"`
	To         *time.Time     `json:"to,omitempty"`
	// Evidence are message:SEQ, stream:NODE:INDEX, report:INDEX and
	// range:FROM:TO.
	Evidence     []string `json:"evidence,omitempty"`
	EvidenceCut  bool     `json:"evidence_cut,omitempty"`
	Confidence   *float64 `json:"confidence,omitempty"`
	SuppressedBy string   `json:"suppressed_by,omitempty"`
}
