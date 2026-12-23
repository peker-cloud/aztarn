// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 004, search and API (AZ-1300–1399,
// specs/004-search-api/contracts/configuration.md).
var (
	// Query and range
	QueryInvalid        = Register(4, 1300)
	QueryUnknownField   = Register(4, 1301)
	QueryFieldNotHere   = Register(4, 1302)
	QueryLimit          = Register(4, 1303)
	SearchRangeInvalid  = Register(4, 1304)
	SearchRangeTooLong  = Register(4, 1305)
	SearchCursorInvalid = Register(4, 1306)
	SearchBusy          = Register(4, 1307)
	APIRequestInvalid   = Register(4, 1308)
	SearchNoProgress    = Register(4, 1309)

	// Network
	APINotEncrypted        = Register(4, 1310)
	APICertificateUnusable = Register(4, 1311) // event
	APICertificateExpiring = Register(4, 1312) // event

	// Access
	APIUnauthenticated     = Register(4, 1320)
	APIPermissionMissing   = Register(4, 1321)
	APINotForNodeTokens    = Register(4, 1322)
	APINotFound            = Register(4, 1323)
	APIRateLimit           = Register(4, 1324)
	APIStorageNotAvailable = Register(4, 1325)
	APIInternal            = Register(4, 1326)
	APITooManyStreams      = Register(4, 1327)

	// Deep and saved searches
	DeepSearchQueueFull  = Register(4, 1330)
	DeepSearchDisabled   = Register(4, 1331)
	DeepSearchExpression = Register(4, 1332)
	SavedSearchChanged   = Register(4, 1333)
	SavedSearchLimit     = Register(4, 1334)

	// Access record
	AccessLogDeleted    = Register(4, 1340) // event
	AccessLogUnwritable = Register(4, 1341)

	// Token commands
	APITokenUnknown = Register(4, 1350)
	APITokenLimit   = Register(4, 1351)
)
