// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package callv1

import _ "embed" // the schema is also part of the archive

// Source is the schema of this package, detail.proto.
//
//go:embed detail.proto
var Source []byte
