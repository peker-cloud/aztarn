// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// References to what a finding is based on (data-model.md, Finding).

// MessageRef points at a message.
func MessageRef(m *Message) string { return fmt.Sprintf("message:%d", m.Hop.GetSeq()) }

// StreamRef points at what a node counted of a stream, by its position in the
// flows of the detail.
func (c *Call) StreamRef(flow int) string {
	return fmt.Sprintf("stream:%s:%d", c.Detail.GetFlows()[flow].GetNodeId(), flow)
}

// ReportRef points at a report, by its position in the detail.
func ReportRef(report int) string { return fmt.Sprintf("report:%d", report) }

// RangeRef points at a time.
func RangeRef(from, to time.Time) string {
	const layout = "20060102T150405.000Z"
	return "range:" + from.UTC().Format(layout) + ":" + to.UTC().Format(layout)
}

// Fit keeps the findings in what a row can have: each with the most
// references, then all in their bytes. References go first, from the end, and
// then the findings of the lowest severity.
func Fit(list []writeq.Finding) []writeq.Finding {
	out := make([]writeq.Finding, 0, min(len(list), writeq.MaxFindings))
	for _, f := range list {
		if len(out) == writeq.MaxFindings {
			break // they come by severity
		}
		if len(f.Evidence) > writeq.MaxEvidence {
			f.Evidence, f.EvidenceCut = f.Evidence[:writeq.MaxEvidence:writeq.MaxEvidence], true
		}
		out = append(out, f)
	}
	for keep := writeq.MaxEvidence - 1; keep >= 0 && size(out) > writeq.MaxFindingsBytes; keep-- {
		for i := range out {
			if f := &out[i]; len(f.Evidence) > keep {
				f.Evidence, f.EvidenceCut = f.Evidence[:keep:keep], true
			}
		}
	}
	for len(out) > 0 && size(out) > writeq.MaxFindingsBytes {
		out = slices.Delete(out, len(out)-1, len(out))
	}
	return out
}

func size(list []writeq.Finding) int {
	if len(list) == 0 {
		return 2
	}
	b, err := json.Marshal(list)
	if err != nil {
		return writeq.MaxFindingsBytes + 1
	}
	return len(b)
}
