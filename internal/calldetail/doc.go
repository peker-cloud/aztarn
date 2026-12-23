// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//aztarn:parser

// Package calldetail encodes and decodes the detail blocks of stored calls
// and their late additions: zstd over the messages of call.v1, with a
// dictionary embedded in the binary (spec 003 R-11). The closer writes
// blocks and every reader reads them through this package.
package calldetail
