// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package accounts keeps the people who use Aztarn: users, roles and the
// mapping of the groups of a provider, with their passwords, second factors
// and the waits of sign-in (spec 008). It knows neither network, nor storage
// of calls, nor HTML; what somebody may see is decided by package access.
//
// common.txt.gz has the common passwords of 12 characters or more. They come
// from the 300,000 most frequent ones of the lists Pwdb_top-1000000 and
// xato-net-10-million-passwords of SecLists, Copyright (c) 2018 Daniel
// Miessler, MIT license, https://github.com/danielmiessler/SecLists. What
// looks like a mail address, a web address or a phone number was left out.
package accounts
