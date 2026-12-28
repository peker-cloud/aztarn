// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 006, quality and diagnostics (AZ-1500–1599,
// specs/006-quality-analytics/contracts/rest-api.md). Those from AZ-1510 are
// events.
var (
	DefinitionsInvalid    = Register(6, 1501)
	DefinitionsChanged    = Register(6, 1502)
	DefinitionsLimit      = Register(6, 1503)
	DefinitionNotFound    = Register(6, 1504)
	NoDetailToEvaluate    = Register(6, 1505)
	NoSuchFinding         = Register(6, 1506)
	DefinitionsUnreadable = Register(6, 1507)
	NotAcknowledged       = Register(6, 1508)

	DefinitionsDefaulted = Register(6, 1510)
	QualityFolded        = Register(6, 1511)
	RuleFailed           = Register(6, 1512)
	RulesSkipped         = Register(6, 1513)
)
