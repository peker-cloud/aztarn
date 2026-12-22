// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"net/netip"
	"slices"
	"time"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Phase says when a correlation summary was sent.
type Phase string

// Summary phases (research R-13).
const (
	PhaseStart  Phase = "start"
	PhaseChange Phase = "change"
	PhaseClose  Phase = "close"
)

// Summary is what correlation (007) receives about a call (FR-021).
type Summary struct {
	Phase        Phase
	CallUUID     string
	CallID       string
	From, To     string
	Nodes        []string
	StartedAt    time.Time
	Media        []netip.AddrPort // SDP receiving endpoints
	Fingerprints []*agentv1.Fingerprint
}

// Correlator receives call summaries at start, on SDP or flow changes (at
// most once per call per second) and at close. A multi-collector
// deployment can extend it to share summaries.
type Correlator interface {
	Summary(s Summary)
}

// NopCorrelator is the default: it does nothing.
type NopCorrelator struct{}

// Summary implements Correlator.
func (NopCorrelator) Summary(Summary) {}

// summary builds the call's summary for a phase.
func (c *Call) summary(p Phase) Summary {
	return Summary{
		Phase: p, CallUUID: c.UUID.String(), CallID: c.CallID, From: c.FromURI, To: c.ToURI,
		Nodes: slices.Clone(c.Nodes), StartedAt: time.Unix(0, c.FirstNS).UTC(),
		Media: slices.Clone(c.Media), Fingerprints: slices.Clone(c.Fingerprints),
	}
}
