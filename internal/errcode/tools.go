// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 012 (AZ-2100–2199): the `aztarn anonymize` and
// `aztarn replay` commands and the shared command-line handling.
var (
	// CLI
	CLIUsage          = Register(12, 2100) // bad flags or arguments
	CLIUnknownCommand = Register(12, 2101)

	// Shared by anonymize and replay
	InputUnparseable = Register(12, 2110) // capture cannot be parsed

	// anonymize
	AnonIPv4PoolExhausted = Register(12, 2120)
	AnonSurvivors         = Register(12, 2121) // verification found originals
	AnonMappingInRepo     = Register(12, 2122) // mapping path inside a git working tree

	// replay
	ReplaySinkConnect     = Register(12, 2130)
	ReplaySinkRejected    = Register(12, 2131)
	ReplaySinkUnavailable = Register(12, 2132)
)
