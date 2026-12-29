// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 009, alerts and integrations (AZ-1800–1899,
// specs/009-alerts-integrations/contracts/rest-api.md). Those from AZ-1820
// are events.
var (
	AlertRuleInvalid        = Register(9, 1801)
	AlertRuleExists         = Register(9, 1802)
	AlertRuleLimit          = Register(9, 1803)
	AlertDestinationTenants = Register(9, 1804)
	AlertNotFound           = Register(9, 1805)
	SilenceInvalid          = Register(9, 1806)
	SilenceEnded            = Register(9, 1807)
	AlertWithoutPreview     = Register(9, 1808)
	AlertBusy               = Register(9, 1809)
	AlertTenantsChange      = Register(9, 1810)
	AlertDestinationState   = Register(9, 1820)
	AlertsDropped           = Register(9, 1821)
	AlertRuleMemory         = Register(9, 1822)
	AlertsLimit             = Register(9, 1823)
	AlertHistoryDeleted     = Register(9, 1824)
	AlertStateUnreadable    = Register(9, 1825)
	MetricsFolded           = Register(9, 1826)
)
