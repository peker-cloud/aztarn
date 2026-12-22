// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 002, the collector (AZ-1100–1199,
// specs/002-collector-ingest/contracts/cli.md). The agent-protocol codes
// the collector sends on the wire (AZ-1010–1022) belong to 001.
var (
	// State and identity
	CollectorStateDir    = Register(2, 1101)
	CollectorCA          = Register(2, 1102)
	CollectorNodeUnknown = Register(2, 1111)
	CollectorTokenLimit  = Register(2, 1112)

	// Configuration
	CollectorConfigInvalid = Register(2, 1140) // with key path
	CollectorConfigRange   = Register(2, 1141)
	CollectorConfigRestart = Register(2, 1142)

	// Admin socket
	CollectorAdminUnavailable = Register(2, 1150)
	CollectorAdminDenied      = Register(2, 1151)
	CollectorAuditUnwritable  = Register(2, 1152)
	CollectorAdminBadRequest  = Register(2, 1153)

	// Collector events
	CollectorSinkFailing    = Register(2, 1160)
	CollectorWriteQueueFull = Register(2, 1161)
	CollectorLimitReached   = Register(2, 1162)
	CollectorLiveSubsLimit  = Register(2, 1163)
	CollectorClockOffset    = Register(2, 1170)
	CollectorClockStep      = Register(2, 1171)
	CollectorNodeReplaced   = Register(2, 1180)
)
