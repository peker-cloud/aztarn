// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ratelog implements the rate-limited slog handler and the
// in-memory log ring shared by the agent (spec 001 R-18) and the collector
// (spec 002 R-15): no message key is logged more than PerWindow times per
// Window.
package ratelog
