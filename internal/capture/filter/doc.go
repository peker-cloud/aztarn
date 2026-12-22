// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package filter generates the classic BPF program of the agent (spec 001
// R-02, R-03): SIP and RTCP kept whole, RTP cut to its header in the
// kernel, and a bounded full-length set of media endpoints.
//
//aztarn:parser
package filter
