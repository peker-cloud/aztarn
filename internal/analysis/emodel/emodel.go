// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package emodel

import (
	"math"
	"strings"
)

// DefaultR is the factor of G.107 with all its default values: nothing lost
// and no delay.
const DefaultR = 93.2

// Settings of the default class of sensitivity to delay (Table 1 of G.107).
const (
	sT = 1.0
	mT = 100.0 // ms
)

// Codec has the reference values of a codec: Table I.4 of G.113 (09/2024).
type Codec struct {
	Ie  float64 // impairment without loss
	Bpl float64 // robustness to loss
}

// codecs by their name in SDP, in capitals. RTP does not tell G.729 from
// G.729A, so both have the values of the second one. G.711 supposes that the
// end conceals losses, as all but the oldest do.
var codecs = map[string]Codec{
	"PCMU":    {0, 25.1},
	"PCMA":    {0, 25.1},
	"G729":    {11, 19.0},
	"G729A":   {11, 19.0},
	"G723":    {15, 16.1},
	"GSM-EFR": {5, 10.0},
}

// Lookup returns the values of a codec, and false for one without published
// values on this scale.
func Lookup(name string) (Codec, bool) {
	c, ok := codecs[strings.ToUpper(name)]
	return c, ok
}

// R is the transmission rating factor for a loss in percent, spread at
// random, and a delay in ms from mouth to ear.
func R(c Codec, loss, delay float64) float64 {
	loss = min(max(loss, 0), 100)
	return DefaultR - delayImpairment(delay) - (c.Ie + (95-c.Ie)*loss/(loss+c.Bpl)) // 7-29 with BurstR 1
}

// delayImpairment is Idd (7-27 and 7-28).
func delayImpairment(ms float64) float64 {
	if ms <= mT {
		return 0
	}
	x := math.Log2(ms / mT)
	return 25 * (math.Pow(1+math.Pow(x, 6*sT), 1/(6*sT)) - 3*math.Pow(1+math.Pow(x/3, 6*sT), 1/(6*sT)) + 2)
}

// MOS turns R into the estimated conversational score (Annex B).
func MOS(r float64) float64 {
	switch {
	case r <= 0:
		return 1
	case r >= 100:
		return 4.5
	}
	return max(1, 1+0.035*r+r*(r-60)*(100-r)*7e-6) // under 6.5 the formula gives less than 1
}
