// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 007, leg correlation (AZ-1600–1699,
// specs/007-leg-correlation/contracts/rest-api.md). Those from AZ-1610 are
// events.
var (
	NotLinked            = Register(7, 1601)
	LinkInProgress       = Register(7, 1602)
	FewReviewedLinks     = Register(7, 1603)
	TooManyPairs         = Register(7, 1604)
	TooManyLegs          = Register(7, 1605)
	PlatformRefused      = Register(7, 1610)
	PlatformSilent       = Register(7, 1611)
	PlatformWithoutCalls = Register(7, 1612)
	HeaderValueSetAside  = Register(7, 1613)
	CorrelationMemory    = Register(7, 1614)
)
