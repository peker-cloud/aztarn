// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import "slices"

// Compiled lists the protocol versions this agent implements, newest
// first. v1 is the first version; when v2 exists the list becomes [2, 1].
var Compiled = []uint32{ProtocolVersion}

// Offered returns what Hello offers: the current and the previous version
// (FR-020).
func Offered() []uint32 { return slices.Clone(Compiled[:min(2, len(Compiled))]) }

// Supported reports whether the collector's choice is one we offered.
func Supported(v uint32) bool { return slices.Contains(Offered(), v) }
