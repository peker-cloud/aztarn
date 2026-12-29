// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 008, users, access control and audit (AZ-1700–1799,
// specs/008-users-access-audit/contracts/rest-api.md). Those from AZ-1720
// are events.
var (
	AccountRefused      = Register(8, 1701)
	SignInBusy          = Register(8, 1702)
	PasswordNotAccepted = Register(8, 1703)
	FactorCodeWrong     = Register(8, 1704)
	AccountChanged      = Register(8, 1705)
	LastAdministrator   = Register(8, 1706)
	PermissionWithLimit = Register(8, 1707)
	FromProvider        = Register(8, 1708)
	DisableFirst        = Register(8, 1709)
	BeyondOwnRights     = Register(8, 1710)
	AccountsLimit       = Register(8, 1711)
	TokensOnlyMonitor   = Register(8, 1712)
	NoMappedGroup       = Register(8, 1713)
	ProviderFailed      = Register(8, 1714)
	AccountNameInvalid  = Register(8, 1715)
	NeedsPerson         = Register(8, 1716)
	AccountUnknown      = Register(8, 1717)
	SignInOver          = Register(8, 1718)
	ProviderState       = Register(8, 1720)
	RecordAltered       = Register(8, 1721)
	RecordsExpired      = Register(8, 1722)
	RecordsNotForwarded = Register(8, 1723)
	AccountsUnreadable  = Register(8, 1724) // also the answer to who signs in with an account
)
