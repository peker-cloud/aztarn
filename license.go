// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package aztarn holds what the program shows of its own source code.
package aztarn

import _ "embed"

// License is the text of the license, as LICENSE has it.
//
//go:embed LICENSE
var License []byte
