// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package correlation finds the legs of a call: it receives summaries of
// calls in progress and recently closed, and gives links between them with
// their method, their evidence and how sure they are (spec 007). It knows
// neither storage, nor network, nor HTML, so that the golden cases test what
// the collector runs.
package correlation
