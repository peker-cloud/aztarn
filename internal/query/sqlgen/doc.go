// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package sqlgen compiles a query to a parameterized condition for
// PostgreSQL or SQLite (spec 004 R-01). It writes only constants of its own
// and placeholders: nothing in it accepts text for a statement.
package sqlgen
