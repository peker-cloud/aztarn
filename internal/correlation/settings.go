// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"net/netip"
	"slices"
)

// Method is how a link was found.
type Method string

// The methods, from the most certain to the least.
const (
	ByHeader      Method = "header"
	ByReplaces    Method = "replaces"
	ByPlatform    Method = "platform"
	ByExternal    Method = "external"
	ByFingerprint Method = "media_fingerprint"
	BySimilarity  Method = "similarity"
)

// Methods lists every method in the order of its certainty.
var Methods = []Method{ByHeader, ByReplaces, ByPlatform, ByExternal, ByFingerprint, BySimilarity}

func (m Method) rank() int { return slices.Index(Methods, m) }

// Deterministic tells the methods that compare an identifier.
func (m Method) Deterministic() bool { r := m.rank(); return r >= 0 && r <= ByExternal.rank() }

// Kinds of link.
const (
	Deterministic = "deterministic"
	Probable      = "probable"
)

// Kind of the links of a method.
func (m Method) Kind() string {
	if m.Deterministic() {
		return Deterministic
	}
	return Probable
}

// How the values of a header are compared.
const (
	CompareText      = "text"
	CompareSessionID = "session_id" // two identifiers, in any order (RFC 7989)
)

// Header is one whose value identifies a call.
type Header struct {
	Name         string
	Compare      string
	IgnoreTrunks []string // incoming ones
}

// Host has several addresses.
type Host struct {
	Name      string
	Addresses []netip.Addr
}

// Fingerprint has the limits of the comparison of media.
type Fingerprint struct {
	Threshold int // percent of the payloads that both could share
	Minimum   int // payloads that are equal
	Margin    int // over the next candidate, in points
}

// Signals of the comparison of behavior, in the order of the weights.
const (
	SignalNumbers = iota
	SignalStart
	SignalRinging
	SignalAnswer
	SignalEnd
	SignalPorts
	SignalSilences
	SignalCount
)

// SignalNames are how signals are written.
var SignalNames = [SignalCount]string{"numbers", "start", "ringing", "answer", "end", "ports", "silences"}

// Weights of the signals.
type Weights [SignalCount]int

// Similarity has the limits of the comparison of behavior.
type Similarity struct {
	Threshold int
	Margin    int
	Weights   Weights
}

// Settings are what an administrator decides about the methods. They must
// not be changed once the engine has them.
type Settings struct {
	Version     int64 // of the definitions
	Off         map[Method]bool
	Headers     []Header
	Hosts       []Host
	Fingerprint Fingerprint
	Similarity  Similarity
}

// Defaults of the product: those of R-02, R-04 and R-10.
func Defaults() Settings {
	return Settings{
		Off:         map[Method]bool{BySimilarity: true},
		Headers:     []Header{{Name: "X-CID", Compare: CompareText}, {Name: "Session-ID", Compare: CompareSessionID}},
		Fingerprint: Fingerprint{Threshold: 60, Minimum: 8, Margin: 10},
		Similarity:  Similarity{Threshold: 75, Margin: 10, Weights: Weights{25, 15, 10, 15, 20, 5, 10}},
	}
}
