// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package analysis measures a call and evaluates the diagnostic rules on it
// (spec 006). One function serves a call that closes, one that is evaluated
// again later and the golden cases: it reads the summary and the detail of
// the call and has no other input than the definitions (R-07). It changes
// nothing and decides nothing for an operator.
package analysis
