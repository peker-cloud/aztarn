// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package storage defines how the collector and later features write, read
// and maintain stored calls, independent of the database engine (spec 003
// FR-021, contracts/storage-interface.md). Backends are in the postgres and
// sqlite packages; rules that do not depend on the engine are here.
package storage
