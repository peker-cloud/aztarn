// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 001, the capture agent (AZ-1000–1099,
// specs/001-capture-agent/contracts/cli.md).
var (
	// Capture
	AgentKernelTooOld  = Register(1, 1001)
	AgentInterfaceDown = Register(1, 1002) // retrying
	AgentSocketSetup   = Register(1, 1003)
	AgentNoCapNetRaw   = Register(1, 1004)
	AgentFilterAttach  = Register(1, 1005)

	// Enrollment and identity
	AgentTokenExpired     = Register(1, 1010)
	AgentTokenUsed        = Register(1, 1011)
	AgentTokenUnknown     = Register(1, 1012)
	AgentCertRevoked      = Register(1, 1013)
	AgentCAPinMismatch    = Register(1, 1014)
	AgentCredentialsPerms = Register(1, 1015)

	// Session
	AgentCollectorOverloaded = Register(1, 1020)
	AgentNoCommonVersion     = Register(1, 1021)
	AgentBadFrame            = Register(1, 1022)

	// Instruction refusals
	AgentInstrDisabled    = Register(1, 1031)
	AgentInstrTooMany     = Register(1, 1032)
	AgentInstrSetFull     = Register(1, 1033)
	AgentInstrBadTarget   = Register(1, 1034)
	AgentInstrUnknownType = Register(1, 1035)

	// Configuration
	AgentConfigInvalid = Register(1, 1040) // with key path
	AgentConfigRange   = Register(1, 1041)
	AgentConfigRestart = Register(1, 1042)

	// Status socket
	AgentStatusUnavailable = Register(1, 1050)
	AgentStatusDenied      = Register(1, 1051)
	AgentStatusBadRequest  = Register(1, 1052)

	// Clock
	AgentClockUnsync = Register(1, 1060)
	AgentClockStep   = Register(1, 1061)
)
