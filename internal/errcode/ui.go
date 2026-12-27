// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 005, web UI (AZ-1400–1499,
// specs/005-web-ui/contracts/configuration.md).
var (
	SignInRefused     = Register(5, 1400)
	OtherSite         = Register(5, 1401)
	NotForMonitoring  = Register(5, 1402)
	SessionLimit      = Register(5, 1403)
	APITokenNoRenewal = Register(5, 1404)
	PreferenceInvalid = Register(5, 1405)
)
