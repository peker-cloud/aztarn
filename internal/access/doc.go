// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package access decides who may do what, and with which data (spec 004 R-19).
// Every read of calls takes a Scope, whose zero value allows nothing.
package access
