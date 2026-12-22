// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package assembly owns the calls in progress: one goroutine per shard with
// dialogs, forks, hops, deduplication, timers and close rules (spec 002
// R-08, R-11).
package assembly
