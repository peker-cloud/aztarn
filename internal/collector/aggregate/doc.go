// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package aggregate keeps per-minute aggregates in memory and flushes them
// once a minute, with insert-only correction rows (spec 002 R-14).
package aggregate
